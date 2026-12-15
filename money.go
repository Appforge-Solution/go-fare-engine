// Package fare calculates taximeter fares, market prices, route-based meter
// limits and VAT-inclusive settlement in integer currency minor units.
package fare

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"sync"
)

// Sentinel errors. Functions wrap them with context, so match with errors.Is.
var (
	// ErrCurrencyMismatch is returned when an operation combines amounts in
	// different currencies. The engine never converts currencies implicitly.
	ErrCurrencyMismatch = errors.New("fare: currency mismatch")
	// ErrInvalidCurrency is returned for a code that is not three uppercase
	// letters, an unregistered currency, or a conflicting exponent.
	ErrInvalidCurrency = errors.New("fare: invalid currency or exponent")
	// ErrOverflow is returned when a result does not fit in int64 minor units.
	ErrOverflow = errors.New("fare: minor units exceed int64")
	// ErrPrecision is returned when a major-unit amount has more decimals
	// than the currency's exponent allows (for example 19.955 EUR).
	ErrPrecision = errors.New("fare: fractional minor units")
	// ErrInvalidInput is returned for negative amounts, out-of-range rates,
	// unknown modes and other invalid arguments.
	ErrInvalidInput = errors.New("fare: invalid input")
)

// Currency is an uppercase three-letter code. Exponents describe the units
// used by the ledger, which may differ from a payment processor's convention.
type Currency string

// Built-in currencies. Register others with RegisterCurrency.
const (
	// HUF is the Hungarian forint, ledgered in whole forints (exponent 0).
	HUF Currency = "HUF"
	// JPY is the Japanese yen (exponent 0).
	JPY Currency = "JPY"
	// KRW is the South Korean won (exponent 0).
	KRW Currency = "KRW"
	// EUR is the euro, ledgered in cents (exponent 2).
	EUR Currency = "EUR"
	// USD is the US dollar, ledgered in cents (exponent 2).
	USD Currency = "USD"
	// GBP is the pound sterling, ledgered in pence (exponent 2).
	GBP Currency = "GBP"
	// CHF is the Swiss franc, ledgered in centimes (exponent 2).
	CHF Currency = "CHF"
	// PLN is the Polish złoty, ledgered in grosze (exponent 2).
	PLN Currency = "PLN"
	// CZK is the Czech koruna (exponent 2).
	CZK Currency = "CZK"
	// RON is the Romanian leu, ledgered in bani (exponent 2).
	RON Currency = "RON"
	// AED is the UAE dirham, ledgered in fils (exponent 2).
	AED Currency = "AED"
)

var (
	currencyMu sync.RWMutex
	exponents  = map[Currency]uint8{
		HUF: 0, JPY: 0, KRW: 0, EUR: 2, USD: 2, GBP: 2, CHF: 2, PLN: 2, CZK: 2, RON: 2, AED: 2,
	}
)

// RegisterCurrency adds a code for the life of the process. Repeating the
// same registration is safe. Changing an existing exponent is forbidden.
func RegisterCurrency(code string, exponent uint8) (Currency, error) {
	if len(code) != 3 || exponent > 18 {
		return "", ErrInvalidCurrency
	}
	for _, c := range code {
		if c < 'A' || c > 'Z' {
			return "", ErrInvalidCurrency
		}
	}
	currencyMu.Lock()
	defer currencyMu.Unlock()
	c := Currency(code)
	if old, ok := exponents[c]; ok && old != exponent {
		return "", ErrInvalidCurrency
	}
	exponents[c] = exponent
	return c, nil
}

// Exponent returns the number of fractional major-unit digits.
func (c Currency) Exponent() (uint8, error) {
	currencyMu.RLock()
	defer currencyMu.RUnlock()
	e, ok := exponents[c]
	if !ok {
		return 0, ErrInvalidCurrency
	}
	return e, nil
}

// Money stores signed minor units. Pricing inputs must be nonnegative.
type Money struct {
	Amount   int64
	Currency Currency
}

// FromMajor interprets the shortest round-tripping decimal representation
// of amount. It never rounds away fractions of a minor unit.
func FromMajor(amount float64, currency Currency) (Money, error) {
	exponent, err := currency.Exponent()
	if err != nil {
		return Money{}, err
	}
	r, err := decimal(amount)
	if err != nil {
		return Money{}, err
	}
	scale := int64(1)
	for range exponent {
		scale *= 10
	}
	r.Mul(r, integer(scale))
	if !r.IsInt() {
		return Money{}, ErrPrecision
	}
	if !r.Num().IsInt64() {
		return Money{}, ErrOverflow
	}
	v := r.Num().Int64()
	if v >= (1<<53) || v <= -(1<<53) {
		return Money{}, ErrPrecision
	}
	return Money{v, currency}, nil
}

