package indicators

import "github.com/shopspring/decimal"

const (
	ATRPeriod  = 14
	MinBarsATR = ATRPeriod + 1
)

// ATR14 is the mean of the last 14 true ranges; nil (Python's None) when fewer than 15 bars are given.
func ATR14(bars []Bar) *decimal.Decimal {
	if len(bars) < MinBarsATR {
		return nil
	}
	window := Tail(bars, MinBarsATR)
	ranges := make([]decimal.Decimal, 0, ATRPeriod)
	for i := 1; i < len(window); i++ {
		high, low, previous := window[i].High, window[i].Low, window[i-1].Close
		widest := Sub(high, low) // max() keeps the first of equal values, with its exponent
		for _, other := range []decimal.Decimal{Sub(high, previous).Abs(), Sub(low, previous).Abs()} {
			if other.GreaterThan(widest) {
				widest = other
			}
		}
		ranges = append(ranges, widest)
	}
	// The window holds exactly 14 ranges, so Python's Wilder loop over the later ones never runs.
	atr := Div(Sum(ranges), Int(ATRPeriod))
	return &atr
}

// AgentIndicators is price.indicators: float values, nil when the history is too short.
type AgentIndicators struct {
	LastClose   *float64 `json:"last_close"`
	ATR14       *float64 `json:"atr14"`
	MA20        *float64 `json:"ma20"`
	MA50        *float64 `json:"ma50"`
	MA200       *float64 `json:"ma200"`
	High20      *float64 `json:"high_20"`
	Low20       *float64 `json:"low_20"`
	High252     *float64 `json:"high_252"`
	Low252      *float64 `json:"low_252"`
	AvgVolume20 *float64 `json:"avg_volume_20"`
	VolumeRatio *float64 `json:"volume_ratio"`
	RS20        *float64 `json:"rs20"`
	RS60        *float64 `json:"rs60"`
}

func number(f float64) *float64 { return &f }

// Indicators is the point-in-time snapshot over already cut-off, ordered bars.
func Indicators(bars, spy []Bar) AgentIndicators {
	var out AgentIndicators
	if len(bars) > 0 {
		out.LastClose = number(Float(bars[len(bars)-1].Close))
	}
	if atr := ATR14(bars); atr != nil {
		out.ATR14 = number(Float(*atr))
	}
	// window is None below n bars, else the last n.
	window := func(n int) []Bar {
		if len(bars) < n {
			return nil
		}
		return Tail(bars, n)
	}
	meanClose := func(n int) *float64 {
		w := window(n)
		if w == nil {
			return nil
		}
		total := 0.0
		for _, b := range w {
			total += Float(b.Close)
		}
		return number(total / float64(n))
	}
	extreme := func(n int, value func(Bar) float64, better func(a, b float64) bool) *float64 {
		w := window(n)
		if w == nil {
			return nil
		}
		best := value(w[0])
		for _, b := range w[1:] {
			if v := value(b); better(v, best) {
				best = v
			}
		}
		return number(best)
	}
	high := func(n int) *float64 {
		return extreme(n, func(b Bar) float64 { return Float(b.High) }, func(a, b float64) bool { return a > b })
	}
	low := func(n int) *float64 {
		return extreme(n, func(b Bar) float64 { return Float(b.Low) }, func(a, b float64) bool { return a < b })
	}
	out.MA20, out.MA50, out.MA200 = meanClose(20), meanClose(50), meanClose(200)
	out.High20, out.Low20, out.High252, out.Low252 = high(20), low(20), high(252), low(252)
	if w := window(20); w != nil {
		var total int64
		for _, b := range w {
			total += b.Volume
		}
		average := float64(total) / 20
		out.AvgVolume20 = number(average)
		if average != 0 {
			out.VolumeRatio = number(float64(w[len(w)-1].Volume) / average)
		}
	}
	strength := func(days int) *float64 {
		need := days + 1
		if len(bars) < need || len(spy) < need {
			return nil
		}
		own := Float(bars[len(bars)-1].AdjClose)/Float(bars[len(bars)-need].AdjClose) - 1
		market := Float(spy[len(spy)-1].AdjClose)/Float(spy[len(spy)-need].AdjClose) - 1
		return number(own - market)
	}
	out.RS20, out.RS60 = strength(20), strength(60)
	return out
}
