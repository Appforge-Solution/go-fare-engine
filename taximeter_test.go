package fare

import (
	"math"
	"math/big"
	"testing"
	"time"
)

func tariff() Tariff {
	return Tariff{BaseFare: eur(300), PerKmRate: eur(200), PerMinRate: eur(50), CrossoverSpeedKPH: 15}
}

func TestCrossover(t *testing.T) {
	for _, tc := range []struct {
		speed          float64
		trip           Trip
		distance, wait int64
	}{
		{15, Trip{}, 0, 0}, {15, Trip{0, 180}, 0, 150}, {15, Trip{1000, 240}, 200, 0},
		{15, Trip{1000, 120}, 200, 0}, {15, Trip{1000, 360}, 200, 100},
		{0, Trip{1000, 360}, 200, 300}, {15, Trip{12.5, 3}, 3, 0},
		{15, Trip{1500, 0}, 300, 0}, {15, Trip{1000, 240.6}, 200, 1},
	} {
		rate := tariff()
		rate.CrossoverSpeedKPH = tc.speed
		got, err := CalculateFare(rate, tc.trip, "")
		want := Breakdown{eur(300), eur(tc.distance), eur(tc.wait), eur(0), eur(0), eur(300 + tc.distance + tc.wait)}
		if err != nil || got != want {
			t.Errorf("%+v => %+v, %v, want %+v", tc, got, err, want)
		}
	}
}

func TestPiecewiseAndZone(t *testing.T) {
	rate := tariff()
	rate.PickupZones = map[string]ZoneRule{"airport": {SwapBase, eur(500)}, "port": {Additive, eur(125)}}
	trip := []Trip{{1000, 120}, {0, 120}}
	got, err := CalculateIntervals(rate, trip, "airport")
	if err != nil || got.Base != eur(500) || got.ZoneSurcharge != eur(0) || got.WaitingComponent != eur(100) || got.Subtotal != eur(800) {
		t.Fatal(got, err)
	}
	rate.MinimumFare = eur(850)
	got, err = CalculateIntervals(rate, trip, "port")
	if err != nil || got.ZoneSurcharge != eur(125) || got.MinimumFareTopUp != eur(125) || got.Subtotal != eur(850) {
		t.Fatal(got, err)
	}
	got, err = CalculateIntervals(tariff(), []Trip{{1, 0}, {1, 0}, {1, 0}}, "")
	if err != nil || got.DistanceComponent != eur(1) {
		t.Fatal(got, err)
	}
}

func TestSchedule(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	later := now.Add(time.Hour)
	base, special := tariff(), tariff()
	special.EffectiveFrom = now
	special.EffectiveTo = later
	special.BaseFare = eur(500)
	tied := special
	tied.BaseFare = eur(600)
	for _, tc := range []struct {
		at   time.Time
		want Money
	}{
		{now.Add(-1), eur(300)}, {now, eur(500)}, {later.Add(-1), eur(500)}, {later, eur(300)},
	} {
		got, err := SelectTariff([]Tariff{base, special, tied}, tc.at)
		if err != nil || got.BaseFare != tc.want {
			t.Fatal(got, err)
		}
	}
	_, err := SelectTariff([]Tariff{special}, later)
	checkError(t, err, ErrNoTariff)
	special.EffectiveTo = now
	_, err = SelectTariff([]Tariff{special}, now)
	checkError(t, err, ErrInvalidInput)
}

