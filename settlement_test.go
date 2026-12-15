package fare

import (
	"math"
	"math/rand/v2"
	"testing"
)

func TestSettlement(t *testing.T) {
	in := SettlementInput{GrossFare: eur(12700), VATRateBps: 2700, CommissionRateBps: 1500, Tolls: eur(500), PromoDiscount: eur(2500)}
	got, err := Settle(in)
	want := Settlement{eur(12700), eur(500), eur(2500), eur(10700), eur(10000), eur(2700), eur(1500), eur(8500), eur(9000)}
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	in.CommissionBasis = CommissionOnGross
	got, err = Settle(in)
	if err != nil || got.PlatformCommission != eur(1905) || got.DriverPayout != eur(8095) {
		t.Fatal(got, err)
	}
	override := int64(0)
	in.DriverCommissionRateBps = &override
	got, err = Settle(in)
	if err != nil || got.PlatformCommission != eur(0) {
		t.Fatal(got, err)
	}
	low, high := eur(200), eur(600)
	in.MinimumCommission = &low
	in.MaximumCommission = &high
	got, err = Settle(in)
	if err != nil || got.PlatformCommission != low {
		t.Fatal(got, err)
	}
	override = 1000
	got, err = Settle(in)
	if err != nil || got.PlatformCommission != high {
		t.Fatal(got, err)
	}
}

func TestSettlementSweep(t *testing.T) {
	rng := rand.New(rand.NewPCG(45, 99))
	for _, c := range []Currency{EUR, HUF} {
		for i := range 10000 {
			gross := rng.Int64N(1_000_000_000)
			if i < 100 {
				gross = int64(i)
			}
			tolls := rng.Int64N(10000)
			discount := rng.Int64N(gross + 1)
			in := SettlementInput{
				GrossFare: Money{gross, c}, Tolls: Money{tolls, c},
				VATRateBps:        []int64{0, 1900, 2700, rng.Int64N(10001)}[i%4],
				CommissionRateBps: rng.Int64N(5001), CommissionBasis: CommissionBasis(rng.IntN(2)),
				Rounding: RoundingMode(rng.IntN(4)),
			}
			// A rounded-up tax on a tiny fare may leave less than a rounded-up
			// gross commission. Limit it to the available net for these valid cases.
			if in.CommissionBasis == CommissionOnGross && gross < 100 {
				limit := Money{gross / 2, c}
				in.MaximumCommission = &limit
			}
			original, err := Settle(in)
			if err != nil {
				t.Fatalf("%+v: %v", in, err)
			}
			in.PromoDiscount = Money{discount, c}
			s, err := Settle(in)
			if err != nil {
				t.Fatal(in, err)
			}
			if err = s.VerifyInvariants(); err != nil {
				t.Fatal(s, err)
			}
			if s.NetBeforeVAT.Amount+s.VATAmount.Amount != gross ||
				s.VATAmount.Amount+s.DriverPayout.Amount+s.PlatformCommission.Amount != gross ||
				s.DriverTotalTransfer.Amount != s.DriverPayout.Amount+tolls ||
				s.RiderTotalCharge.Amount != gross+tolls-discount {
				t.Fatalf("unbalanced %+v => %+v", in, s)
			}
			original.RiderPromoDiscount = in.PromoDiscount
			original.RiderTotalCharge.Amount -= discount
			if original != s {
				t.Fatalf("promotion changed settlement: %+v vs %+v", original, s)
			}
		}
	}
}

func TestInvariantCorruption(t *testing.T) {
	good, err := Settle(SettlementInput{GrossFare: huf(14900), VATRateBps: 2700, CommissionRateBps: 1500})
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Settlement){
		func(s *Settlement) { s.Tolls.Currency = EUR },
		func(s *Settlement) { s.DriverPayout.Amount = -1 },
		func(s *Settlement) { s.RiderPromoDiscount.Amount = 14901 },
		func(s *Settlement) { s.VATAmount.Amount++ },
		func(s *Settlement) { s.PlatformCommission.Amount++ },
		func(s *Settlement) { s.DriverTotalTransfer.Amount++ },
		func(s *Settlement) { s.RiderTotalCharge.Amount++ },
	} {
		bad := good
		change(&bad)
		checkError(t, bad.VerifyInvariants(), ErrInvariant)
	}
}

func TestSettlementLimits(t *testing.T) {
	neg, high, low, other := eur(-1), eur(100), eur(50), huf(0)
	invalid := int64(-1)
	for _, tc := range []struct {
		in   SettlementInput
		want error
	}{
		{SettlementInput{}, ErrInvalidCurrency},
		{SettlementInput{GrossFare: eur(1), Tolls: other}, ErrCurrencyMismatch},
		{SettlementInput{GrossFare: eur(1), PromoDiscount: other}, ErrCurrencyMismatch},
		{SettlementInput{GrossFare: eur(1), PromoDiscount: eur(2)}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), VATRateBps: 10001}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), CommissionRateBps: -1}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), DriverCommissionRateBps: &invalid}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), MinimumCommission: &high}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), MaximumCommission: &neg}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), MinimumCommission: &other}, ErrCurrencyMismatch},
		{SettlementInput{GrossFare: eur(1), MinimumCommission: &high, MaximumCommission: &low}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), Rounding: 4}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(1), CommissionBasis: 2}, ErrInvalidInput},
		{SettlementInput{GrossFare: eur(math.MaxInt64), Tolls: eur(1)}, ErrOverflow},
		{SettlementInput{GrossFare: eur(math.MaxInt64), VATRateBps: 1900, Tolls: eur(1)}, ErrOverflow},
	} {
		_, err := Settle(tc.in)
		checkError(t, err, tc.want)
	}
	s, err := Settle(SettlementInput{GrossFare: eur(math.MaxInt64), VATRateBps: 1900, Tolls: eur(1), PromoDiscount: eur(math.MaxInt64)})
	if err != nil || s.RiderTotalCharge != eur(1) || s.VerifyInvariants() != nil {
		t.Fatal(s, err)
	}
}

func TestVATResidualUnit(t *testing.T) {
	for _, tc := range []struct {
		mode RoundingMode
		tax  int64
	}{
		{RoundHalfUp, 1}, {RoundHalfEven, 0}, {RoundFloor, 0}, {RoundCeil, 1},
	} {
		s, err := Settle(SettlementInput{GrossFare: huf(1), VATRateBps: 10000, Rounding: tc.mode})
		if err != nil || s.VATAmount != huf(tc.tax) || s.DriverPayout != huf(1-tc.tax) || s.VerifyInvariants() != nil {
			t.Fatal(tc, s, err)
		}
	}
}
