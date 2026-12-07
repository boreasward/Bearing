package basis

import (
	"math"
	"sort"
	"strconv"
	"time"

	"github.com/shopspring/decimal"
)

// Share-basis conversion of daily bars and prices (execution/basis.py), pure and market-agnostic.
//
// Bars read at one cutoff are, as a whole, in the share basis after the last split known at that cutoff. Anything stored
// when it happened (plan levels before their split adjustment, trade prices, a week-start share count) is in the basis of
// that day; to compare the two, the bars or one price are moved to the basis in effect on that day: prices are multiplied
// by the product of the factors of every split that took effect after it, volume divided by the same number. A split on
// day S is in effect from S on.

// Split is a stock split taking effect on Day: a factor above 1 is a forward split (2 for 2-for-1), below 1 a reverse
// split (0.1 for 1-for-10). Day is a calendar date (the time of day is ignored).
type Split struct {
	Day    time.Time
	Factor decimal.Decimal
}

// SortSplits orders splits as Python's sorted() orders (date, Decimal) tuples.
func SortSplits(splits []Split) []Split {
	sorted := append([]Split(nil), splits...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if c := compareDays(sorted[i].Day, sorted[j].Day); c != 0 {
			return c < 0
		}
		return sorted[i].Factor.Cmp(sorted[j].Factor) < 0
	})
	return sorted
}

// compareDays compares two dates by calendar day.
func compareDays(a, b time.Time) int {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	switch {
	case ay != by:
		return cmpInt(ay, by)
	case am != bm:
		return cmpInt(int(am), int(bm))
	}
	return cmpInt(ad, bd)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// DayBefore reports whether a is a calendar day before b.
func DayBefore(a, b time.Time) bool { return compareDays(a, b) < 0 }

// FactorAfter is the product of the factors of the splits that took effect after day (1 when none).
func FactorAfter(splits []Split, day time.Time) decimal.Decimal {
	factor := FromInt(1)
	for _, split := range splits {
		if compareDays(split.Day, day) > 0 {
			factor = Mul(factor, split.Factor)
		}
	}
	return factor
}

// PriceAsOf moves one Decimal price to the basis in effect on day (it stays a Decimal).
func PriceAsOf(price decimal.Decimal, splits []Split, day time.Time) decimal.Decimal {
	factor := FactorAfter(splits, day)
	if factor.Equal(FromInt(1)) {
		return price
	}
	return Mul(price, factor)
}

// PriceAsOfFloat is the same for a float price: the product is rounded to the stored 6 places, so no 1e-14 tail is left.
func PriceAsOfFloat(price float64, splits []Split, day time.Time) float64 {
	factor := FactorAfter(splits, day)
	if factor.Equal(FromInt(1)) {
		return price
	}
	return scaledFloat(price, factor)
}

func scaledFloat(value float64, factor decimal.Decimal) float64 {
	f, _ := factor.Float64()
	return pyRound(value*f, 6)
}

// pyRound is round(x, digits) of a float: the exact binary value rounded half-even to digits places, read back as the
// closest float. strconv formats with exactly that rounding.
func pyRound(x float64, digits int) float64 {
	if math.IsNaN(x) || math.IsInf(x, 0) {
		return x
	}
	rounded, err := strconv.ParseFloat(strconv.FormatFloat(x, 'f', digits, 64), 64)
	if err != nil {
		return x
	}
	return rounded
}

// Bar is a daily bar as the readers return it: prices as floats (read_bars converts the NUMERIC columns), the volume as
// an integer. Bars with Decimal prices (the bars_by_ids rows) are moved with BarsAsOfDecimal.
type Bar struct {
	PriceDate time.Time
	Open      float64
	High      float64
	Low       float64
	Close     float64
	AdjClose  float64
	Volume    int64
	// SplitFactor and the remaining stored columns are not touched by the move.
	SplitFactor float64
}

// BarsAsOf moves bars (all in the basis after every split in splits) to the basis in effect on day. Every bar gets the same
// factor, so the series stays continuous. With no split after day the input slice is returned as it is; otherwise new
// bars, the input is never changed.
func BarsAsOf(bars []Bar, splits []Split, day time.Time) []Bar {
	factor := FactorAfter(splits, day)
	if factor.Equal(FromInt(1)) {
		return bars
	}
	moved := make([]Bar, len(bars))
	for i, bar := range bars {
		row := bar
		row.Open = scaledFloat(bar.Open, factor)
		row.High = scaledFloat(bar.High, factor)
		row.Low = scaledFloat(bar.Low, factor)
		row.Close = scaledFloat(bar.Close, factor)
		row.AdjClose = scaledFloat(bar.AdjClose, factor)
		row.Volume = scaledVolume(bar.Volume, factor)
		moved[i] = row
	}
	return moved
}

// scaledVolume is int(round(Decimal(volume) / factor)): the quotient rounded half-even to a whole number.
func scaledVolume(volume int64, factor decimal.Decimal) int64 {
	q := MustQuo(FromInt(volume), factor)
	return Quantize(q, 0, HalfEven).v.IntPart()
}

// DecimalBar is a bar whose prices are Decimals.
type DecimalBar struct {
	PriceDate time.Time
	Open      *decimal.Decimal
	High      *decimal.Decimal
	Low       *decimal.Decimal
	Close     *decimal.Decimal
	AdjClose  *decimal.Decimal
	Volume    *int64
}

// BarsAsOfDecimal is BarsAsOf for Decimal bars: prices are multiplied exactly, the volume is divided and rounded.
func BarsAsOfDecimal(bars []DecimalBar, splits []Split, day time.Time) []DecimalBar {
	factor := FactorAfter(splits, day)
	if factor.Equal(FromInt(1)) {
		return bars
	}
	scale := func(p *decimal.Decimal) *decimal.Decimal {
		if p == nil {
			return nil
		}
		v := Mul(*p, factor)
		return &v
	}
	moved := make([]DecimalBar, len(bars))
	for i, bar := range bars {
		row := bar
		row.Open, row.High, row.Low, row.Close, row.AdjClose = scale(bar.Open), scale(bar.High), scale(bar.Low), scale(bar.Close), scale(bar.AdjClose)
		if bar.Volume != nil {
			v := scaledVolume(*bar.Volume, factor)
			row.Volume = &v
		}
		moved[i] = row
	}
	return moved
}
