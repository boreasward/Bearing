package reference_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/research/reference"
)

// testdata/reference.json holds what facts.backtest_view gives for the inputs.
type expected struct {
	Summary json.RawMessage `json:"summary"`
	Refs    []struct {
		Kinds    []string        `json:"kinds"`
		Regime   *string         `json:"regime"`
		Industry *string         `json:"industry"`
		State    string          `json:"state"`
		Want     json.RawMessage `json:"want"`
	} `json:"refs"`
	Params map[string]any `json:"params"`
}

func load(t *testing.T) expected {
	t.Helper()
	data, err := os.ReadFile("testdata/reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var out expected
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func encoded(t *testing.T, v any) json.RawMessage {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestForMatchesPython(t *testing.T) {
	data := load(t)
	var through, today basis.Date
	_ = through.UnmarshalJSON([]byte(`"2026-01-01"`))
	_ = today.UnmarshalJSON([]byte(`"2026-11-05"`))
	run := &reference.Run{ID: 3, Through: through, Summary: data.Summary}
	for _, c := range data.Refs {
		got, err := reference.For(c.Kinds, c.Regime, c.Industry, config.DefaultAssistant(), today, run, c.State)
		if err != nil {
			t.Fatal(err)
		}
		if err := contracttest.Exact(c.Want, encoded(t, got)); err != nil {
			t.Errorf("%s %s: %v", strings.Join(c.Kinds, ","), c.State, err)
		}
	}
	if _, err := reference.For([]string{"weakening"}, nil, nil, config.DefaultAssistant(), today, run, "ok"); err == nil ||
		!strings.Contains(err.Error(), "kind 必须是 pullback_end、range_breakout、oversold_base 之一") {
		t.Errorf("err = %v", err)
	}
}

// A run is shown only while its recorded parameters are those of the configuration.
func TestParamsMatch(t *testing.T) {
	params := load(t).Params
	cfg := config.DefaultAssistant()
	matches := func(p map[string]any, c config.Assistant) bool {
		t.Helper()
		got, err := reference.ParamsMatch(encoded(t, p), c)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if !matches(params, cfg) {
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
		changed := load(t).Params
		c := config.DefaultAssistant()
		change(changed, &c)
		if matches(changed, c) {
			t.Errorf("%s: still matches", name)
		}
	}
	// the same value written another way still matches
	cfg.V3.Signals = map[string]any{"level_merge_atr": json.Number("0.50")}
	if !matches(params, cfg) {
		t.Error("0.50 does not match 0.5")
	}
	// an override the signal parameters do not have is an error, as dataclasses.replace raises
	cfg.V3.Signals = map[string]any{"swing": 3}
	if _, err := reference.ParamsMatch(encoded(t, params), cfg); err == nil {
		t.Error("an unknown signal parameter was accepted")
	}
}
