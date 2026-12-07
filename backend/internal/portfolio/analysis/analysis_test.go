package analysis_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/portfolio/analysis"
)

// testdata/series.json holds random daily bars with what analysis.signals.signals_on (trend break),
// analysis.checkup.signal_reason, analysis.swings.swing_low_since and atr14 give for their prefixes.
func TestReadingsMatchPython(t *testing.T) {
	data, err := os.ReadFile("testdata/series.json")
	if err != nil {
		t.Fatal(err)
	}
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
	if err := json.Unmarshal(data, &series); err != nil {
		t.Fatal(err)
	}
	day := func(text string) time.Time {
		d, err := time.Parse("2006-01-02", text)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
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
	for i, s := range series {
		bars := make([]retrospect.Bar, len(s.Bars))
		for j, row := range s.Bars {
			bars[j] = retrospect.Bar{Date: day(row[0].(string)), Volume: int64(row[4].(float64)), Bar: plan.Bar{
				High: basis.MustParse(row[1].(string)), Low: basis.MustParse(row[2].(string)), Close: basis.MustParse(row[3].(string)),
			}}
		}
		params, err := analysis.ParamsFrom(s.Overrides)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range s.Checks {
			history := bars[:c.N]
			start := day(c.Start)
			for _, run := range []struct {
				name  string
				since *time.Time
				want  *string
			}{{"since the fill", &start, c.Reason}, {"plain", nil, c.Plain}} {
				got, err := analysis.TrendBreak(history, params, run.since)
				if err != nil {
					t.Fatal(err)
				}
				if text(got) != text(run.want) {
					t.Errorf("series %d, %d bars, %s: trend break %s, want %s", i, c.N, run.name, text(got), text(run.want))
				}
			}
			var since *time.Time
			if c.Since != nil {
				d := day(*c.Since)
				since = &d
			}
			if got := number(analysis.SwingLowSince(history, since, params.SwingK)); text(got) != text(c.SwingLow) {
				t.Errorf("series %d, %d bars: swing low %s, want %s", i, c.N, text(got), text(c.SwingLow))
			}
			atr, err := analysis.ATR14(history)
			if err != nil {
				t.Fatal(err)
			}
			if got := number(atr); text(got) != text(c.ATR) {
				t.Errorf("series %d, %d bars: atr %s, want %s", i, c.N, text(got), text(c.ATR))
			}
		}
		if t.Failed() {
			t.FailNow()
		}
	}
}
