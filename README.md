# go-fare-engine

[![CI](https://github.com/Appforge-Solution/go-fare-engine/actions/workflows/ci.yml/badge.svg)](https://github.com/Appforge-Solution/go-fare-engine/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/Appforge-Solution/go-fare-engine.svg)](https://pkg.go.dev/github.com/Appforge-Solution/go-fare-engine)
[![Go 1.25+](https://img.shields.io/badge/Go-1.25%2B-00ADD8)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Calculate metered fares, price airport transfers, review unusually high meter readings and settle VAT-inclusive rides. The Go 1.25+ package uses only the standard library. It makes no network calls and reads no system clock. Pass in the trip, time, zones and pricing policy.

## Quickstart

```sh
go get github.com/Appforge-Solution/go-fare-engine
```

This example settles a €19.95 ride with a €2 toll and a €3 platform-funded discount.

```go
package main

import (
    "fmt"
    "log"

    fare "github.com/Appforge-Solution/go-fare-engine"
)

func main() {
    gross, err := fare.FromMajor(19.95, fare.EUR)
    if err != nil {
        log.Fatal(err)
    }
    s, err := fare.Settle(fare.SettlementInput{
        GrossFare:         gross,
        Tolls:             fare.Money{Amount: 200, Currency: fare.EUR},
        PromoDiscount:     fare.Money{Amount: 300, Currency: fare.EUR},
        VATRateBps:        1900,
        CommissionRateBps: 1500,
    })
    if err != nil {
        log.Fatal(err)
    }
    if err := s.VerifyInvariants(); err != nil {
        log.Fatal(err)
    }
    fmt.Println(s.RiderTotalCharge.Amount, s.DriverTotalTransfer.Amount) // 1895 1625
    fmt.Println(s.VATAmount.Amount, s.PlatformCommission.Amount, s.DriverPayout.Amount) // 319 251 1425
}
```

The rider pays €18.95. The €19.95 taxable ride splits into €3.19 VAT, €2.51 commission and €14.25 driver payout. The driver receives €16.25 including the toll. Removing the discount changes only the rider's bill and the recorded discount.

See [executable examples](example_test.go) for the complete Go snippets. The following examples use the same imports.

## Money and units

- Use `fare.FromMajor(14900, fare.HUF)` or `fare.FromMajor(19.95, fare.EUR)` for decimal literals. The constructor parses the shortest decimal that round-trips through the supplied float. It rejects non-finite numbers, overflow and fractional minor units. Floating-point arithmetic can lose digits before the call. For large values and ledger imports, pass `fare.Money{Amount: 1995, Currency: fare.EUR}` directly.
- HUF, JPY and KRW use zero decimal places in this engine. EUR, USD, GBP, CHF, PLN, CZK, RON and AED use two. Look up `c.Exponent()` or register a custom code with `fare.RegisterCurrency("XTS", 3)`. Registrations are process-wide, concurrency-safe and immutable, with exponents from 0 to 18.
- `Add`, `Sub`, `Min` and `Max` require matching currencies. `MulBps(1500, mode)` and `Percent(15, mode)` both calculate 15%. Intermediate products use exact rationals. The default `RoundHalfUp` breaks ties away from zero. Alternatives are `RoundHalfEven`, `RoundCeil` and `RoundFloor`.
- Required rates need a currency even at zero. Omitted optional amounts inherit the transaction currency. An explicit zero in another currency returns `ErrCurrencyMismatch`. Use `errors.Is` for error checks.

## Taximeter crossover

```go
tariff := fare.Tariff{
    BaseFare:          fare.Money{Amount: 300, Currency: fare.EUR},
    PerKmRate:         fare.Money{Amount: 200, Currency: fare.EUR},
    PerMinRate:        fare.Money{Amount: 50, Currency: fare.EUR},
    CrossoverSpeedKPH: 15,
}
trip := fare.Trip{DistanceMeters: 1000, DurationSeconds: 360}
bill, err := fare.CalculateFare(tariff, trip, "")
if err != nil {
    log.Fatal(err)
}
fmt.Println(bill.Subtotal.Amount) // 600
```

At 15 km/h, the first kilometre accounts for four of the six minutes. Two minutes qualify for waiting charges. The subtotal is 300 base + 200 distance + 100 waiting.

```text
waitingMinutes = max(0, durationMinutes - distanceKM * 60 / crossoverSpeedKPH)
```

With a zero crossover speed, all minutes and kilometres are billed. For meter traces, pass incremental readings to `CalculateIntervals`. It applies the formula to each interval and rounds each component once after accumulation. A fast stretch cannot erase an earlier stop.

Use `SelectTariff(tariffs, pickupTime)` before calculating a scheduled fare. Intervals include the start and exclude the end. Zero dates leave a boundary open. The latest effective start wins overlaps, with the first listed tariff winning ties. A gap returns `ErrNoTariff`. A matching `PickupZones` rule can replace the base with `SwapBase` or add an `Additive` surcharge. The minimum applies after that adjustment.

## Dual-route meter review

A taxi using a permitted bus lane may travel farther in less time than a standard car. Supply both estimates in **kilometres and minutes**. Continue with the tariff above.

```go
taxi := fare.Route{DistanceKM: 10, DurationMinutes: 18}
car := fare.Route{DistanceKM: 8, DurationMinutes: 30}
actual := fare.Money{Amount: 4200, Currency: fare.EUR}
check, err := fare.EvaluateMeterCap(tariff, taxi, car, actual, fare.CapOptions{
    ToleranceMultiplier: 1.15,
    FixedBuffer:         fare.Money{Amount: 100, Currency: fare.EUR},
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(check.HonestBound.Amount, check.Cap.Amount, check.Status) // 3800 4470 warning
```

The bound uses the longer distance and the longer duration independently. It includes all minutes, even for crossover tariffs, and uses the same component rounding, pickup rules and minimum as the meter. Here the bound is 300 + 200 × 10 + 50 × 30 = 3800. The cap is ceil(3800 × 1.15) + 100 = 4470.

| Actual meter reading | Status |
| --- | --- |
| At or below the honest bound | `StatusOK` |
| Above the bound through the cap, inclusive | `StatusWarning` |
| Above the cap | `StatusFlagged` |

`Excess` measures the amount above the cap, floored at zero. `ExcessRatio` is the exact fraction excess/cap, or nil for a zero cap. Compare the meter reading before promotions, tolls and market adjustments. A flag is a request for review.

## Market pricing

With `time` imported, the following policy caps the airport-to-centre journey at €35 before stops and tolls.

```go
policy := fare.MarketPolicy{
    Surge: fare.SurgePolicy{
        Location: time.UTC,
        Windows: []fare.SurgeWindow{
            {StartMinute: 22 * 60, EndMinute: 3 * 60, Multiplier: 1.5},
        },
        Zones: map[string]fare.ZoneDemand{"airport": {Multiplier: 1.2}},
        MaxMultiplier: 1.7,
    },
    Corridors: []fare.Corridor{
        {From: "airport", To: "centre", Priority: 10, Mode: fare.Cap,
            Fare: fare.Money{Amount: 3500, Currency: fare.EUR}},
    },
    StopMultiplier: 1.1,
    StopFee: fare.Money{Amount: 100, Currency: fare.EUR},
}
quote, err := fare.PriceMarket(policy, fare.MarketRequest{
    MeteredFare: fare.Money{Amount: 2500, Currency: fare.EUR},
    From: "airport", To: "centre", At: time.Date(2026, 1, 1, 23, 0, 0, 0, time.UTC),
    AdditionalStops: 1, Tolls: fare.Money{Amount: 200, Currency: fare.EUR},
})
if err != nil {
    log.Fatal(err)
}
fmt.Println(quote.GrossFare.Amount, quote.Total.Amount) // 3950 4150
```

1. The highest active window multiplies pickup-zone demand, then the global maximum clamps the result. Windows use local wall time in the supplied location. Both occurrences of a repeated hour match, and skipped times never occur. Use `time.LoadLocation` for a regional clock. Global or pickup-zone `SurgeDisabled` forces 1×. Zero multipliers default to 1×, and a zero maximum removes the clamp.
2. The highest-priority directional match wins, with ties going to the first match. `Override` sets the journey price. `Cap` keeps the cheaper of the surged price and the corridor fare.
3. The engine rounds the journey price, compounds the stop multiplier for up to 256 additional stops, rounds once, and adds the flat fee per stop. Tolls enter only the final total. Pass `quote.GrossFare` and `quote.Tolls` separately to `Settle`.

## Settlement contract

Rates range from 0 to 10,000 basis points. VAT is rounded once as `gross × VATRateBps / (10000 + VATRateBps)`. Zero means VAT-exempt. Commission applies to the residual net by default. Choose `CommissionOnGross` to change the calculation basis. A non-nil `DriverCommissionRateBps` overrides the standard rate, including an explicit zero. Optional `MinimumCommission` and `MaximumCommission` apply after rounding (note: if `MinimumCommission` exceeds net fare on a zero or very short ride, `Settle` returns an error so callers can handle minimum-commission exemptions explicitly). Commission above net and discounts above gross return errors.

**Tax-remittance model:** `Settle` computes `DriverPayout = NetBeforeVAT - PlatformCommission` and leaves `VATAmount` separated from `DriverTotalTransfer`. In a platform-as-supplier model, the platform retains and remits `VATAmount` (verify local rules when platform-funded promos adjust the VAT base). In an agency/intermediary model where the driver/operator is the VAT supplier (e.g., third-party-funded rider promos under EU VAT Directive Art. 73), forward `VATAmount` alongside `DriverTotalTransfer` (`DriverTotalTransfer + VATAmount`) and consult local tax counsel.

```text
NetBeforeVAT + VATAmount                        = GrossRideFare
VATAmount + PlatformCommission + DriverPayout   = GrossRideFare
DriverTotalTransfer                             = DriverPayout + Tolls
RiderTotalCharge                                = GrossRideFare - RiderPromoDiscount + Tolls
```

`VerifyInvariants` checks these identities, signs and currencies. Retain the original policy and trip inputs for recalculation. Treat shared maps and slices as read-only during calls. Route estimates from go-routing-resilience and zone IDs from go-geo-dispatch can be passed through application adapters without importing either library here.

## Companion packages

Other open-source mobility packages from AppForge:

- [go-geo-dispatch](https://github.com/Appforge-Solution/go-geo-dispatch): Go dispatch engine with expanding-radius offer waves, per-unit leases and holding zones.
- [go-routing-resilience](https://github.com/Appforge-Solution/go-routing-resilience): Go Valhalla/OSRM client with explicit fallback provenance, shadow comparisons and ETA calibration.
- [route-progress-ts](https://github.com/Appforge-Solution/route-progress-ts): TypeScript live route progress: traveled/remaining split, GPS-noise-proof rerouting and heading smoothing.

Need this built into a production system? See AppForge's [logistics and mobility software development](https://appforge.hu/en/software-development-logistics/).

## Development

```sh
gofmt -l .
go vet ./...
go test -race -count=1 -cover ./...
go mod tidy -diff
```

The deterministic settlement suite exercises 10,000 EUR and 10,000 HUF inputs with and without promotions. See [security reporting](SECURITY.md), [MIT license](LICENSE) and [llms.txt](llms.txt).

Install the [integration skill](skills/go-fare-engine/SKILL.md) with `npx skills add Appforge-Solution/go-fare-engine`.

Maintained by [AppForge Solution Kft.](https://appforge.hu) — custom enterprise ERP, mobility platforms, and production AI engineering in Budapest & the EU.
