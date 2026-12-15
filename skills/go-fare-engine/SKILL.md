---
name: go-fare-engine
description: Integrate or review Go ride pricing, dual-tariff meters, dual-route checks, local surge, tolls, VAT and payout settlement with go-fare-engine.
---

# Integrate go-fare-engine

Import `fare "github.com/Appforge-Solution/go-fare-engine"` in Go 1.25 or newer. Read the [examples](https://github.com/Appforge-Solution/go-fare-engine/blob/main/example_test.go) and [pricing contract](https://github.com/Appforge-Solution/go-fare-engine/blob/main/README.md).

1. Establish one currency per transaction. Use `fare.FromMajor(19.95, fare.EUR)` or `fare.Money{Amount: 14900, Currency: fare.HUF}`. Check all errors. Keep ledger amounts in minor units.
2. Select the applicable tariff with `fare.SelectTariff` and an explicit pickup time. Use `fare.CalculateFare` for trip totals in metres and seconds. Pass incremental readings to `fare.CalculateIntervals` to preserve stationary time. Choose zero crossover only for additive billing.
3. For meter review, pass two independent estimates in kilometres and minutes to `fare.EvaluateMeterCap`. Compare the actual meter before market adjustments. Handle warnings separately from flagged readings. A zero cap has a nil excess ratio.
4. For market pricing, supply direction, time, pickup zone and stops to `fare.PriceMarket`. Configure a location for windows. Test midnight, daylight-saving boundaries, disabled surge and overlapping corridor priorities.
5. Pass `quote.GrossFare` and `quote.Tolls` separately to `fare.Settle`. Apply promotions through `PromoDiscount`. A rate of 1500 means 15 percent. Select the commission basis explicitly when the policy uses gross. Never deduct promotions from taxable gross or driver payout.
6. Call `VerifyInvariants()` before recording a settlement. Test the same trip with and without a promo and compare tax, commission, payout and transfer. Include a currency mismatch, an overflow and a one-minor-unit fare.
7. Run `gofmt -l .`, `go vet ./...`, `go test -race -count=1 -cover ./...` and `go mod tidy -diff`. Keep the library free of external dependencies.
