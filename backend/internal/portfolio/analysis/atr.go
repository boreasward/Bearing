package analysis

// Copy of derivation.indicators._price_math.atr14.
//
// 合并时待去重→internal/domain/indicators

import (
	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
)

const (
	atrPeriod = 14
	atrBars   = atrPeriod + 1 // 14 true ranges need 15 bars
)

// ATR14 is the Wilder ATR over the last 14 true ranges; nil when fewer than 15 bars are given.
func ATR14(bars []retrospect.Bar) (*decimal.Decimal, error) {
	if len(bars) < atrBars {
		return nil, nil
	}
	last := bars[len(bars)-atrBars:]
	ranges := make([]decimal.Decimal, 0, atrPeriod)
	for i := 1; i < len(last); i++ {
		previous := last[i-1].Close
		ranges = append(ranges, decimal.Max(
			basis.Sub(last[i].High, last[i].Low),
			basis.Sub(last[i].High, previous).Abs(),
			basis.Sub(last[i].Low, previous).Abs(),
		))
	}
	atr, err := basis.Quo(basis.Sum(ranges...), basis.FromInt(atrPeriod))
	if err != nil {
		return nil, err
	}
	return &atr, nil
}
