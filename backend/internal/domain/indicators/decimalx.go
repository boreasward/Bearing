package indicators

// Python's decimal module computes in a 28-digit, half-even context and remembers every result's exponent
// ("1.50" is not "1.5"); shopspring/decimal does neither. These helpers reproduce what the Python code gets.

import (
	"encoding/json"
	"math"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// The arithmetic and the texts are domain/basis'; these are the names the analysis code reads them by.

// Add, Sub, Mul and Div are Python's +, -, * and / on Decimal.
func Add(a, b decimal.Decimal) decimal.Decimal { return basis.Add(a, b) }

func Sub(a, b decimal.Decimal) decimal.Decimal { return basis.Sub(a, b) }

func Mul(a, b decimal.Decimal) decimal.Decimal { return basis.Mul(a, b) }

// Div panics on a zero divisor, as the Python code would raise.
func Div(a, b decimal.Decimal) decimal.Decimal { return basis.MustQuo(a, b) }

// Zero and Int are Python's Decimal(0) and Decimal(n): exponent 0 (decimal.Zero has exponent 1).
var Zero = decimal.New(0, 0)

func Int(n int64) decimal.Decimal { return decimal.New(n, 0) }

// Sum is Python's sum() of Decimals, rounding after every addition.
func Sum(values []decimal.Decimal) decimal.Decimal {
	total := Zero
	for _, v := range values {
		total = Add(total, v)
	}
	return total
}

// Rounding is a quantize rounding mode: the result has exactly places decimals.
type Rounding func(d decimal.Decimal, places int32) decimal.Decimal

// HalfEven is quantize's default, ROUND_HALF_EVEN.
func HalfEven(d decimal.Decimal, places int32) decimal.Decimal { return d.RoundBank(places) }

// HalfUp is ROUND_HALF_UP (ties away from zero).
func HalfUp(d decimal.Decimal, places int32) decimal.Decimal { return d.Round(places) }

// QuantizedText is str(d.quantize(...)), including Python's "-0.00" for a small negative number.
func QuantizedText(d decimal.Decimal, places int32, mode Rounding) string {
	q := mode(d, places)
	text := Text(q)
	if d.Sign() < 0 && q.Sign() == 0 {
		return "-" + text
	}
	return text
}

// Text is Python's str(Decimal).
func Text(d decimal.Decimal) string { return basis.PyString(d) }

// FloatText is Python's repr(float).
func FloatText(f float64) string { return basis.PyFloatRepr(f) }

// FromFloat is Python's Decimal(str(f)). f must be finite.
func FromFloat(f float64) decimal.Decimal {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		panic("indicators: not a finite number")
	}
	return decimal.RequireFromString(FloatText(f))
}

// Float is Python's float(d), correctly rounded.
func Float(d decimal.Decimal) float64 { return d.InexactFloat64() }

// Dec is a Decimal inside a JSON result: written as Python's str() of it.
type Dec decimal.Decimal

// D returns the value as a decimal.Decimal.
func (d Dec) D() decimal.Decimal { return decimal.Decimal(d) }

func (d Dec) MarshalJSON() ([]byte, error) { return json.Marshal(Text(d.D())) }

func (d *Dec) UnmarshalJSON(data []byte) error { return (*decimal.Decimal)(d).UnmarshalJSON(data) }

// DecPtr wraps an optional Decimal for a JSON result.
func DecPtr(d *decimal.Decimal) *Dec {
	if d == nil {
		return nil
	}
	out := Dec(*d)
	return &out
}

// PriceValue is core.texts.price_value: a price as the user sees it, to the cent, half up.
func PriceValue(d decimal.Decimal) decimal.Decimal { return HalfUp(d, 2) }

// PriceText is core.texts.price_text; nil (None) is "—".
func PriceText(d *decimal.Decimal) string {
	if d == nil {
		return "—"
	}
	return QuantizedText(*d, 2, HalfUp)
}