func decimal(v float64) (*big.Rat, error) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, ErrInvalidInput
	}
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(v, 'g', -1, 64))
	if !ok {
		return nil, ErrInvalidInput
	}
	return r, nil
}

func integer(n int64) *big.Rat { return new(big.Rat).SetInt64(n) }

// RoundingMode controls how fractional minor units become integers.
type RoundingMode uint8

const (
	RoundHalfUp   RoundingMode = iota // Nearest, with ties away from zero.
	RoundHalfEven                     // Nearest, with ties to the even integer.
	RoundCeil                         // Toward positive infinity.
	RoundFloor                        // Toward negative infinity.
)

func rounded(r *big.Rat, mode RoundingMode, c Currency) (Money, error) {
	q, rem := new(big.Int), new(big.Int)
	q.QuoRem(r.Num(), r.Denom(), rem)
	var adjust bool
	switch mode {
	case RoundHalfUp, RoundHalfEven:
		rem.Abs(rem)
		cmp := rem.Lsh(rem, 1).Cmp(r.Denom())
		adjust = cmp > 0 || cmp == 0 && (mode == RoundHalfUp || q.Bit(0) == 1)
	case RoundCeil:
		adjust = rem.Sign() > 0
	case RoundFloor:
		adjust = rem.Sign() < 0
	default:
		return Money{}, fmt.Errorf("%w: rounding mode", ErrInvalidInput)
	}
	if adjust {
		q.Add(q, big.NewInt(int64(r.Sign())))
	}
	if !q.IsInt64() {
		return Money{}, ErrOverflow
	}
	return Money{q.Int64(), c}, nil
}

func (m Money) check(other Money) error {
	if m.Currency != other.Currency {
		return ErrCurrencyMismatch
	}
	_, err := m.Currency.Exponent()
	return err
}

// Add returns the checked sum.
func (m Money) Add(other Money) (Money, error) {
	if err := m.check(other); err != nil {
		return Money{}, err
	}
	n := m.Amount + other.Amount
	if other.Amount > 0 && n < m.Amount || other.Amount < 0 && n > m.Amount {
		return Money{}, ErrOverflow
	}
	return Money{n, m.Currency}, nil
}

// Sub returns the checked difference.
func (m Money) Sub(other Money) (Money, error) {
	if err := m.check(other); err != nil {
		return Money{}, err
	}
	n := m.Amount - other.Amount
	if other.Amount > 0 && n > m.Amount || other.Amount < 0 && n < m.Amount {
		return Money{}, ErrOverflow
	}
	return Money{n, m.Currency}, nil
}

// Max returns the larger amount.
func (m Money) Max(other Money) (Money, error) {
	if err := m.check(other); err != nil {
		return Money{}, err
	}
	return Money{max(m.Amount, other.Amount), m.Currency}, nil
}

// Min returns the smaller amount.
func (m Money) Min(other Money) (Money, error) {
	if err := m.check(other); err != nil {
		return Money{}, err
	}
	return Money{min(m.Amount, other.Amount), m.Currency}, nil
}

func (m Money) scale(factor *big.Rat, mode RoundingMode) (Money, error) {
	if _, err := m.Currency.Exponent(); err != nil {
		return Money{}, err
	}
	return rounded(new(big.Rat).Mul(integer(m.Amount), factor), mode, m.Currency)
}

// MulBps applies a rate in basis points (1500 means 15 percent).
func (m Money) MulBps(bps int64, mode RoundingMode) (Money, error) {
	return m.scale(big.NewRat(bps, 10000), mode)
}

// Percent applies a percentage (15 means 15 percent).
func (m Money) Percent(percent float64, mode RoundingMode) (Money, error) {
	r, err := decimal(percent)
	if err != nil {
		return Money{}, err
	}
	return m.scale(r.Quo(r, integer(100)), mode)
}

func nonnegative(m Money) error {
	if _, err := m.Currency.Exponent(); err != nil {
		return err
	}
	if m.Amount < 0 {
		return fmt.Errorf("%w: negative amount", ErrInvalidInput)
	}
	return nil
}

// An omitted optional amount is zero in the transaction currency. An
// explicitly denominated zero must still match.
func optional(m Money, c Currency) (Money, error) {
	if m == (Money{}) {
		return Money{Currency: c}, nil
	}
	if m.Currency != c {
		return Money{}, ErrCurrencyMismatch
	}
	return m, nonnegative(m)
}
