package facts

import (
	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest/execport"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
)

// Exposure is exposure(): the share of equity in open positions and the room left under the cap. With no positive
// equity both are empty; missingClose says the market value is understated.
func Exposure(equity *decimal.Decimal, marketValue, limit decimal.Decimal, missingClose bool) brief.Exposure {
	out := brief.Exposure{Cap: indicators.Dec(limit), Incomplete: missingClose}
	if equity == nil || equity.Sign() <= 0 {
		return out
	}
	pct := indicators.Dec(indicators.HalfUp(indicators.Div(marketValue, *equity), 4))
	left := indicators.Sub(indicators.Mul(*equity, limit), marketValue)
	if left.Sign() < 0 {
		left = decimal.Zero
	}
	room := indicators.Dec(execport.Cent(left))
	out.Pct, out.Room = &pct, &room
	return out
}
