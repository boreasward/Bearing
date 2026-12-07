package analysis

// Copy of analysis.swings.
//
// 合并时待去重→internal/domain/swings

import (
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
)

// Point is a confirmed swing high or low.
type Point struct {
	Index int
	Date  time.Time
	Price decimal.Decimal
}

// SwingPoints are the sessions whose high (low) is strictly above (below) the k before and not below (above) the k after,
// ascending; a point is known only k sessions after it.
func SwingPoints(bars []retrospect.Bar, k int) (highs, lows []Point) {
	if k < 1 {
		return nil, nil
	}
	for i := k; i < len(bars)-k; i++ {
		high, low := true, true
		for j := i - k; j <= i+k; j++ {
			switch {
			case j < i:
				high = high && bars[i].High.Cmp(bars[j].High) > 0
				low = low && bars[i].Low.Cmp(bars[j].Low) < 0
			case j > i:
				high = high && bars[i].High.Cmp(bars[j].High) >= 0
				low = low && bars[i].Low.Cmp(bars[j].Low) <= 0
			}
		}
		if high {
			highs = append(highs, Point{i, bars[i].Date, bars[i].High})
		}
		if low {
			lows = append(lows, Point{i, bars[i].Date, bars[i].Low})
		}
	}
	return highs, lows
}

// SwingLowSince is the latest swing low confirmed after since; nil when since is nil or there is none.
func SwingLowSince(history []retrospect.Bar, since *time.Time, k int) *decimal.Decimal {
	if since == nil {
		return nil
	}
	var out *decimal.Decimal
	_, lows := SwingPoints(history, k)
	for _, point := range lows {
		if history[point.Index+k].Date.After(*since) {
			price := point.Price
			out = &price
		}
	}
	return out
}
