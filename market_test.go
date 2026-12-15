package fare

import (
	"math"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestOvernightDST(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	policy := SurgePolicy{Location: loc, Windows: []SurgeWindow{{22 * 60, 3 * 60, 1.5}}}
	for _, tc := range []struct {
		utc  string
		want float64
	}{
		{"2026-03-28T20:59:59Z", 1}, {"2026-03-28T21:00:00Z", 1.5},
		{"2026-03-28T23:00:00Z", 1.5}, {"2026-03-29T00:59:59Z", 1.5},
		{"2026-03-29T01:00:00Z", 1},                                  // Spring skips from 01:59 to 03:00.
		{"2026-10-25T00:30:00Z", 1.5}, {"2026-10-25T01:30:00Z", 1.5}, // Both 02:30s.
		{"2026-10-25T02:00:00Z", 1},
	} {
		at, err := time.Parse(time.RFC3339, tc.utc)
		if err != nil {
			t.Fatal(err)
		}
		got, err := policy.Multiplier(at, "")
		if err != nil || got != tc.want {
			t.Errorf("%v: got %v, %v, want %v", at.In(loc), got, err, tc.want)
		}
	}
}

func TestDemandAndDisable(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 30, 0, 0, time.UTC)
	p := SurgePolicy{Location: time.UTC, Windows: []SurgeWindow{{720, 800, 1.2}, {700, 760, 1.5}},
		Zones: map[string]ZoneDemand{"a": {Multiplier: 2}, "b": {Multiplier: 3, SurgeDisabled: true}}, MaxMultiplier: 2.5}
	for zone, want := range map[string]float64{"a": 2.5, "b": 1, "c": 1.5} {
		got, err := p.Multiplier(at, zone)
		if err != nil || got != want {
			t.Error(zone, got, err)
		}
	}
	p.SurgeDisabled = true
	got, err := p.Multiplier(at, "a")
	if err != nil || got != 1 {
		t.Error(got, err)
	}
}

func TestMarketOrder(t *testing.T) {
	p := MarketPolicy{
		Surge: SurgePolicy{Zones: map[string]ZoneDemand{"airport": {Multiplier: 1.5}}},
		Corridors: []Corridor{
			{"city", "airport", 100, Override, eur(500)},
			{"airport", "city", 1, Override, eur(900)},
			{"airport", "city", 2, Cap, eur(1200)},
			{"airport", "city", 2, Override, eur(1800)},
		},
		StopFee: eur(50), StopMultiplier: 1.1,
	}
	req := MarketRequest{MeteredFare: eur(1000), From: "airport", To: "city", AdditionalStops: 2, Tolls: eur(100)}
	got, err := PriceMarket(p, req)
	want := MarketQuote{eur(1200), eur(352), eur(1552), eur(100), eur(1652), 2}
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	req.MeteredFare = eur(100)
	req.AdditionalStops = 0
	got, err = PriceMarket(p, req)
	if err != nil || got.JourneyFare != eur(150) {
		t.Fatal(got, err)
	}
	req.From, req.To = req.To, req.From
	got, err = PriceMarket(p, req)
	if err != nil || got.JourneyFare != eur(500) || got.CorridorIndex != 0 {
		t.Fatal(got, err)
	}
	req.To = "other"
	got, err = PriceMarket(p, req)
	if err != nil || got.JourneyFare != eur(100) || got.CorridorIndex != -1 {
		t.Fatal(got, err)
	}
	req.From = "airport"
	req.To = "city"
	req.MeteredFare = eur(math.MaxInt64)
	got, err = PriceMarket(p, req)
	if err != nil || got.GrossFare != eur(1200) {
		t.Fatal(got, err)
	}
}

func TestSurgeValidation(t *testing.T) {
	for _, p := range []SurgePolicy{
		{Windows: []SurgeWindow{{1, 2, 2}}},
		{Location: time.UTC, Windows: []SurgeWindow{{0, 0, 1}}},
		{Location: time.UTC, Windows: []SurgeWindow{{1, 1441, 1}}},
		{Location: time.UTC, Windows: []SurgeWindow{{1, 2, math.NaN()}}},
		{Zones: map[string]ZoneDemand{"": {Multiplier: -1}}},
		{MaxMultiplier: 0.99},
	} {
		_, err := p.Multiplier(time.Time{}, "")
		checkError(t, err, ErrInvalidInput)
	}
	p := SurgePolicy{Location: time.UTC, Windows: []SurgeWindow{{0, 1440, 2}}, Zones: map[string]ZoneDemand{"": {Multiplier: math.MaxFloat64}}}
	_, err := p.Multiplier(time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), "")
	checkError(t, err, ErrOverflow)
}

