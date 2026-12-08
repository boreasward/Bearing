package indicators_test

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

const module = "indicators"

func day(t *testing.T, text string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func dec(text string) decimal.Decimal { return decimal.RequireFromString(text) }

func TestGoldenDecimalContext(t *testing.T) {
	for _, check := range []struct {
		c  golden.Case
		op func(a, b decimal.Decimal) decimal.Decimal
	}{
		{golden.One(t, "indicators", "indicators.decimal.div"), indicators.Div},
		{golden.One(t, "indicators", "indicators.decimal.add"), indicators.Add},
		{golden.One(t, "indicators", "indicators.decimal.sub"), indicators.Sub},
		{golden.One(t, "indicators", "indicators.decimal.mul"), indicators.Mul},
	} {
		c, op := check.c, check.op
		var pairs [][2]string
		c.Decode(t, &pairs)
		var got []string
		for _, p := range pairs {
			got = append(got, indicators.Text(op(parse(t, p[0]), parse(t, p[1]))))
		}
		c.Check(t, got)
	}

	c := golden.One(t, "indicators", "indicators.decimal.quantize")
	var inputs [][2]any
	c.Decode(t, &inputs)
	var got [][2]string
	for _, in := range inputs {
		value, places := parse(t, in[0].(string)), int32(in[1].(float64))
		got = append(got, [2]string{
			indicators.QuantizedText(value, places, indicators.HalfEven),
			indicators.QuantizedText(value, places, indicators.HalfUp),
		})
	}
	c.Check(t, got)

	floats := golden.One(t, "indicators", "indicators.decimal.from_float")
	var texts []string
	floats.Decode(t, &texts)
	var converted []string
	for _, text := range texts {
		f, err := strconv.ParseFloat(text, 64)
		if err != nil {
			t.Fatal(err)
		}
		converted = append(converted, indicators.Text(indicators.FromFloat(f)))
	}
	floats.Check(t, converted)
}

// parse reads a Python Decimal literal such as "1E+3".
func parse(t *testing.T, text string) decimal.Decimal {
	t.Helper()
	d, err := decimal.NewFromString(text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestGoldenPrice(t *testing.T) {
	for _, c := range append(golden.Cases(t, "indicators", "agent.tools.indicators."), golden.Cases(t, "indicators", "indicators.agent.")...) {
		var in struct{ Bars, SPY []indicators.Bar }
		c.Decode(t, &in)
		c.Check(t, indicators.Indicators(in.Bars, in.SPY))
	}
	for _, c := range append(golden.Cases(t, "indicators", "plans.atr14."), golden.Cases(t, "indicators", "indicators.atr14.")...) {
		var in struct{ Bars []indicators.Bar }
		c.Decode(t, &in)
		var got any
		if atr := indicators.ATR14(in.Bars); atr != nil {
			got = indicators.Text(*atr)
		}
		c.Check(t, got)
	}
}

func TestGoldenScreenMetrics(t *testing.T) {
	c := golden.One(t, "indicators", "indicators.screen.nvda_real")
	var in struct{ Bars, Bench []indicators.Bar }
	c.Decode(t, &in)
	atrPct := indicators.ATRPct(in.Bars)
	if atrPct == nil {
		t.Fatal("no atr_pct")
	}
	text := indicators.Text
	c.Check(t, map[string]string{
		"ret20": text(indicators.Return(in.Bars, 20)), "ret60": text(indicators.Return(in.Bars, 60)),
		"ma20": text(indicators.MA(in.Bars, 20)), "ma50": text(indicators.MA(in.Bars, 50)),
		"ma200": text(indicators.MA(in.Bars, 200)), "dollar_volume_20": text(indicators.DollarVolume20(in.Bars)),
		"screen_rs": text(indicators.ScreenRS(in.Bars,
			indicators.Return(in.Bench, 20), indicators.Return(in.Bench, 60))),
		"atr_pct": text(*atrPct),
	})
}

func TestGoldenBreadth(t *testing.T) {
	for _, c := range append(golden.Cases(t, "indicators", "regime.breadth."), golden.Cases(t, "indicators", "indicators.breadth.")...) {
		var in struct {
			ByTicker map[string][]indicators.Bar `json:"by_ticker"`
			Session  string
		}
		c.Decode(t, &in)
		c.Check(t, indicators.Breadth(in.ByTicker, day(t, in.Session)))
	}
	for _, c := range golden.Cases(t, "indicators", "regime.sector_strength.") {
		var in struct {
			ETF, SPY []indicators.Bar
			Session  string
		}
		c.Decode(t, &in)
		c.Check(t, indicators.SectorStrength(in.ETF, in.SPY, day(t, in.Session)))
	}
	for _, c := range golden.Cases(t, "indicators", "indicators.macro.") {
		var in struct{ Rows []indicators.MacroObservation }
		c.Decode(t, &in)
		c.Check(t, indicators.MacroSummary(in.Rows))
	}
}

type fiscalInput struct {
	Rows   []indicators.Observation
	Limit  int
	Market indicators.Market
}

// compact drops each metric's evidence lists, as the large golden cases do.
func compact(series []indicators.Quarter) any {
	strip := func(metrics map[string]indicators.Metric) map[string]any {
		out := map[string]any{}
		for name, m := range metrics {
			out[name] = map[string]any{"value": m.Value, "unit": m.Unit, "basis": m.Basis, "method": m.Method,
				"missing_reason": m.MissingReason}
		}
		return out
	}
	out := []any{}
	for _, q := range series {
		out = append(out, map[string]any{"period": q.Period, "start": q.Start, "end": q.End, "days": q.Days,
			"metrics": strip(q.Metrics), "ttm": strip(q.TTM), "warnings": q.Warnings})
	}
	return out
}

// reshaped re-reads a value as generic JSON so that a test can trim it the way the exporter did.
func reshaped(t *testing.T, value any) map[string]any {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGoldenFiscal(t *testing.T) {
	for _, c := range []golden.Case{golden.One(t, "indicators", "indicators.fiscal.two_years"), golden.One(t, "indicators", "indicators.fiscal.limit")} {
		var in fiscalInput
		c.Decode(t, &in)
		c.Check(t, compact(indicators.FinancialSeries(in.Rows, in.Limit)))
	}
	for _, c := range []golden.Case{golden.One(t, "indicators", "indicators.fiscal.evidence"), golden.One(t, "indicators", "indicators.fiscal.empty")} {
		var in fiscalInput
		c.Decode(t, &in)
		c.Check(t, indicators.FinancialSeries(in.Rows, in.Limit))
	}
	for _, c := range golden.Cases(t, "indicators", "indicators.valuation.") {
		var in fiscalInput
		c.Decode(t, &in)
		view := reshaped(t, indicators.Valuation(indicators.FinancialSeries(in.Rows, 12), in.Market))
		for _, value := range view {
			metric := value.(map[string]any)
			metric["input_ids"] = len(metric["input_ids"].([]any))
			metric["sources"] = len(metric["sources"].([]any))
		}
		c.Check(t, view)
	}
}

func TestGoldenPerformance(t *testing.T) {
	for _, c := range golden.Cases(t, "indicators", "indicators.performance.") {
		var in struct {
			Bars       []indicators.AdjustedPrice
			Benchmarks map[string][]indicators.AdjustedPrice
		}
		c.Decode(t, &in)
		view := reshaped(t, indicators.Performance(in.Bars, in.Benchmarks))
		for _, value := range view["windows"].(map[string]any) {
			window := value.(map[string]any)
			metrics := []any{window["return"], window["max_drawdown"]}
			for _, relative := range window["relative"].(map[string]any) {
				metrics = append(metrics, relative)
			}
			for _, item := range metrics {
				metric := item.(map[string]any)
				metric["sources"] = len(metric["sources"].([]any))
				if ids := metric["input_ids"].([]any); len(ids) > 2 {
					metric["input_ids"] = ids[:2]
				}
			}
		}
		c.Check(t, view)
	}
}

func TestBarReadsDatabaseFloatsLikePython(t *testing.T) {
	var bar indicators.Bar
	if err := json.Unmarshal([]byte(`{"price_date":"2026-01-02","close":100.0,"high":101,"volume":7}`), &bar); err != nil {
		t.Fatal(err)
	}
	if got := indicators.Text(bar.Close); got != "100.0" {
		t.Errorf("close = %s", got)
	}
	if got := indicators.Text(bar.High); got != "101" {
		t.Errorf("high = %s", got)
	}
	if !bar.Date.Equal(day(t, "2026-01-02")) || bar.Volume != 7 {
		t.Errorf("%+v", bar)
	}
	if got := indicators.Dec(dec("1.500")); mustJSON(t, got) != `"1.500"` {
		t.Errorf("Dec = %s", mustJSON(t, got))
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
