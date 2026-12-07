package indicators

// screen_metrics.py: adjusted-close returns and averages, close-based dollar volume.

import "github.com/shopspring/decimal"

// Return is the adjusted-close return over n sessions. bars must hold at least n+1.
func Return(bars []Bar, n int) decimal.Decimal {
	return Sub(Div(bars[len(bars)-1].AdjClose, bars[len(bars)-1-n].AdjClose), Int(1))
}

// MA is the mean adjusted close of the last n bars (of all of them when there are fewer).
func MA(bars []Bar, n int) decimal.Decimal {
	var window []decimal.Decimal
	for _, b := range Tail(bars, n) {
		window = append(window, b.AdjClose)
	}
	return Div(Sum(window), Int(int64(len(window))))
}

// DollarVolume20 is the 20-session mean of close times volume.
func DollarVolume20(bars []Bar) decimal.Decimal {
	var values []decimal.Decimal
	for _, b := range Tail(bars, 20) {
		values = append(values, Mul(b.Close, Int(b.Volume)))
	}
	return Div(Sum(values), Int(20))
}

// ScreenRS weighs the 20 and 60 session returns against the benchmark's.
func ScreenRS(bars []Bar, bench20, bench60 decimal.Decimal) decimal.Decimal {
	half := decimal.New(5, -1)
	return Add(Mul(half, Sub(Return(bars, 20), bench20)), Mul(half, Sub(Return(bars, 60), bench60)))
}

// ATRPct is ATR14 over the unadjusted close.
func ATRPct(bars []Bar) *decimal.Decimal {
	atr := ATR14(bars)
	if atr == nil {
		return nil
	}
	pct := Div(*atr, bars[len(bars)-1].Close)
	return &pct
}
