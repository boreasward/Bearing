package view_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// testdata/backtest.json holds what analysis.backtest_stats.pick and facts.backtest_view give for the inputs.
type expected struct {
	Summary json.RawMessage `json:"summary"`
	Picks   []struct {
		Kind     string          `json:"kind"`
		Regime   *string         `json:"regime"`
		Industry *string         `json:"industry"`
		Want     json.RawMessage `json:"want"`
	} `json:"picks"`
	Refs []struct {
		Kinds    []string        `json:"kinds"`
		Regime   *string         `json:"regime"`
		Industry *string         `json:"industry"`
		State    string          `json:"state"`
		Want     json.RawMessage `json:"want"`
	} `json:"refs"`
	Params map[string]any `json:"params"`
	Places []struct {
		In    json.RawMessage `json:"in"`
		Two   *string         `json:"two"`
		Three *string         `json:"three"`
	} `json:"places"`
}

func backtestData(t *testing.T) expected {
	t.Helper()
	data, err := os.ReadFile("testdata/backtest.json")
	if err != nil {
		t.Fatal(err)
	}
	var out expected
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func same(t *testing.T, name string, want json.RawMessage, got any) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := contracttest.Exact(want, encoded); err != nil {
		t.Errorf("%s: %v", name, err)
	}
}

func TestPickMatchesPython(t *testing.T) {
	data := backtestData(t)
	for _, c := range data.Picks {
		got, err := view.Pick(data.Summary, c.Kind, c.Regime, c.Industry)
		if err != nil {
			t.Fatal(err)
		}
		name := c.Kind
		for _, p := range []*string{c.Regime, c.Industry} {
			if p != nil {
				name += "|" + *p
			}
		}
		same(t, name, c.Want, got)
	}
}

func TestReferenceMatchesPython(t *testing.T) {
	data := backtestData(t)
	var through, today basis.Date
	_ = through.UnmarshalJSON([]byte(`"2026-01-01"`))
	_ = today.UnmarshalJSON([]byte(`"2026-11-05"`))
	run := &view.BacktestRun{ID: 3, Through: through, Summary: data.Summary}
	for _, c := range data.Refs {
		got, err := view.ReferenceFor(c.Kinds, c.Regime, c.Industry, config.DefaultAssistant(), today, run, c.State)
		if err != nil {
			t.Fatal(err)
		}
		same(t, strings.Join(c.Kinds, ",")+" "+c.State, c.Want, got)
	}
	if _, err := view.ReferenceFor([]string{"weakening"}, nil, nil, config.DefaultAssistant(), today, run, "ok"); err == nil ||
		!strings.Contains(err.Error(), "kind 必须是 pullback_end、range_breakout、oversold_base 之一") {
		t.Errorf("err = %v", err)
	}
}

func TestPlacesMatchPython(t *testing.T) {
	for _, c := range backtestData(t).Places {
		two, three, err := view.Places(c.In)
		if err != nil {
			t.Fatal(err)
		}
		same(t, string(c.In), mustJSON(c.Two), two)
		same(t, string(c.In), mustJSON(c.Three), three)
	}
}

func mustJSON(v any) json.RawMessage {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}

// A run is shown only while its recorded parameters are those of the configuration.
func TestParamsMatch(t *testing.T) {
	params := backtestData(t).Params
	cfg := config.DefaultAssistant()
	if !view.ParamsMatch(mustJSON(params), cfg) {
		t.Fatal("the parameters of the defaults do not match")
	}
	for name, change := range map[string]func(p map[string]any, c *config.Assistant){
		"signal override": func(_ map[string]any, c *config.Assistant) {
			c.V3.Signals = map[string]any{"swing_k": json.Number("4")}
		},
		"decimal override": func(_ map[string]any, c *config.Assistant) { c.V3.Signals = map[string]any{"level_merge_atr": "0.6"} },
		"slippage":         func(_ map[string]any, c *config.Assistant) { c.Backtest.Slippage = 0.001 },
		"start":            func(_ map[string]any, c *config.Assistant) { c.Backtest.Start = "2017-01-01" },
		"old fill rule":    func(p map[string]any, _ *config.Assistant) { delete(p, "zone_fill") },
		"missing scalar":   func(p map[string]any, _ *config.Assistant) { delete(p, "hold_cap") },
		"extra signal":     func(p map[string]any, _ *config.Assistant) { p["signals"].(map[string]any)["new"] = "1" },
	} {
		changed := backtestData(t).Params
		c := config.DefaultAssistant()
		change(changed, &c)
		if view.ParamsMatch(mustJSON(changed), c) {
			t.Errorf("%s: still matches", name)
		}
	}
	// the same value written another way still matches
	cfg.V3.Signals = map[string]any{"level_merge_atr": json.Number("0.50")}
	if !view.ParamsMatch(mustJSON(params), cfg) {
		t.Error("0.50 does not match 0.5")
	}
}

// The ticker's history: a replayed stock that never fired is ok with no rows, one the run did not replay is
// insufficient, a stale run says so.
func TestTickerHistoryStates(t *testing.T) {
	conn := contracttest.SeededDB(t)
	var today basis.Date
	_ = today.UnmarshalJSON([]byte(`"2027-06-01"`))
	cfg := config.DefaultAssistant()
	if err := conn.Exec(`UPDATE v3_backtest_runs SET report = jsonb_set(report, '{tickers}', '["T0","QUIET"]')`).Error; err != nil {
		t.Fatal(err)
	}
	for ticker, want := range map[string]string{"QUIET": "ok||true", "GONE": "insufficient|上次回测不含这只股票，重跑后才有|true"} {
		got, err := view.TickerHistory(conn, ticker, cfg, today)
		if err != nil {
			t.Fatal(err)
		}
		note := ""
		if got.Note != nil {
			note = *got.Note
		}
		stale := got.Run != nil && got.Run.Stale
		if s := got.Status + "|" + note + "|" + map[bool]string{true: "true", false: "false"}[stale]; s != want || got.Total != 0 || len(got.Rows) != 0 {
			t.Errorf("%s: %s %+v", ticker, s, got)
		}
	}
	cfg.Backtest.HoldCap = 5
	got, err := view.TickerHistory(conn, "T0", cfg, today)
	if err != nil || got.Status != "stale_params" || got.Run == nil || len(got.Rows) != 0 {
		t.Errorf("%+v %v", got, err)
	}
	page, err := view.ReadBacktest(conn, cfg, today)
	if err != nil || page.Status != "stale_params" || *page.Note != "信号参数已变，需要重跑回测" || page.Run == nil || len(page.ByKind) != 0 {
		t.Errorf("%+v %v", page, err)
	}
}
