// Package basis holds the numeric conventions that every other piece of domain code and every HTTP handler shares
// with the Python system: Python's Decimal text (str(Decimal), trailing zeros and scientific form included), its 28
// significant-digit arithmetic, quantize with its two rounding modes, the display rounding of core/texts (money, price,
// quantity), and the share-basis conversion of bars and prices (execution/basis.py).
//
// Amounts are shopspring decimal.Decimal values, which keep their exponent the way Python's do. They are never written
// out with decimal.String() (it drops trailing zeros) but with PyString, or as a Dec.
//
// One difference remains: shopspring has no negative zero, so the arithmetic here gives "0.0" where Python gives "-0.0"
// for zero times a negative number. The business arithmetic multiplies by share counts and prices that are positive, so
// the case does not arise; the one that does (a small negative amount rounded to the cent) is kept by Quantize (Dec).
package basis

import (
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/shopspring/decimal"
)

// Prec is the precision of Python's default decimal context: results with more significant digits are rounded to it
// (ROUND_HALF_EVEN).
const Prec = 28

// bitsWithinPrec: every integer of at most this many bits has at most Prec digits (2^93 < 10^28).
const bitsWithinPrec = 93

var (
	ten       = big.NewInt(10)
	oneBig    = big.NewInt(1)
	errDivide = errors.New("decimal division by zero")
)

func pow10(n int) *big.Int { return new(big.Int).Exp(ten, big.NewInt(int64(n)), nil) }

// digitCount is len(str(n)) for n >= 0 (a zero coefficient has one digit).
func digitCount(n *big.Int) int { return len(n.String()) }

// Zero is Decimal(0): coefficient 0, exponent 0.
func Zero() decimal.Decimal { return decimal.New(0, 0) }

// Parse is Decimal(text): the exponent is that of the text, so "98.000000" keeps its six places.
func Parse(text string) (decimal.Decimal, error) {
	return decimal.NewFromString(strings.TrimSpace(text))
}

// MustParse is Parse for literals in code and tests.
func MustParse(text string) decimal.Decimal {
	d, err := Parse(text)
	if err != nil {
		panic(err)
	}
	return d
}

// FromInt is Decimal(n).
func FromInt(n int64) decimal.Decimal { return decimal.New(n, 0) }

// split returns the magnitude of the coefficient, whether the value is negative, and the exponent.
func split(d decimal.Decimal) (*big.Int, bool, int32) {
	c := d.Coefficient()
	neg := c.Sign() < 0
	return c.Abs(c), neg, d.Exponent()
}

func join(c *big.Int, neg bool, exp int32) decimal.Decimal {
	v := new(big.Int).Set(c)
	if neg {
		v.Neg(v)
	}
	return decimal.NewFromBigInt(v, exp)
}

// roundDrop divides the magnitude c by 10^drop and rounds as mode says; it reports the quotient.
func roundDrop(c *big.Int, drop int, mode Rounding) *big.Int {
	if drop <= 0 {
		return new(big.Int).Set(c)
	}
	divisor := pow10(drop)
	q, r := new(big.Int).QuoRem(c, divisor, new(big.Int))
	twice := new(big.Int).Lsh(r, 1)
	switch cmp := twice.Cmp(divisor); {
	case cmp > 0:
		q.Add(q, oneBig)
	case cmp == 0 && mode == HalfUp:
		q.Add(q, oneBig)
	case cmp == 0 && mode == HalfEven && q.Bit(0) == 1:
		q.Add(q, oneBig)
	}
	return q
}

// Rounding is the rounding mode of a quantize: Python's ROUND_HALF_UP (ties away from zero) or ROUND_HALF_EVEN.
type Rounding int

// The two rounding modes the Python code uses.
const (
	HalfUp Rounding = iota
	HalfEven
)

// fix rounds a result with more than Prec significant digits to Prec (ROUND_HALF_EVEN), as every Python Decimal
// arithmetic result is.
func fix(c *big.Int, neg bool, exp int32) decimal.Decimal {
	if c.BitLen() <= bitsWithinPrec {
		return join(c, neg, exp)
	}
	if digits := digitCount(c); digits > Prec {
		drop := digits - Prec
		c = roundDrop(c, drop, HalfEven)
		exp += int32(drop)
		if digitCount(c) > Prec { // 99…9 rounded up to 10…0
			c = new(big.Int).Quo(c, ten)
			exp++
		}
	}
	return join(c, neg, exp)
}

// Fix is the context rounding applied to a value.
func Fix(d decimal.Decimal) decimal.Decimal {
	c, neg, exp := split(d)
	return fix(c, neg, exp)
}

