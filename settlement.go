package fare

import (
	"errors"
	"fmt"
	"math/big"
)

// ErrInvariant indicates an inconsistent settlement ledger.
var ErrInvariant = errors.New("fare: settlement invariant failed")

// CommissionBasis selects the amount to which the commission rate applies.
type CommissionBasis uint8

const (
	// CommissionOnNet applies the commission rate to the fare net of VAT.
	CommissionOnNet CommissionBasis = iota
	// CommissionOnGross applies the commission rate to the VAT-inclusive fare.
	CommissionOnGross
)

// SettlementInput describes one VAT-inclusive ride. Rates range from 0
// to 10000 basis points. A non-nil driver rate replaces the standard rate,
// including when the override is zero. Commission limits are optional.
type SettlementInput struct {
	GrossFare, Tolls, PromoDiscount      Money
	VATRateBps, CommissionRateBps        int64
	DriverCommissionRateBps              *int64
	CommissionBasis                      CommissionBasis
	MinimumCommission, MaximumCommission *Money
	Rounding                             RoundingMode
}

// Settlement keeps the rider, tax, platform and driver amounts separate.
// PlatformCommission is before the platform-funded promotion.
type Settlement struct {
	GrossRideFare, Tolls, RiderPromoDiscount, RiderTotalCharge Money
	NetBeforeVAT, VATAmount                                    Money
	PlatformCommission, DriverPayout, DriverTotalTransfer      Money
}

func validRate(bps int64) bool { return bps >= 0 && bps <= 10000 }

// Settle rounds inclusive VAT once, then assigns residual minor units by
// subtraction. A promotion may consume the whole ride but never the tolls.
// Commission exceeding the net ride is rejected to avoid negative payouts.
func Settle(in SettlementInput) (Settlement, error) {
	var zero Settlement
	gross := in.GrossFare
	if err := nonnegative(gross); err != nil {
		return zero, err
	}
	tolls, err := optional(in.Tolls, gross.Currency)
	if err != nil {
		return zero, err
	}
	promo, err := optional(in.PromoDiscount, gross.Currency)
	if err != nil {
		return zero, err
	}
	if promo.Amount > gross.Amount {
		return zero, fmt.Errorf("%w: promo exceeds ride", ErrInvalidInput)
	}
	if !validRate(in.VATRateBps) || !validRate(in.CommissionRateBps) {
		return zero, fmt.Errorf("%w: basis points", ErrInvalidInput)
	}
	rate := in.CommissionRateBps
	if in.DriverCommissionRateBps != nil {
		rate = *in.DriverCommissionRateBps
		if !validRate(rate) {
			return zero, fmt.Errorf("%w: driver rate", ErrInvalidInput)
		}
	}
	vat, err := gross.scale(big.NewRat(in.VATRateBps, 10000+in.VATRateBps), in.Rounding)
	if err != nil {
		return zero, err
	}
	net := Money{gross.Amount - vat.Amount, gross.Currency}
	basis := net
	switch in.CommissionBasis {
	case CommissionOnGross:
		basis = gross
	case CommissionOnNet:
	default:
		return zero, fmt.Errorf("%w: commission basis", ErrInvalidInput)
	}
	commission, err := basis.MulBps(rate, in.Rounding)
	if err != nil {
		return zero, err
	}
	for _, limit := range []*Money{in.MinimumCommission, in.MaximumCommission} {
		if limit == nil {
			continue
		}
		if err := gross.check(*limit); err != nil {
			return zero, err
		}
		if err := nonnegative(*limit); err != nil {
			return zero, err
		}
	}
	if in.MinimumCommission != nil {
		commission.Amount = max(commission.Amount, in.MinimumCommission.Amount)
	}
	if in.MaximumCommission != nil {
		if in.MinimumCommission != nil && in.MinimumCommission.Amount > in.MaximumCommission.Amount {
			return zero, fmt.Errorf("%w: inverted commission limits", ErrInvalidInput)
		}
		commission.Amount = min(commission.Amount, in.MaximumCommission.Amount)
	}
	if commission.Amount > net.Amount {
		return zero, fmt.Errorf("%w: commission exceeds net", ErrInvalidInput)
	}
	payout := Money{net.Amount - commission.Amount, gross.Currency}
	transfer, err := payout.Add(tolls)
	if err != nil {
		return zero, err
	}
	discounted := Money{gross.Amount - promo.Amount, gross.Currency}
	charge, err := discounted.Add(tolls)
	if err != nil {
		return zero, err
	}
	return Settlement{
		GrossRideFare: gross, Tolls: tolls, RiderPromoDiscount: promo, RiderTotalCharge: charge,
		NetBeforeVAT: net, VATAmount: vat, PlatformCommission: commission,
		DriverPayout: payout, DriverTotalTransfer: transfer,
	}, nil
}

// VerifyInvariants checks currencies, signs and accounting identities,
// including after a settlement has been stored or transmitted. It cannot
// verify the original tax or commission policy from totals alone.
func (s Settlement) VerifyInvariants() error {
	gross := s.GrossRideFare
	for _, m := range []Money{gross, s.Tolls, s.RiderPromoDiscount, s.RiderTotalCharge, s.NetBeforeVAT, s.VATAmount, s.PlatformCommission, s.DriverPayout, s.DriverTotalTransfer} {
		if err := gross.check(m); err != nil {
			return fmt.Errorf("%w: %w", ErrInvariant, err)
		}
		if m.Amount < 0 {
			return fmt.Errorf("%w: negative amount", ErrInvariant)
		}
	}
	if s.RiderPromoDiscount.Amount > gross.Amount {
		return fmt.Errorf("%w: promo", ErrInvariant)
	}
	// Differences of two nonnegative int64 values cannot overflow.
	switch {
	case gross.Amount-s.VATAmount.Amount != s.NetBeforeVAT.Amount:
		return fmt.Errorf("%w: VAT", ErrInvariant)
	case s.NetBeforeVAT.Amount-s.PlatformCommission.Amount != s.DriverPayout.Amount:
		return fmt.Errorf("%w: driver payout", ErrInvariant)
	case s.DriverTotalTransfer.Amount-s.Tolls.Amount != s.DriverPayout.Amount:
		return fmt.Errorf("%w: transfer", ErrInvariant)
	case s.RiderTotalCharge.Amount-s.Tolls.Amount != gross.Amount-s.RiderPromoDiscount.Amount:
		return fmt.Errorf("%w: rider charge", ErrInvariant)
	}
	return nil
}
