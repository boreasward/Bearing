package signals_test

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

const module = "signals"

// overrides decodes the way the configuration file is read: numbers stay as written.
func params(t *testing.T, raw json.RawMessage) signals.Params {
	t.Helper()
	var overrides map[string]any
	if err := json.Unmarshal(raw, &overrides); err != nil {
		t.Fatal(err)
	}
	p, err := signals.Default().With(overrides)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGoldenSignalsOn(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, module), "signals.on.") {
		var in struct {
			Bars        []indicators.Bar
			Overrides   json.RawMessage
			RepeatSince *string `json:"repeat_since"`
		}
		c.Decode(t, &in)
		var since *time.Time
		if in.RepeatSince != nil {
			day, err := time.Parse(time.DateOnly, *in.RepeatSince)
			if err != nil {
				t.Fatal(err)
			}
			since = &day
		}
		c.Check(t, signals.On(in.Bars, params(t, in.Overrides), since))
	}
}

func TestGoldenEverySession(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, module), "signals.every_session.") {
		var in struct {
			Bars  []indicators.Bar
			First int
		}
		c.Decode(t, &in)
		series := signals.NewSeries(in.Bars, signals.Default())
		trend := ""
		type session struct {
			T       int              `json:"t"`
			Signals []signals.Signal `json:"signals"`
		}
		found := []session{}
		for i := in.First; i < len(in.Bars); i++ {
			trend += series.Trend(i)[:1]
			if hits := series.At(i, nil, nil); len(hits) > 0 {
				found = append(found, session{i, hits})
			}
		}
		c.Check(t, map[string]any{"trend": trend, "found": found})
	}
}

func TestGoldenConstants(t *testing.T) {
	c := golden.Named(t, golden.Load(t, module), "signals.constants")
	c.Check(t, map[string]any{"params": signals.Default(), "buy": signals.BuyKinds, "hold": signals.HoldKinds,
		"text": signals.Text})
}

func TestOverridesAreChecked(t *testing.T) {
	for name, overrides := range map[string]map[string]any{
		"unknown key":      {"swing": 4},
		"not an integer":   {"swing_k": 2.5},
		"not a number":     {"stop_buffer_atr": "wide"},
		"integer as float": {"swing_k": json.Number("3.0")},
	} {
		if _, err := signals.Default().With(overrides); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p, err := signals.Default().With(map[string]any{"swing_k": json.Number("4"), "oversold_drawdown": json.Number("0.30")})
	if err != nil || p.SwingK != 4 || indicators.Text(p.OversoldDrawdown) != "0.3" {
		t.Errorf("%v %d %s", err, p.SwingK, indicators.Text(p.OversoldDrawdown))
	}
}

func TestKindsLimit(t *testing.T) {
	c := golden.Named(t, golden.Load(t, module), "signals.on.range_breakout")
	var in struct{ Bars []indicators.Bar }
	c.Decode(t, &in)
	series := signals.NewSeries(in.Bars, signals.Default())
	last := len(in.Bars) - 1
	if got := series.At(last, signals.HoldKinds, nil); len(got) != 0 {
		t.Errorf("holding kinds only: %+v", got)
	}
	if got := series.At(last, signals.BuyKinds, nil); len(got) != 1 || got[0].Kind != "range_breakout" {
		t.Errorf("buy kinds: %+v", got)
	}
}

// The backtest reads one long series but must see what a check-up of the last n bars sees: with Window the confirmed
// swing points and the trend equal those of a series built from just those bars.
func TestWindowEqualsASeriesOfJustThoseBars(t *testing.T) {
	var bars []indicators.Bar
	day := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range 200 {
		price := indicators.Int(int64(100 + i/3 + (i*7)%23 - (i/40)*9))
		bars = append(bars, indicators.Bar{Date: day.AddDate(0, 0, i), Open: price, Close: price,
			High: indicators.Add(price, indicators.Int(1)), Low: indicators.Sub(price, indicators.Int(1))})
	}
	const window = 80
	long := signals.NewSeries(bars, signals.Default())
	prices := func(points []swings.Point) (out []string) {
		for _, p := range points {
			out = append(out, p.Date.String()+" "+p.Price.D().String())
		}
		return out
	}
	for last := window - 1; last < len(bars); last++ {
		first := last - window + 1
		long.Window(first)
		short := signals.NewSeries(bars[first:last+1], signals.Default())
		if got, want := prices(long.HighsAt(last)), prices(short.HighsAt(window-1)); !slices.Equal(got, want) {
			t.Fatalf("highs at %d: %v, want %v", last, got, want)
		}
		if got, want := prices(long.LowsAt(last)), prices(short.LowsAt(window-1)); !slices.Equal(got, want) {
			t.Fatalf("lows at %d: %v, want %v", last, got, want)
		}
		if got, want := long.Trend(last), short.Trend(window-1); got != want {
			t.Fatalf("trend at %d: %s, want %s", last, got, want)
		}
	}
}
