package fare

import (
	"errors"
	"fmt"
	"math/big"
	"time"
)

// ErrNoTariff indicates a gap in the supplied schedule.
var ErrNoTariff = errors.New("fare: no effective tariff")

// Tariff prices kilometres and minutes. A zero crossover speed charges
// both in full. MinimumFare and PickupZones are optional.
type Tariff struct {
	BaseFare, PerKmRate, PerMinRate Money
	CrossoverSpeedKPH               float64
	MinimumFare                     Money
	EffectiveFrom, EffectiveTo      time.Time
	PickupZones                     map[string]ZoneRule
	Rounding                        RoundingMode
}

// ZoneMode determines how a pickup rule affects the base fare.
type ZoneMode uint8

const (
	// Additive keeps the tariff base fare and adds the rule amount as a
	// separate zone surcharge line.
	Additive ZoneMode = iota
	// SwapBase replaces the tariff base fare with the rule amount and leaves
	// the zone surcharge at zero.
	SwapBase
)

// ZoneRule applies once at pickup. SwapBase replaces the original base
// and leaves the surcharge line at zero.
type ZoneRule struct {
	Mode   ZoneMode
	Amount Money
}

// SelectTariff uses half-open [from,to) intervals with zero endpoints
// unbounded. The latest start wins an overlap, then the first listed.
func SelectTariff(tariffs []Tariff, at time.Time) (Tariff, error) {
	var selected *Tariff
	for i := range tariffs {
		t := &tariffs[i]
		if err := t.validSchedule(); err != nil {
			return Tariff{}, err
		}
		if !t.EffectiveFrom.IsZero() && at.Before(t.EffectiveFrom) ||
			!t.EffectiveTo.IsZero() && !at.Before(t.EffectiveTo) {
			continue
		}
		if selected == nil || !t.EffectiveFrom.IsZero() && (selected.EffectiveFrom.IsZero() || t.EffectiveFrom.After(selected.EffectiveFrom)) {
			selected = t
		}
	}
	if selected == nil {
		return Tariff{}, ErrNoTariff
	}
	return *selected, nil
}

func (t Tariff) validSchedule() error {
	if !t.EffectiveFrom.IsZero() && !t.EffectiveTo.IsZero() && !t.EffectiveFrom.Before(t.EffectiveTo) {
		return fmt.Errorf("%w: tariff dates", ErrInvalidInput)
	}
	return nil
}

// Trip represents a whole journey or one incremental meter reading.
type Trip struct {
	DistanceMeters, DurationSeconds float64
}

// Breakdown contains additive line items, all in the base currency.
type Breakdown struct {
	Base, DistanceComponent, WaitingComponent Money
	ZoneSurcharge, MinimumFareTopUp, Subtotal Money
}

func (t Tariff) prepare(zone string) (Breakdown, Money, *big.Rat, error) {
	var b Breakdown
	if err := t.validSchedule(); err != nil {
		return b, Money{}, nil, err
	}
	if err := nonnegative(t.BaseFare); err != nil {
		return b, Money{}, nil, err
	}
	for _, rate := range []Money{t.PerKmRate, t.PerMinRate} {
		if err := t.BaseFare.check(rate); err != nil {
			return b, Money{}, nil, err
		}
		if err := nonnegative(rate); err != nil {
			return b, Money{}, nil, err
		}
	}
	minimum, err := optional(t.MinimumFare, t.BaseFare.Currency)
	if err != nil {
		return b, Money{}, nil, err
	}
	speed, err := decimal(t.CrossoverSpeedKPH)
	if err != nil || speed.Sign() < 0 {
		return b, Money{}, nil, fmt.Errorf("%w: crossover speed", ErrInvalidInput)
	}
	b.Base = t.BaseFare
	b.ZoneSurcharge.Currency = t.BaseFare.Currency
	if rule, ok := t.PickupZones[zone]; ok {
		if err := t.BaseFare.check(rule.Amount); err != nil {
			return b, Money{}, nil, err
		}
		if err := nonnegative(rule.Amount); err != nil {
			return b, Money{}, nil, err
		}
		switch rule.Mode {
		case Additive:
			b.ZoneSurcharge = rule.Amount
		case SwapBase:
			b.Base = rule.Amount
		default:
			return b, Money{}, nil, fmt.Errorf("%w: zone mode", ErrInvalidInput)
		}
	}
	return b, minimum, speed, nil
}

// CalculateFare applies the crossover once to the whole journey.
func CalculateFare(t Tariff, trip Trip, pickupZone string) (Breakdown, error) {
	return CalculateIntervals(t, []Trip{trip}, pickupZone)
}

// CalculateIntervals applies the crossover separately to each interval.
// Fast travel cannot cancel waiting in an earlier interval. A zero-length
// trip is valid, but an empty series of readings is not.
func CalculateIntervals(t Tariff, intervals []Trip, pickupZone string) (Breakdown, error) {
	if len(intervals) == 0 {
		return Breakdown{}, fmt.Errorf("%w: no readings", ErrInvalidInput)
	}
	b, minimum, speed, err := t.prepare(pickupZone)
	if err != nil {
		return Breakdown{}, err
	}
	distance, wait := new(big.Rat), new(big.Rat)
	for _, trip := range intervals {
		km, minutes, err := measurements(trip.DistanceMeters, trip.DurationSeconds)
		if err != nil {
			return Breakdown{}, err
		}
		km.Quo(km, integer(1000))
		minutes.Quo(minutes, integer(60))
		distance.Add(distance, km)
		if speed.Sign() > 0 {
			travel := new(big.Rat).Mul(km, integer(60))
			minutes.Sub(minutes, travel.Quo(travel, speed))
		}
		if minutes.Sign() > 0 {
			wait.Add(wait, minutes)
		}
	}
	return t.price(b, minimum, distance, wait)
}