func TestMeterValidation(t *testing.T) {
	for _, trip := range []Trip{{-1, 0}, {0, -1}, {math.NaN(), 0}, {0, math.Inf(1)}} {
		_, err := CalculateFare(tariff(), trip, "")
		checkError(t, err, ErrInvalidInput)
	}
	_, err := CalculateIntervals(tariff(), nil, "")
	checkError(t, err, ErrInvalidInput)
	for _, tc := range []struct {
		change func(*Tariff)
		want   error
	}{
		{func(r *Tariff) { r.CrossoverSpeedKPH = -1 }, ErrInvalidInput},
		{func(r *Tariff) { r.CrossoverSpeedKPH = math.NaN() }, ErrInvalidInput},
		{func(r *Tariff) { r.BaseFare = Money{} }, ErrInvalidCurrency},
		{func(r *Tariff) { r.PerKmRate = huf(5) }, ErrCurrencyMismatch},
		{func(r *Tariff) { r.PerMinRate = eur(-1) }, ErrInvalidInput},
		{func(r *Tariff) { r.MinimumFare = huf(0) }, ErrCurrencyMismatch},
		{func(r *Tariff) { r.PickupZones = map[string]ZoneRule{"a": {10, eur(1)}} }, ErrInvalidInput},
		{func(r *Tariff) { r.PickupZones = map[string]ZoneRule{"a": {Additive, eur(-1)}} }, ErrInvalidInput},
		{func(r *Tariff) { r.PickupZones = map[string]ZoneRule{"a": {SwapBase, huf(0)}} }, ErrCurrencyMismatch},
		{func(r *Tariff) { r.BaseFare = eur(math.MaxInt64) }, ErrOverflow},
		{func(r *Tariff) { r.PerKmRate = eur(math.MaxInt64) }, ErrOverflow},
		{func(r *Tariff) { r.PerMinRate = eur(math.MaxInt64) }, ErrOverflow},
	} {
		rate := tariff()
		tc.change(&rate)
		_, err := CalculateFare(rate, Trip{2000, 720}, "a")
		checkError(t, err, tc.want)
	}
}

func TestDualRoute(t *testing.T) {
	a, b := Route{10, 18}, Route{8, 30}
	opts := CapOptions{ToleranceMultiplier: 1.15, FixedBuffer: eur(100)}
	for _, tc := range []struct {
		actual int64
		status MeterStatus
		excess int64
	}{
		{3800, StatusOK, 0}, {3801, StatusWarning, 0}, {4470, StatusWarning, 0}, {4471, StatusFlagged, 1}, {4917, StatusFlagged, 447},
	} {
		got, err := EvaluateMeterCap(tariff(), a, b, eur(tc.actual), opts)
		if err != nil || got.Status != tc.status || got.HonestBound != eur(3800) || got.Cap != eur(4470) || got.Excess != eur(tc.excess) || got.ExcessRatio.Cmp(big.NewRat(tc.excess, 4470)) != 0 {
			t.Fatal(got, err)
		}
	}
	rate := tariff()
	rate.BaseFare = eur(0)
	got, err := EvaluateMeterCap(rate, Route{}, Route{}, eur(1), CapOptions{})
	if err != nil || got.ExcessRatio != nil || got.Status != StatusFlagged {
		t.Fatal(got, err)
	}
	rate.MinimumFare = eur(101)
	got, err = EvaluateMeterCap(rate, Route{}, Route{}, eur(117), CapOptions{ToleranceMultiplier: 1.15})
	if err != nil || got.Cap != eur(117) {
		t.Fatal(got, err)
	}
}

func TestCapValidation(t *testing.T) {
	for _, tc := range []struct {
		a, b   Route
		actual Money
		opts   CapOptions
		want   error
	}{
		{Route{-1, 1}, Route{}, eur(0), CapOptions{}, ErrInvalidInput},
		{Route{}, Route{1, math.Inf(1)}, eur(0), CapOptions{}, ErrInvalidInput},
		{Route{}, Route{}, eur(-1), CapOptions{}, ErrInvalidInput},
		{Route{}, Route{}, huf(1), CapOptions{}, ErrCurrencyMismatch},
		{Route{}, Route{}, eur(1), CapOptions{FixedBuffer: huf(0)}, ErrCurrencyMismatch},
		{Route{}, Route{}, eur(1), CapOptions{ToleranceMultiplier: 0.99}, ErrInvalidInput},
		{Route{}, Route{}, eur(1), CapOptions{FixedBuffer: eur(math.MaxInt64)}, ErrOverflow},
		{Route{}, Route{}, eur(1), CapOptions{ToleranceMultiplier: math.MaxFloat64}, ErrOverflow},
		{Route{math.MaxFloat64, 0}, Route{}, eur(1), CapOptions{}, ErrOverflow},
	} {
		_, err := EvaluateMeterCap(tariff(), tc.a, tc.b, tc.actual, tc.opts)
		checkError(t, err, tc.want)
	}
}
