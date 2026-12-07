package basis

import "github.com/shopspring/decimal"

// PriceValue is core.texts.price_value: a price for the user, to the cent, half up (40.5 → 40.50, 98.000000 → 98.00,
// 123.4567 → 123.46). The stored precision is untouched; only the display changes.
func PriceValue(d decimal.Decimal) Dec { return Quantize(d, -2, HalfUp) }

// MoneyValue is core.texts.money_value: an amount for the user, to the cent, half up (-2736.000000000000 → -2736.00).
func MoneyValue(d decimal.Decimal) Dec { return Quantize(d, -2, HalfUp) }

// PriceText is core.texts.price_text of a price (the "—" of a missing price is the caller's).
func PriceText(d decimal.Decimal) string { return PriceValue(d).String() }

// QuantityValue is core.texts.quantity_value: a share count without its stored trailing zeros (120.000000 → 120,
// 0.500000 → 0.5).
func QuantityValue(d decimal.Decimal) Dec {
	number := Normalize(d)
	if number.Exponent() >= 0 { // a whole number: quantize(Decimal(1))
		return Quantize(number, 0, HalfUp)
	}
	return Dec{v: number}
}

// CloseValue is Decimal(str(float(close))): the readers of the daily bars take closes as floats, so a stored
// 40.000000 becomes 40.0.
func CloseValue(stored decimal.Decimal) (decimal.Decimal, error) {
	f, _ := stored.Float64()
	return Parse(PyFloatRepr(f))
}
