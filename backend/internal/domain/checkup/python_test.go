package checkup_test

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
)

func load(t *testing.T, path string, out any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatal(err)
	}
}

func day(t *testing.T, text string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func params(t *testing.T, overrides map[string]any) signals.Params {
	t.Helper()
	p, err := signals.Default().With(overrides)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// testdata/trend_break.json holds random daily bars with what analysis.signals.signals_on (trend break),
// analysis.checkup.signal_reason, analysis.swings.swing_low_since and atr14 give for their prefixes.
func TestPositionReadingsMatchPython(t *testing.T) {
	var series []struct {
		Overrides map[string]any `json:"overrides"`
		Bars      [][]any        `json:"bars"`
		Checks    []struct {
			N        int     `json:"n"`
			Since    *string `json:"since"`
			Start    string  `json:"start"`
			Reason   *string `json:"reason"`
			Plain    *string `json:"plain"`
			SwingLow *string `json:"swing_low"`
			ATR      *string `json:"atr"`
		} `json:"checks"`
	}
	load(t, "testdata/trend_break.json", &series)
	text := func(s *string) string {
		if s == nil {
			return "<nil>"
		}
		return *s
	}
	number := func(d *decimal.Decimal) *string {
		if d == nil {
			return nil
		}
		s := basis.PyString(*d)
		return &s
	}
	trendBreak := func(history []indicators.Bar, p signals.Params, since *time.Time) *string {
		for _, signal := range signals.On(history, p, since) {
			if signal.Kind == "trend_break" {
				reason := checkup.SignalReason(signal)
				return &reason
			}
		}
		return nil
	}
	for i, s := range series {
		bars := make([]indicators.Bar, len(s.Bars))
		for j, row := range s.Bars {
			bars[j] = indicators.Bar{Date: day(t, row[0].(string)), Volume: int64(row[4].(float64)),
				High: basis.MustParse(row[1].(string)), Low: basis.MustParse(row[2].(string)),
				Close: basis.MustParse(row[3].(string))}
		}
		p := params(t, s.Overrides)
		for _, c := range s.Checks {
			history := bars[:c.N]
			start := day(t, c.Start)
			if got := trendBreak(history, p, &start); text(got) != text(c.Reason) {
				t.Errorf("series %d, %d bars, since the fill: trend break %s, want %s", i, c.N, text(got), text(c.Reason))
			}
			if got := trendBreak(history, p, nil); text(got) != text(c.Plain) {
				t.Errorf("series %d, %d bars, plain: trend break %s, want %s", i, c.N, text(got), text(c.Plain))
			}
			var since *time.Time
			if c.Since != nil {
				d := day(t, *c.Since)
				since = &d
			}
			if got := number(swings.LowSince(history, since, p.SwingK)); text(got) != text(c.SwingLow) {
				t.Errorf("series %d, %d bars: swing low %s, want %s", i, c.N, text(got), text(c.SwingLow))
			}
			if got := number(indicators.ATR14(history)); text(got) != text(c.ATR) {
				t.Errorf("series %d, %d bars: atr %s, want %s", i, c.N, text(got), text(c.ATR))
			}
		}
		if t.Failed() {
			t.FailNow()
		}
	}
}

// testdata/key_levels.json holds random daily bars with what analysis.checkup.key_levels gives for them.
func TestKeyLevelsMatchPython(t *testing.T) {
	var golden struct {
		Text   map[string]string `json:"text"`
		Series []struct {
			Overrides map[string]any `json:"overrides"`
			Bars      [][]any        `json:"bars"`
			Levels    [][]string     `json:"levels"`
		} `json:"series"`
	}
	load(t, "testdata/key_levels.json", &golden)
	if fmt.Sprint(checkup.LevelText) != fmt.Sprint(golden.Text) {
		t.Errorf("LevelText = %v", checkup.LevelText)
	}
	for i, s := range golden.Series {
		bars := make([]indicators.Bar, len(s.Bars))
		for j, row := range s.Bars {
			price := func(k int) decimal.Decimal { return basis.MustParse(basis.PyFloatRepr(row[k].(float64))) }
			bars[j] = indicators.Bar{Date: day(t, row[0].(string)), Volume: int64(row[5].(float64)), Open: price(1),
				High: price(2), Low: price(3), Close: price(4)}
		}
		p := params(t, s.Overrides)
		got := checkup.KeyLevels(bars, swings.Find(bars, p.SwingK), indicators.ATR14(bars), p)
		if len(got) != len(s.Levels) {
			t.Errorf("series %d: %d levels, want %d", i, len(got), len(s.Levels))
			continue
		}
		for j, level := range got {
			if have := []string{basis.PyString(level.Price.D()), level.Kind}; fmt.Sprint(have) != fmt.Sprint(s.Levels[j]) {
				t.Errorf("series %d level %d: %v, want %v", i, j, have, s.Levels[j])
				break
			}
		}
	}
}