func measurements(distance, duration float64) (*big.Rat, *big.Rat, error) {
	d, err := decimal(distance)
	if err != nil || distance < 0 {
		return nil, nil, fmt.Errorf("%w: distance", ErrInvalidInput)
	}
	m, err := decimal(duration)
	if err != nil || duration < 0 {
		return nil, nil, fmt.Errorf("%w: duration", ErrInvalidInput)
	}
	return d, m, nil
}

func (t Tariff) price(b Breakdown, minimum Money, km, minutes *big.Rat) (Breakdown, error) {
	var err error
	b.DistanceComponent, err = t.PerKmRate.scale(km, t.Rounding)
	if err != nil {
		return Breakdown{}, err
	}
	b.WaitingComponent, err = t.PerMinRate.scale(minutes, t.Rounding)
	if err != nil {
		return Breakdown{}, err
	}
	b.Subtotal = b.Base
	for _, item := range []Money{b.DistanceComponent, b.WaitingComponent, b.ZoneSurcharge} {
		b.Subtotal, err = b.Subtotal.Add(item)
		if err != nil {
			return Breakdown{}, err
		}
	}
	b.MinimumFareTopUp = Money{max(0, minimum.Amount-b.Subtotal.Amount), b.Base.Currency}
	b.Subtotal.Amount = max(minimum.Amount, b.Subtotal.Amount)
	return b, nil
}

// Route is a reference estimate in kilometres and minutes.
type Route struct {
	DistanceKM, DurationMinutes float64
}

// CapOptions applies a pickup rule, a multiplicative allowance and a
// fixed allowance, in that order.
type CapOptions struct {
	PickupZone          string
	ToleranceMultiplier float64 // Zero defaults to 1. Values below 1 are invalid.
	FixedBuffer         Money
}

// MeterStatus indicates whether the reading is within the honest bound,
// within tolerance only, or over the cap.
type MeterStatus string

const (
	// StatusOK means the reading is at or below the honest reference bound.
	StatusOK MeterStatus = "ok"
	// StatusWarning means the reading exceeds the honest bound but stays
	// within the tolerated cap.
	StatusWarning MeterStatus = "warning"
	// StatusFlagged means the reading exceeds the tolerated cap and needs review.
	StatusFlagged MeterStatus = "flagged"
)

// MeterEvaluation distinguishes the honest estimate from the tolerated
// cap. Excess is max(actual - cap, 0). ExcessRatio is Excess/Cap, nil
// when Cap is zero.
type MeterEvaluation struct {
	Status                   MeterStatus
	HonestBound, Cap, Excess Money
	ExcessRatio              *big.Rat
}

// EvaluateMeterCap takes the two independent route maxima, billing all
// minutes even on a crossover tariff. It rounds the tolerance upward.
func EvaluateMeterCap(t Tariff, a, b Route, actual Money, opts CapOptions) (MeterEvaluation, error) {
	var result MeterEvaluation
	lines, minimum, _, err := t.prepare(opts.PickupZone)
	if err != nil {
		return result, err
	}
	if err := t.BaseFare.check(actual); err != nil {
		return result, err
	}
	if err := nonnegative(actual); err != nil {
		return result, err
	}
	buffer, err := optional(opts.FixedBuffer, actual.Currency)
	if err != nil {
		return result, err
	}
	multiplier, err := multiplierOrOne(opts.ToleranceMultiplier)
	if err != nil {
		return result, err
	}
	d1, m1, err := measurements(a.DistanceKM, a.DurationMinutes)
	if err != nil {
		return result, err
	}
	d2, m2, err := measurements(b.DistanceKM, b.DurationMinutes)
	if err != nil {
		return result, err
	}
	if d2.Cmp(d1) > 0 {
		d1 = d2
	}
	if m2.Cmp(m1) > 0 {
		m1 = m2
	}
	bound, err := t.price(lines, minimum, d1, m1)
	if err != nil {
		return result, err
	}
	capFare, err := bound.Subtotal.scale(multiplier, RoundCeil)
	if err != nil {
		return result, err
	}
	capFare, err = capFare.Add(buffer)
	if err != nil {
		return result, err
	}
	result.HonestBound = bound.Subtotal
	result.Cap = capFare
	result.Excess = Money{max(0, actual.Amount-capFare.Amount), actual.Currency}
	if capFare.Amount > 0 {
		result.ExcessRatio = big.NewRat(result.Excess.Amount, capFare.Amount)
	}
	switch {
	case actual.Amount > capFare.Amount:
		result.Status = StatusFlagged
	case actual.Amount > bound.Subtotal.Amount:
		result.Status = StatusWarning
	default:
		result.Status = StatusOK
	}
	return result, nil
}

func multiplierOrOne(v float64) (*big.Rat, error) {
	if v == 0 {
		return integer(1), nil
	}
	r, err := decimal(v)
	if err != nil || v < 1 {
		return nil, fmt.Errorf("%w: multiplier", ErrInvalidInput)
	}
	return r, nil
}
