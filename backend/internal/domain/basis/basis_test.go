package basis_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

type splitArg struct {
	Day    string `json:"day"`
	Factor string `json:"factor"`
}

func day(t testing.TB, text string) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func splits(t testing.TB, args []splitArg) []basis.Split {
	out := make([]basis.Split, len(args))
	for i, a := range args {
		out[i] = basis.Split{Day: day(t, a.Day), Factor: basis.MustParse(a.Factor)}
	}
	return out
}

func TestGoldenFactorAfter(t *testing.T) {
	for _, c := range golden.Cases(t, "basis", "factor_after.") {
		var args struct {
			Splits []splitArg
			Day    string
		}
		c.Decode(t, &args)
		c.CheckExact(t, basis.D(basis.FactorAfter(splits(t, args.Splits), day(t, args.Day))))
	}
}

func TestGoldenPriceAsOf(t *testing.T) {
	for _, c := range golden.Cases(t, "basis", "price_as_of.") {
		var args struct {
			Splits  []splitArg
			Day     string
			Decimal *string
			Float   *float64
		}
		c.Decode(t, &args)
		s, d := splits(t, args.Splits), day(t, args.Day)
		if args.Decimal != nil {
			c.CheckExact(t, basis.D(basis.PriceAsOf(basis.MustParse(*args.Decimal), s, d)))
		} else {
			c.CheckExact(t, basis.PriceAsOfFloat(*args.Float, s, d))
		}
	}
}

type floatBar struct {
	PriceDate   string  `json:"price_date"`
	Open        float64 `json:"open"`
	High        float64 `json:"high"`
	Low         float64 `json:"low"`
	Close       float64 `json:"close"`
	AdjClose    float64 `json:"adj_close"`
	Volume      int64   `json:"volume"`
	SplitFactor float64 `json:"split_factor"`
}

type decimalBar struct {
	PriceDate string  `json:"price_date"`
	Open      *string `json:"open"`
	High      *string `json:"high"`
	Low       *string `json:"low"`
	Close     *string `json:"close"`
	Volume    *int64  `json:"volume"`
}

func TestGoldenBarsAsOf(t *testing.T) {
	parse := func(p *string) *decimal.Decimal {
		if p == nil {
			return nil
		}
		v := basis.MustParse(*p)
		return &v
	}
	text := func(p *decimal.Decimal) *string {
		if p == nil {
			return nil
		}
		v := basis.PyString(*p)
		return &v
	}
	for _, c := range golden.Cases(t, "basis", "bars_as_of.") {
		var args struct {
			Splits      []splitArg
			Day         string
			FloatBars   []floatBar   `json:"float_bars"`
			DecimalBars []decimalBar `json:"decimal_bars"`
		}
		c.Decode(t, &args)
		s, d := splits(t, args.Splits), day(t, args.Day)
		if args.FloatBars != nil {
			bars := make([]basis.Bar, len(args.FloatBars))
			for i, b := range args.FloatBars {
				bars[i] = basis.Bar{PriceDate: day(t, b.PriceDate), Open: b.Open, High: b.High, Low: b.Low, Close: b.Close,
					AdjClose: b.AdjClose, Volume: b.Volume, SplitFactor: b.SplitFactor}
			}
			var got []floatBar
			for _, b := range basis.BarsAsOf(bars, s, d) {
				got = append(got, floatBar{b.PriceDate.Format("2006-01-02"), b.Open, b.High, b.Low, b.Close, b.AdjClose, b.Volume, b.SplitFactor})
			}
			c.CheckExact(t, got)
			continue
		}
		bars := make([]basis.DecimalBar, len(args.DecimalBars))
		for i, b := range args.DecimalBars {
			bars[i] = basis.DecimalBar{PriceDate: day(t, b.PriceDate), Open: parse(b.Open), High: parse(b.High), Low: parse(b.Low),
				Close: parse(b.Close), Volume: b.Volume}
		}
		var got []decimalBar
		for _, b := range basis.BarsAsOfDecimal(bars, s, d) {
			got = append(got, decimalBar{b.PriceDate.Format("2006-01-02"), text(b.Open), text(b.High), text(b.Low), text(b.Close), b.Volume})
		}
		c.CheckExact(t, got)
	}
}

func TestBarsAsOfIsIdentityWithoutALaterSplit(t *testing.T) {
	bars := []basis.Bar{{Close: 50}}
	got := basis.BarsAsOf(bars, nil, time.Now())
	if &got[0] != &bars[0] {
		t.Fatal("expected the input slice")
	}
}

func TestGoldenArithmetic(t *testing.T) {
	for _, c := range golden.Cases(t, "basis", "arithmetic.") {
		var args struct{ Op, A, B string }
		c.Decode(t, &args)
		a := basis.MustParse(args.A)
		if args.Op == "str" {
			c.CheckExact(t, basis.PyString(a))
			continue
		}
		b := basis.MustParse(args.B)
		var out decimal.Decimal
		switch args.Op {
		case "add":
			out = basis.Add(a, b)
		case "sub":
			out = basis.Sub(a, b)
		case "mul":
			out = basis.Mul(a, b)
		case "div":
			q, err := basis.Quo(a, b)
			if err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
			out = q
		default:
			t.Fatalf("unknown op %q", args.Op)
		}
		c.CheckExact(t, basis.PyString(out))
	}
}

func TestQuoByZeroIsAnError(t *testing.T) {
	if _, err := basis.Quo(basis.FromInt(1), basis.MustParse("0.000")); err == nil {
		t.Fatal("no error")
	}
}

func TestGoldenFromJSONNumber(t *testing.T) {
	for _, c := range golden.Cases(t, "basis", "from_json_number.") {
		var args struct{ Literal string }
		c.Decode(t, &args)
		got, err := basis.FromJSONNumber(args.Literal)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		c.CheckExact(t, basis.PyString(got))
	}
	for _, bad := range []string{"", "abc", "1e400"} {
		if _, err := basis.FromJSONNumber(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}

func TestGoldenTexts(t *testing.T) {
	for _, c := range golden.Cases(t, "basis", "texts.") {
		var args struct{ Value string }
		c.Decode(t, &args)
		v := basis.MustParse(args.Value)
		c.CheckExact(t, map[string]any{
			"money": basis.MoneyValue(v), "price": basis.PriceValue(v),
			"price_text": basis.PriceText(v), "quantity": basis.QuantityValue(v),
		})
	}
}

func TestDecMarshalsAsThePythonText(t *testing.T) {
	data, err := json.Marshal(map[string]any{
		"a": basis.D(basis.MustParse("98.000000")), "b": basis.MoneyValue(basis.MustParse("-0.001")),
	})
	if err != nil || string(data) != `{"a":"98.000000","b":"-0.00"}` {
		t.Fatalf("%s %v", data, err)
	}
}

// The expected texts are what Python's format(Decimal(x), "f") prints.
func TestFixedIsPythonsPositionalFormat(t *testing.T) {
	for in, want := range map[string]string{
		"0.8": "0.8", "98.000000": "98.000000", "1E+3": "1000", "1E-7": "0.0000001", "-12.50": "-12.50", "0E+2": "0",
		"0.00": "0.00", "5": "5", "-0.001": "-0.001",
	} {
		if got := basis.Fixed(basis.MustParse(in)); got != want {
			t.Errorf("Fixed(%s) = %s, want %s", in, got, want)
		}
	}
}
