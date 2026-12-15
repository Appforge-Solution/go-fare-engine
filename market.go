package fare

import (
	"fmt"
	"math"
	"math/big"
	"time"
)

// SurgeWindow uses local minutes from midnight, inclusive start (0..1439)
// and exclusive end (0..1440). Start greater than end crosses midnight.
type SurgeWindow struct {
	StartMinute, EndMinute int
	Multiplier             float64
}

// ZoneDemand controls pickup-zone demand independently of time windows.
type ZoneDemand struct {
	Multiplier    float64
	SurgeDisabled bool
}

// SurgePolicy combines the highest active window with pickup-zone demand.
// Either disable switch takes precedence over all surge settings.
type SurgePolicy struct {
	Location      *time.Location // Required when evaluating windows.
	Windows       []SurgeWindow
	Zones         map[string]ZoneDemand
	MaxMultiplier float64 // Zero means no clamp.
	SurgeDisabled bool
}

// Multiplier returns the effective factor for display. PriceMarket keeps
// the exact rational factor for monetary calculations.
func (s SurgePolicy) Multiplier(at time.Time, zone string) (float64, error) {
	factor, err := s.factor(at, zone)
	if err != nil {
		return 0, err
	}
	f, _ := factor.Float64()
	if math.IsInf(f, 0) {
		return 0, ErrOverflow
	}
	return f, nil
}

func (s SurgePolicy) factor(at time.Time, zone string) (*big.Rat, error) {
	demand := s.Zones[zone]
	if s.SurgeDisabled || demand.SurgeDisabled {
		return integer(1), nil
	}
	if len(s.Windows) > 0 {
		if s.Location == nil {
			return nil, fmt.Errorf("%w: missing time zone", ErrInvalidInput)
		}
		if at.IsZero() {
			return nil, fmt.Errorf("%w: missing pickup time for surge window", ErrInvalidInput)
		}
	}
	zoneFactor, err := multiplierOrOne(demand.Multiplier)
	if err != nil {
		return nil, err
	}
	peak := integer(1)
	if len(s.Windows) > 0 {
		local := at.In(s.Location)
		minute := local.Hour()*60 + local.Minute()
		for _, w := range s.Windows {
			start, end := w.StartMinute, w.EndMinute
			if start < 0 || start >= 1440 || end < 0 || end > 1440 || start == end {
				return nil, fmt.Errorf("%w: surge window", ErrInvalidInput)
			}
			factor, err := multiplierOrOne(w.Multiplier)
			if err != nil {
				return nil, err
			}
			active := start < end && minute >= start && minute < end ||
				start > end && (minute >= start || minute < end)
			if active && factor.Cmp(peak) > 0 {
				peak = factor
			}
		}
	}
	peak.Mul(peak, zoneFactor)
	if s.MaxMultiplier != 0 {
		limit, err := multiplierOrOne(s.MaxMultiplier)
		if err != nil {
			return nil, err
		}
		if peak.Cmp(limit) > 0 {
			return limit, nil
		}
	}
	return peak, nil
}

// CorridorMode selects a fixed fare or a ceiling on the journey price.
type CorridorMode uint8

const (
	// Override replaces the computed journey price with the corridor fare.
	Override CorridorMode = iota
	// Cap limits the computed journey price to the corridor fare and never
	// raises a cheaper quote.
	Cap
)

// Corridor matches a directional pair. Higher priority wins. Ties use
// slice order. A cap never raises a cheaper quote.
type Corridor struct {
	From, To string
	Priority int
	Mode     CorridorMode
	Fare     Money
}

// MaxAdditionalStops bounds the work required for exact compounding.
const MaxAdditionalStops = 256

// MarketPolicy defines adjustments to the metered journey.
type MarketPolicy struct {
	Surge          SurgePolicy
	Corridors      []Corridor
	StopFee        Money
	StopMultiplier float64 // Applied once per additional stop, zero defaults to 1.
	Rounding       RoundingMode
}

// MarketRequest provides the pre-surge fare and the pickup instant.
type MarketRequest struct {
	MeteredFare     Money
	From, To        string
	At              time.Time
	AdditionalStops int
	Tolls           Money
}

// MarketQuote distinguishes the base journey price after corridor rules
// from the taxable price including stops and the total including tolls.
type MarketQuote struct {
	JourneyFare, StopCharge, GrossFare, Tolls, Total Money
	CorridorIndex                                    int // -1 when no corridor matched.
}

// PriceMarket applies surge, then a corridor, then compounded stop pricing
// plus a flat fee per stop. Tolls are added last.
func PriceMarket(p MarketPolicy, request MarketRequest) (MarketQuote, error) {
	var quote MarketQuote
	fare := request.MeteredFare
	if err := nonnegative(fare); err != nil {
		return quote, err
	}
	stops := request.AdditionalStops
	if stops < 0 || stops > MaxAdditionalStops {
		return quote, fmt.Errorf("%w: stop count", ErrInvalidInput)
	}
	tolls, err := optional(request.Tolls, fare.Currency)
	if err != nil {
		return quote, err
	}
	fee, err := optional(p.StopFee, fare.Currency)
	if err != nil {
		return quote, err
	}
	factor, err := p.Surge.factor(request.At, request.From)
	if err != nil {
		return quote, err
	}
	stopFactor, err := multiplierOrOne(p.StopMultiplier)
	if err != nil {
		return quote, err
	}

	index := -1
	for i, c := range p.Corridors {
		if c.From != request.From || c.To != request.To {
			continue
		}
		if index < 0 || c.Priority > p.Corridors[index].Priority {
			index = i
		}
	}

	// Resolve a bounded or fixed price before converting to int64. A large
	// intermediate surge may still produce a representable capped fare.
	raw := new(big.Rat).Mul(integer(fare.Amount), factor)
	if index >= 0 {
		c := p.Corridors[index]
		if c.From == "" || c.To == "" || (c.Mode != Override && c.Mode != Cap) {
			return quote, fmt.Errorf("%w: corridor", ErrInvalidInput)
		}
		if err := fare.check(c.Fare); err != nil {
			return quote, err
		}
		if err := nonnegative(c.Fare); err != nil {
			return quote, err
		}
		fixed := integer(c.Fare.Amount)
		if c.Mode == Override || raw.Cmp(fixed) > 0 {
			raw = fixed
		}
	}
	journey, err := rounded(raw, p.Rounding, fare.Currency)
	if err != nil {
		return quote, err
	}
	// Raise numerator and denominator independently to avoid rounding
	// between stops or repeatedly reducing large intermediate fractions.
	count := big.NewInt(int64(stops))
	compounded := new(big.Rat).SetFrac(
		new(big.Int).Exp(stopFactor.Num(), count, nil),
		new(big.Int).Exp(stopFactor.Denom(), count, nil),
	)
	gross, err := journey.scale(compounded, p.Rounding)
	if err != nil {
		return quote, err
	}
	fees, err := fee.scale(integer(int64(stops)), p.Rounding)
	if err != nil {
		return quote, err
	}
	gross, err = gross.Add(fees)
	if err != nil {
		return quote, err
	}
	total, err := gross.Add(tolls)
	if err != nil {
		return quote, err
	}
	return MarketQuote{
		JourneyFare: journey, StopCharge: Money{gross.Amount - journey.Amount, fare.Currency},
		GrossFare: gross, Tolls: tolls, Total: total, CorridorIndex: index,
	}, nil
}
