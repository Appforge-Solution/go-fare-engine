package fare

import (
	"errors"
	"math"
	"sync"
	"testing"
)

func eur(n int64) Money { return Money{n, EUR} }
func huf(n int64) Money { return Money{n, HUF} }

func checkError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func TestFromMajor(t *testing.T) {
	for _, c := range []Currency{EUR, USD, GBP, CHF, PLN, CZK, RON, AED, HUF, JPY, KRW} {
		want := Money{1995, c}
		amount := 19.95
		if c == HUF || c == JPY || c == KRW {
			amount = 14900
			want.Amount = 14900
		}
		got, err := FromMajor(amount, c)
		if err != nil || got != want {
			t.Errorf("%s: %v, %v", c, got, err)
		}
	}
	for _, tc := range []struct {
		amount float64
		c      Currency
		want   error
	}{
		{math.NaN(), USD, ErrInvalidInput}, {math.Inf(1), EUR, ErrInvalidInput}, {math.Inf(-1), HUF, ErrInvalidInput},
		{1.001, GBP, ErrPrecision}, {math.Nextafter(19.95, 20), EUR, ErrPrecision}, {0.5, HUF, ErrPrecision},
		{math.SmallestNonzeroFloat64, EUR, ErrPrecision}, {1e25, EUR, ErrOverflow}, {-1e25, JPY, ErrOverflow}, {1, "", ErrInvalidCurrency},
	} {
		_, err := FromMajor(tc.amount, tc.c)
		checkError(t, err, tc.want)
	}
}

func TestRegistration(t *testing.T) {
	for _, code := range []string{"", "gbp", "A2B", "EURO", "ÆA"} {
		_, err := RegisterCurrency(code, 2)
		checkError(t, err, ErrInvalidCurrency)
	}
	_, err := RegisterCurrency("EUR", 3)
	checkError(t, err, ErrInvalidCurrency)
	_, err = RegisterCurrency("XAA", 19)
	checkError(t, err, ErrInvalidCurrency)
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			c, err := RegisterCurrency("XTS", 3)
			if err != nil {
				t.Error(err)
				return
			}
			m, err := FromMajor(-1.005, c)
			if err != nil || m != (Money{-1005, c}) {
				t.Error(m, err)
			}
		})
	}
	wg.Wait()
}

func TestMoneyArithmetic(t *testing.T) {
	for _, tc := range []struct {
		op        func(Money) (Money, error)
		rhs, want Money
		err       error
	}{
		{eur(1).Add, eur(-3), eur(-2), nil}, {eur(1).Sub, eur(-3), eur(4), nil},
		{eur(1).Max, eur(2), eur(2), nil}, {eur(1).Min, eur(-2), eur(-2), nil},
		{eur(math.MaxInt64).Add, eur(1), Money{}, ErrOverflow}, {eur(math.MinInt64).Add, eur(-1), Money{}, ErrOverflow},
		{eur(math.MaxInt64).Sub, eur(-1), Money{}, ErrOverflow}, {eur(0).Sub, eur(math.MinInt64), Money{}, ErrOverflow},
		{eur(math.MinInt64).Sub, eur(math.MinInt64), eur(0), nil},
		{eur(1).Add, huf(0), Money{}, ErrCurrencyMismatch}, {eur(1).Sub, huf(1), Money{}, ErrCurrencyMismatch},
		{eur(1).Min, huf(1), Money{}, ErrCurrencyMismatch}, {eur(1).Max, huf(1), Money{}, ErrCurrencyMismatch},
	} {
		got, err := tc.op(tc.rhs)
		checkError(t, err, tc.err)
		if got != tc.want {
			t.Errorf("got %v, want %v", got, tc.want)
		}
	}
}

func TestRounding(t *testing.T) {
	for _, tc := range []struct {
		n    int64
		want [4]int64
	}{
		{5, [4]int64{3, 2, 3, 2}}, {-5, [4]int64{-3, -2, -2, -3}},
		{7, [4]int64{4, 4, 4, 3}}, {-7, [4]int64{-4, -4, -3, -4}}, {8, [4]int64{4, 4, 4, 4}},
	} {
		for i, want := range tc.want {
			got, err := eur(tc.n).MulBps(5000, RoundingMode(i))
			if err != nil || got != eur(want) {
				t.Errorf("%d mode %d: %v, %v", tc.n, i, got, err)
			}
		}
	}
	m, err := huf(10000).Percent(19.95, RoundHalfUp)
	if err != nil || m != huf(1995) {
		t.Fatal(m, err)
	}
	m, err = eur(math.MinInt64).MulBps(10000, RoundHalfUp)
	if err != nil || m != eur(math.MinInt64) {
		t.Fatal(m, err)
	}
	_, err = eur(math.MinInt64).MulBps(-10000, RoundHalfEven)
	checkError(t, err, ErrOverflow)
	_, err = eur(math.MaxInt64).MulBps(math.MaxInt64, RoundFloor)
	checkError(t, err, ErrOverflow)
	_, err = eur(1).Percent(math.NaN(), RoundFloor)
	checkError(t, err, ErrInvalidInput)
	_, err = eur(1).MulBps(10, 99)
	checkError(t, err, ErrInvalidInput)
	_, err = Money{}.MulBps(10, RoundCeil)
	checkError(t, err, ErrInvalidCurrency)
	_, err = FromMajor(9007199254740993, HUF)
	checkError(t, err, ErrPrecision)
}