// Add is a + b (exponent: the smaller of the two; more than 28 digits are rounded).
func Add(a, b decimal.Decimal) decimal.Decimal { return Fix(a.Add(b)) }

// Sub is a - b.
func Sub(a, b decimal.Decimal) decimal.Decimal { return Fix(a.Sub(b)) }

// Mul is a * b (exponent: the sum of the two; more than 28 digits are rounded).
func Mul(a, b decimal.Decimal) decimal.Decimal { return Fix(a.Mul(b)) }

// Sum is sum(items, Decimal(0)).
func Sum(items ...decimal.Decimal) decimal.Decimal {
	total := Zero()
	for _, item := range items {
		total = Add(total, item)
	}
	return total
}

// Quo is a / b on Python's rules: the exact quotient when there is one (with the exponent as close to the ideal
// a.exp - b.exp as the digits allow), otherwise 28 significant digits rounded half-even. It fails only for a zero
// divisor.
func Quo(a, b decimal.Decimal) (decimal.Decimal, error) {
	ac, aNeg, aExp := split(a)
	bc, bNeg, bExp := split(b)
	if bc.Sign() == 0 {
		return decimal.Decimal{}, errDivide
	}
	neg := aNeg != bNeg
	ideal := aExp - bExp
	if ac.Sign() == 0 {
		return join(ac, neg, ideal), nil
	}
	shift := digitCount(bc) - digitCount(ac) + Prec + 1
	exp := ideal - int32(shift)
	var coeff, remainder *big.Int
	if shift >= 0 {
		num := new(big.Int).Mul(ac, pow10(shift))
		coeff, remainder = new(big.Int).QuoRem(num, bc, new(big.Int))
	} else {
		den := new(big.Int).Mul(bc, pow10(-shift))
		coeff, remainder = new(big.Int).QuoRem(ac, den, new(big.Int))
	}
	if remainder.Sign() != 0 {
		// not exact: make sure a half-way digit cannot hide a non-zero tail
		if new(big.Int).Mod(coeff, big.NewInt(5)).Sign() == 0 {
			coeff.Add(coeff, oneBig)
		}
	} else {
		for exp < ideal && new(big.Int).Mod(coeff, ten).Sign() == 0 {
			coeff.Quo(coeff, ten)
			exp++
		}
	}
	return fix(coeff, neg, exp), nil
}

// MustQuo is Quo for divisors that are known not to be zero.
func MustQuo(a, b decimal.Decimal) decimal.Decimal {
	q, err := Quo(a, b)
	if err != nil {
		panic(err)
	}
	return q
}

// Dec is a Decimal ready to be written out: it prints as Python's str(Decimal) does and marshals as a JSON string. It
// differs from decimal.Decimal in one respect only: it can be a negative zero, which Python's quantize returns for a
// small negative number ("-0.00").
type Dec struct {
	v       decimal.Decimal
	negZero bool
}

// D wraps a decimal for output.
func D(d decimal.Decimal) Dec { return Dec{v: d} }

// Decimal is the number.
func (d Dec) Decimal() decimal.Decimal { return d.v }

// String is str(Decimal).
func (d Dec) String() string {
	text := PyString(d.v)
	if d.negZero && !strings.HasPrefix(text, "-") {
		return "-" + text
	}
	return text
}

// UnmarshalJSON reads the Python text back (a "-0.00" keeps its sign).
func (d *Dec) UnmarshalJSON(data []byte) error {
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	value, err := Parse(text)
	if err != nil {
		return err
	}
	*d = Dec{v: value, negZero: value.IsZero() && strings.HasPrefix(text, "-")}
	return nil
}

// MarshalJSON writes the Python text as a JSON string.
func (d Dec) MarshalJSON() ([]byte, error) { return []byte(strconv.Quote(d.String())), nil }

// PyString is str(Decimal): positional notation while the exponent is not positive and the number is not smaller than
// 1e-6, scientific notation (1.5E+3, 1E-7) otherwise. Trailing zeros of the coefficient are kept.
func PyString(d decimal.Decimal) string {
	c, neg, exp := split(d)
	digits := c.String()
	sign := ""
	if neg {
		sign = "-"
	}
	leftDigits := int(exp) + len(digits)
	dot := 1
	if exp <= 0 && leftDigits > -6 {
		dot = leftDigits
	}
	var intPart, fracPart string
	switch {
	case dot <= 0:
		intPart, fracPart = "0", "."+strings.Repeat("0", -dot)+digits
	case dot >= len(digits):
		intPart, fracPart = digits+strings.Repeat("0", dot-len(digits)), ""
	default:
		intPart, fracPart = digits[:dot], "."+digits[dot:]
	}
	expText := ""
	if e := leftDigits - dot; e != 0 {
		expText = "E" + signed(e)
	}
	return sign + intPart + fracPart + expText
}

