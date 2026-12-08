package view

import (
	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// fixedPlaces is value.quantize(places, ROUND_HALF_UP) as format "f", without a negative zero.
func fixedPlaces(value decimal.Decimal, places int32) string {
	out := basis.Quantize(value, -places, basis.HalfUp)
	if out.Decimal().IsZero() {
		return basis.Quantize(decimal.Zero, -places, basis.HalfUp).String()
	}
	return out.String()
}
