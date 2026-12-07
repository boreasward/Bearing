// Package swings ports analysis/swings.py: swing points of a daily bar series.
//
// A swing high is a session whose high is strictly above the highs of the k sessions before it and not below those of
// the k sessions after it; swing lows mirror this. A point is only known k sessions after it happened, so the result
// holds confirmed points only.
package swings

import (
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// Point is a confirmed swing point; Index is the position of its bar.
type Point struct {
	Index int             `json:"index"`
	Date  indicators.Date `json:"date"`
	Price indicators.Dec  `json:"price"`
}

// Points are ascending by index.
type Points struct {
	Highs []Point `json:"highs"`
	Lows  []Point `json:"lows"`
}

// Find is swing_points. k must be at least 1.
func Find(bars []indicators.Bar, k int) Points {
	out := Points{Highs: []Point{}, Lows: []Point{}}
	point := func(i int, price decimal.Decimal) Point {
		return Point{Index: i, Date: indicators.Date(bars[i].Date), Price: indicators.Dec(price)}
	}
	for i := k; i < len(bars)-k; i++ {
		high, low := bars[i].High, bars[i].Low
		isHigh, isLow := true, true
		for j := i - k; j <= i+k; j++ {
			switch {
			case j < i:
				isHigh = isHigh && high.GreaterThan(bars[j].High)
				isLow = isLow && low.LessThan(bars[j].Low)
			case j > i:
				isHigh = isHigh && high.GreaterThanOrEqual(bars[j].High)
				isLow = isLow && low.LessThanOrEqual(bars[j].Low)
			}
		}
		if isHigh {
			out.Highs = append(out.Highs, point(i, high))
		}
		if isLow {
			out.Lows = append(out.Lows, point(i, low))
		}
	}
	return out
}

// LowSince is the latest swing low confirmed after since (the confirming bar is k sessions after the low);
// nil when since is nil or none has been confirmed since.
func LowSince(history []indicators.Bar, since *time.Time, k int) *decimal.Decimal {
	if since == nil {
		return nil
	}
	var found *decimal.Decimal
	for _, p := range Find(history, k).Lows {
		if history[p.Index+k].Date.After(*since) {
			price := p.Price.D()
			found = &price
		}
	}
	return found
}