func TestMarketValidation(t *testing.T) {
	for _, tc := range []struct {
		change func(*MarketPolicy, *MarketRequest)
		want   error
	}{
		{func(_ *MarketPolicy, r *MarketRequest) { r.MeteredFare = eur(-1) }, ErrInvalidInput},
		{func(_ *MarketPolicy, r *MarketRequest) { r.AdditionalStops = -1 }, ErrInvalidInput},
		{func(_ *MarketPolicy, r *MarketRequest) { r.AdditionalStops = MaxAdditionalStops + 1 }, ErrInvalidInput},
		{func(_ *MarketPolicy, r *MarketRequest) { r.Tolls = huf(10) }, ErrCurrencyMismatch},
		{func(p *MarketPolicy, _ *MarketRequest) { p.StopFee = eur(-1) }, ErrInvalidInput},
		{func(p *MarketPolicy, _ *MarketRequest) { p.StopMultiplier = 0.1 }, ErrInvalidInput},
		{func(p *MarketPolicy, _ *MarketRequest) { p.Surge.MaxMultiplier = math.Inf(1) }, ErrInvalidInput},
		{func(p *MarketPolicy, _ *MarketRequest) { p.Corridors[0].Mode = 3 }, ErrInvalidInput},
		{func(p *MarketPolicy, _ *MarketRequest) { p.Corridors[0].Fare = huf(0) }, ErrCurrencyMismatch},
		{func(p *MarketPolicy, _ *MarketRequest) { p.Corridors[0].Fare = eur(-1) }, ErrInvalidInput},
		{func(p *MarketPolicy, _ *MarketRequest) { p.StopMultiplier = math.MaxFloat64 }, ErrOverflow},
		{func(p *MarketPolicy, _ *MarketRequest) { p.StopFee = eur(math.MaxInt64) }, ErrOverflow},
		{func(p *MarketPolicy, _ *MarketRequest) { p.StopFee = eur(math.MaxInt64 / 2) }, ErrOverflow},
		{func(_ *MarketPolicy, r *MarketRequest) { r.Tolls = eur(math.MaxInt64) }, ErrOverflow},
		{func(p *MarketPolicy, _ *MarketRequest) { p.Rounding = 99 }, ErrInvalidInput},
	} {
		p := MarketPolicy{Corridors: []Corridor{{"a", "b", 0, Override, eur(100)}}}
		r := MarketRequest{MeteredFare: eur(100), From: "a", To: "b", AdditionalStops: 2}
		tc.change(&p, &r)
		_, err := PriceMarket(p, r)
		checkError(t, err, tc.want)
	}
}

func TestStopRounding(t *testing.T) {
	p := MarketPolicy{StopMultiplier: 1.5}
	r := MarketRequest{MeteredFare: eur(1), AdditionalStops: 2}
	got, err := PriceMarket(p, r)
	// 1 × 1.5² rounds to 2. Rounding after each stop would produce 3.
	if err != nil || got.GrossFare != eur(2) {
		t.Fatal(got, err)
	}
	p.StopMultiplier = 1
	r.AdditionalStops = MaxAdditionalStops
	got, err = PriceMarket(p, r)
	if err != nil || got.GrossFare != eur(1) {
		t.Fatal(got, err)
	}
}

func TestZeroTimeRejectedForSurgeWindows(t *testing.T) {
	p := MarketPolicy{
		Surge: SurgePolicy{
			Location: time.UTC,
			Windows:  []SurgeWindow{{StartMinute: 22 * 60, EndMinute: 3 * 60, Multiplier: 1.5}},
		},
	}
	_, err := PriceMarket(p, MarketRequest{MeteredFare: eur(1000)})
	checkError(t, err, ErrInvalidInput)
}