func signed(n int) string {
	if n >= 0 {
		return "+" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// Quantize is d.quantize(Decimal(10) ** exp, rounding): the result has exactly the exponent exp.
func Quantize(d decimal.Decimal, exp int32, mode Rounding) Dec {
	c, neg, e := split(d)
	var out *big.Int
	if e >= exp {
		out = new(big.Int).Mul(c, pow10(int(e-exp)))
	} else {
		out = roundDrop(c, int(exp-e), mode)
	}
	return Dec{v: join(out, neg, exp), negZero: neg && out.Sign() == 0}
}

// Fixed is format(d, "f"): positional notation, never scientific, trailing zeros kept.
func Fixed(d decimal.Decimal) string {
	c, neg, exp := split(d)
	out := c.String()
	switch places := int(-exp); {
	case places > 0:
		if len(out) <= places {
			out = strings.Repeat("0", places-len(out)+1) + out
		}
		out = out[:len(out)-places] + "." + out[len(out)-places:]
	case c.Sign() != 0:
		out += strings.Repeat("0", -places)
	}
	if neg {
		return "-" + out
	}
	return out
}

// QuoQuantize is (a / b).quantize(Decimal(10) ** exp, rounding): the sign of a zero result follows the signs of the
// operands, as in Python (0 / -2 → "-0.00").
func QuoQuantize(a, b decimal.Decimal, exp int32, mode Rounding) (Dec, error) {
	q, err := Quo(a, b)
	if err != nil {
		return Dec{}, err
	}
	out := Quantize(q, exp, mode)
	if out.v.IsZero() && (a.Sign() < 0) != (b.Sign() < 0) {
		out.negZero = true
	}
	return out, nil
}

// Cent is plan_levels._cent: rounded to the cent, half up. (A negative number that rounds to zero is not tracked as
// "-0.00" here; use MoneyValue or PriceValue for text that is shown.)
func Cent(d decimal.Decimal) decimal.Decimal { return Quantize(d, -2, HalfUp).v }

// Normalize is Decimal.normalize(): trailing zeros of the coefficient are moved into the exponent (zero becomes 0).
func Normalize(d decimal.Decimal) decimal.Decimal {
	c, neg, exp := split(d)
	if c.Sign() == 0 {
		return decimal.New(0, 0)
	}
	for new(big.Int).Mod(c, ten).Sign() == 0 {
		c = new(big.Int).Quo(c, ten)
		exp++
	}
	return join(c, neg, exp)
}

// FromJSONNumber is Decimal(str(value)) for a number that came from a JSON request body: an integer literal is the
// integer, any other number (one with '.', 'e' or 'E') went through Python's float first, so 100.5 is 100.5, 1e2 is
// 100.0 and 0.1 is 0.1.
func FromJSONNumber(literal string) (decimal.Decimal, error) {
	literal = strings.TrimSpace(literal)
	if !strings.ContainsAny(literal, ".eE") {
		return Parse(strings.TrimPrefix(literal, "+"))
	}
	f, err := strconv.ParseFloat(literal, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return decimal.Decimal{}, errors.New("not a finite number: " + literal)
	}
	return Parse(PyFloatRepr(f))
}

// PyFloatRepr is repr(float): the shortest digits that round-trip, positional while the decimal point lies within 16
// digits to the right or 3 to the left of the first digit, scientific (1e+16, 1e-05) beyond.
func PyFloatRepr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case f == 0:
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	sci := strconv.FormatFloat(math.Abs(f), 'e', -1, 64)
	mantissa, exponent, _ := strings.Cut(sci, "e")
	exp, _ := strconv.Atoi(exponent)
	digits := strings.Replace(mantissa, ".", "", 1)
	sign := ""
	if f < 0 {
		sign = "-"
	}
	decpt := exp + 1
	if decpt > 16 || decpt < -3 {
		out := digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		expSign := "+"
		if exp < 0 {
			expSign, exp = "-", -exp
		}
		return sign + out + "e" + expSign + leftPad(strconv.Itoa(exp), 2)
	}
	switch {
	case decpt <= 0:
		return sign + "0." + strings.Repeat("0", -decpt) + digits
	case decpt >= len(digits):
		return sign + digits + strings.Repeat("0", decpt-len(digits)) + ".0"
	default:
		return sign + digits[:decpt] + "." + digits[decpt:]
	}
}

func leftPad(s string, width int) string {
	for len(s) < width {
		s = "0" + s
	}
	return s
}
