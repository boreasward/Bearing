package execport

// execution/basis.py: share-basis conversion. Bars read at one cutoff are all in the share basis after the last split
// known then; anything stored when it happened is in the basis of that day. To compare, move the bars (or one price) to
// the basis in effect on that day: multiply prices by the product of the factors of every split after it, divide volume
// by the same number. A split on day S is in effect from S on.

import (
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// storedPlaces: daily bars are stored with 6 decimals, so a converted float comes back at that precision.
const storedPlaces = 6

// Split is one (effective day, factor); a factor above 1 is a forward split.
type Split struct {
	Day    time.Time
	Factor decimal.Decimal
}

// FactorAfter is the product of the factors of the splits that took effect after day (1 when none).
func FactorAfter(splits []Split, day time.Time) decimal.Decimal {
	factor := indicators.Int(1)
	for _, s := range splits {
		if s.Day.After(day) {
			factor = indicators.Mul(factor, s.Factor)
		}
	}
	return factor
}

// PriceAsOf moves one price to the basis in effect on day.
func PriceAsOf(price decimal.Decimal, splits []Split, day time.Time) decimal.Decimal {
	factor := FactorAfter(splits, day)
	if factor.Equal(indicators.Int(1)) {
		return price
	}
	return indicators.Mul(price, factor)
}

// BarsAsOf moves a whole series to the basis in effect on day. With no split after day the input is returned as is.
// The bars' prices are the floats the repository reads, so the product is a float rounded to the stored precision.
func BarsAsOf(bars []indicators.Bar, splits []Split, day time.Time) []indicators.Bar {
	factor := FactorAfter(splits, day)
	if factor.Equal(indicators.Int(1)) {
		return bars
	}
	f := indicators.Float(factor)
	scaled := func(v decimal.Decimal) decimal.Decimal {
		product := indicators.Float(v) * f
		rounded, _ := strconv.ParseFloat(strconv.FormatFloat(product, 'f', storedPlaces, 64), 64) // always parses
		return indicators.FromFloat(rounded)
	}
	moved := make([]indicators.Bar, len(bars))
	for i, b := range bars {
		b.Open, b.High, b.Low = scaled(b.Open), scaled(b.High), scaled(b.Low)
		b.Close, b.AdjClose = scaled(b.Close), scaled(b.AdjClose)
		b.Volume = indicators.HalfEven(indicators.Div(indicators.Int(b.Volume), factor), 0).IntPart()
		moved[i] = b
	}
	return moved
}
