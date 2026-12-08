package indicators

// Python's decimal module computes in a 28-digit, half-even context and remembers every result's exponent
// ("1.50" is not "1.5"); shopspring/decimal does neither. These helpers reproduce what the Python code gets.

import (
	"encoding/json"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

const precision = 28

// bitsWithinPrecision: every integer of at most this many bits has at most 28 digits (2^93 < 10^28).
const bitsWithinPrecision = 93

var (
	ten = big.NewInt(10)
	one = big.NewInt(1)
)

func pow10(n int) *big.Int { return new(big.Int).Exp(ten, big.NewInt(int64(n)), nil) }

func digits(c *big.Int) int { return len(new(big.Int).Abs(c).Text(10)) }

// fix rounds to the context precision, half to even.
func fix(c *big.Int, exp int32) decimal.Decimal {
	if c.BitLen() <= bitsWithinPrecision {
		return decimal.NewFromBigInt(c, exp)
	}
	drop := digits(c) - precision
	if drop <= 0 {
		return decimal.NewFromBigInt(c, exp)
	}
	unit := pow10(drop)
	q, r := new(big.Int).QuoRem(new(big.Int).Abs(c), unit, new(big.Int))
	if cmp := r.Lsh(r, 1).Cmp(unit); cmp > 0 || (cmp == 0 && q.Bit(0) == 1) {
		q.Add(q, one)
	}
	exp += int32(drop)
	if digits(q) > precision {
		q.Quo(q, ten)
		exp++
	}
	if c.Sign() < 0 {
		q.Neg(q)
	}
	return decimal.NewFromBigInt(q, exp)
}

func rounded(d decimal.Decimal) decimal.Decimal { return fix(d.Coefficient(), d.Exponent()) }

// Add, Sub, Mul and Div are Python's +, -, * and / on Decimal.
func Add(a, b decimal.Decimal) decimal.Decimal { return rounded(a.Add(b)) }

func Sub(a, b decimal.Decimal) decimal.Decimal { return rounded(a.Sub(b)) }

func Mul(a, b decimal.Decimal) decimal.Decimal { return rounded(a.Mul(b)) }

// Div follows _pydecimal.__truediv__: an exact quotient keeps the ideal exponent, an inexact one has 28 digits.
// Dividing by zero panics, as the Python code would raise.
func Div(a, b decimal.Decimal) decimal.Decimal {
	x, y := a.Coefficient(), b.Coefficient()
	if y.Sign() == 0 {
		panic("indicators: decimal division by zero")
	}
	ideal := a.Exponent() - b.Exponent()
	if x.Sign() == 0 {
		return decimal.NewFromBigInt(x, ideal)
	}
	negative := x.Sign()*y.Sign() < 0
	x.Abs(x)
	y.Abs(y)
	shift := digits(y) - digits(x) + precision + 1
	exp := ideal - int32(shift)
	if shift >= 0 {
		x.Mul(x, pow10(shift))
	} else {
		y.Mul(y, pow10(-shift))
	}
	q, r := new(big.Int).QuoRem(x, y, new(big.Int))
	if r.Sign() != 0 {
		if new(big.Int).Rem(q, big.NewInt(5)).Sign() == 0 {
			q.Add(q, one) // sticky digit, so that the half-even rounding below is correct
		}
	} else {
		for exp < ideal {
			next, last := new(big.Int).QuoRem(q, ten, new(big.Int))
			if last.Sign() != 0 {
				break
			}
			q, exp = next, exp+1
		}
	}
	if negative {
		q.Neg(q)
	}
	return fix(q, exp)
}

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
func Text(d decimal.Decimal) string {
	c := d.Coefficient()
	sign := ""
	if c.Sign() < 0 {
		sign = "-"
		c.Abs(c)
	}
	body := c.Text(10)
	exp := int(d.Exponent())
	left := exp + len(body)
	point := 1
	if exp <= 0 && left > -6 {
		point = left
	}
	var out string
	switch {
	case point <= 0:
		out = "0." + strings.Repeat("0", -point) + body
	case point >= len(body):
		out = body + strings.Repeat("0", point-len(body))
	default:
		out = body[:point] + "." + body[point:]
	}
	if left != point {
		e := left - point
		out += "E"
		if e >= 0 {
			out += "+"
		}
		out += strconv.Itoa(e)
	}
	return sign + out
}

// FloatText is Python's repr(float).
func FloatText(f float64) string {
	scientific := strconv.FormatFloat(f, 'e', -1, 64)
	at := strings.IndexByte(scientific, 'e')
	if at < 0 { // inf, nan
		return scientific
	}
	exp, _ := strconv.Atoi(scientific[at+1:])
	if f != 0 && (exp < -4 || exp >= 16) {
		return scientific // Go also writes at least two exponent digits and the sign
	}
	plain := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(plain, ".") {
		plain += ".0"
	}
	return plain
}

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
