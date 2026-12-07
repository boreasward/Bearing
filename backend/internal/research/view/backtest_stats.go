package view

// Copies of the pure parts of the Python backtest the page needs: analysis.backtest_stats.pick with its control group,
// and the default signal parameters a run is compared with.
//
// 合并时待去重→internal/domain/backtest（pick、_control、REGIMES）与 internal/domain/signals（SignalParams 默认值）

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// signalDefaults are the fields of analysis.signals.SignalParams as str() writes them.
var signalDefaults = map[string]string{
	"swing_k": "3", "ma_slope_sessions": "10", "level_lookback": "120", "level_merge_atr": "0.5", "gap_lookback": "120",
	"big_bar_lookback": "60", "big_bar_range_atr": "1.5", "big_bar_volume_ratio": "2", "pullback_high_sessions": "20",
	"pullback_low_sessions": "5", "pullback_min_sessions": "3", "pullback_touch_atr": "1", "pullback_volume_ratio": "0.8",
	"pullback_today_volume_ratio": "1.2", "breakout_sessions": "15", "breakout_max_range_atr": "4",
	"breakout_volume_ratio": "1.5", "breakout_far_stop_atr": "3", "oversold_lookback": "60", "oversold_drawdown": "0.25",
	"trend_break_volume_ratio": "1.5", "stop_buffer_atr": "0.25", "no_repeat_sessions": "10",
}

// regimes are the market labels a cell can be keyed by.
var regimes = map[string]bool{"risk_on": true, "neutral": true, "risk_off": true}

// storedStats is the part of a cell the page computes with; the whole object is passed through.
type storedStats struct {
	AvgR    *string            `json:"avg_r"`
	Ret     map[string]*string `json:"ret"`
	Signals json.RawMessage    `json:"signals"`
	Filled  json.RawMessage    `json:"filled"`
}

// ControlRef is the control group of the level a reference uses.
type ControlRef struct {
	Regime    *string         `json:"regime"`
	Industry  *string         `json:"industry"`
	Filled    json.RawMessage `json:"filled"`
	AvgR      *string         `json:"avg_r"`
	Ret20     *string         `json:"ret20"`
	EdgeR     *string         `json:"edge_r"`
	EdgeRet20 *string         `json:"edge_ret20"`
}

// Picked is the finest level of a run's summary that has numbers.
type Picked struct {
	Level    string          `json:"level"`
	Regime   *string         `json:"regime"`
	Industry *string         `json:"industry"`
	Stats    json.RawMessage `json:"stats"`
	Control  *ControlRef     `json:"control"`
}

type cells struct {
	Cells    map[string]json.RawMessage `json:"cells"`
	Controls map[string]json.RawMessage `json:"controls"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// fixedPlaces is value.quantize(places, ROUND_HALF_UP) as format "f", without a negative zero.
func fixedPlaces(value decimal.Decimal, places int32) string {
	out := basis.Quantize(value, -places, basis.HalfUp)
	if out.Decimal().IsZero() {
		return basis.Quantize(decimal.Zero, -places, basis.HalfUp).String()
	}
	return out.String()
}

func difference(a, b *string, places int32) (*string, error) {
	if a == nil || b == nil {
		return nil, nil
	}
	left, err := basis.Parse(*a)
	if err != nil {
		return nil, err
	}
	right, err := basis.Parse(*b)
	if err != nil {
		return nil, err
	}
	out := fixedPlaces(basis.Sub(left, right), places)
	return &out, nil
}

// controlFor is _control: the control group of the same level, falling back on its own.
func controlFor(controls map[string]json.RawMessage, stats storedStats, regime, industry *string) (*ControlRef, error) {
	var chain [][2]*string
	if regime != nil && industry != nil {
		chain = append(chain, [2]*string{regime, industry})
	}
	if industry != nil {
		chain = append(chain, [2]*string{nil, industry})
	}
	chain = append(chain, [2]*string{nil, nil})
	for _, used := range chain {
		raw, ok := controls[deref(used[0])+"|"+deref(used[1])]
		if !ok || string(raw) == "null" {
			continue
		}
		var found storedStats
		if err := json.Unmarshal(raw, &found); err != nil {
			return nil, fmt.Errorf("control group: %w", err)
		}
		out := &ControlRef{Regime: used[0], Industry: used[1], Filled: found.Filled, AvgR: found.AvgR, Ret20: found.Ret["20"]}
		var err error
		if out.EdgeR, err = difference(stats.AvgR, found.AvgR, 2); err != nil {
			return nil, err
		}
		if out.EdgeRet20, err = difference(stats.Ret["20"], found.Ret["20"], 3); err != nil {
			return nil, err
		}
		return out, nil
	}
	return nil, nil
}

// Pick is analysis.backtest_stats.pick: from kind × regime × industry through kind × industry to kind. It is nil when no
// level has numbers.
func Pick(summary json.RawMessage, kind string, regime, industry *string) (*Picked, error) {
	var all cells
	if err := json.Unmarshal(summary, &all); err != nil {
		return nil, fmt.Errorf("backtest summary: %w", err)
	}
	var levels []Picked
	if industry != nil && regime != nil && regimes[*regime] {
		levels = append(levels, Picked{Level: "kind_regime_industry", Regime: regime, Industry: industry})
	}
	if industry != nil {
		levels = append(levels, Picked{Level: "kind_industry", Industry: industry})
	}
	levels = append(levels, Picked{Level: "kind"})
	for _, level := range levels {
		raw, ok := all.Cells[kind+"|"+deref(level.Regime)+"|"+deref(level.Industry)]
		if !ok || string(raw) == "null" {
			continue
		}
		var stats storedStats
		if err := json.Unmarshal(raw, &stats); err != nil {
			return nil, fmt.Errorf("backtest cell: %w", err)
		}
		control, err := controlFor(all.Controls, stats, level.Regime, level.Industry)
		if err != nil {
			return nil, err
		}
		level.Stats, level.Control = raw, control
		return &level, nil
	}
	return nil, nil
}

// pyText is str() of a decoded JSON value, as far as a recorded parameter can be one.
func pyText(value any) string {
	switch v := value.(type) {
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}
		return "False"
	case string:
		return v
	case json.Number:
		return v.String()
	case float64:
		return basis.PyFloatRepr(v)
	case int:
		return strconv.Itoa(v)
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

// sameParam is _same: numerically when both read as numbers, by their text otherwise.
func sameParam(stored, current any) bool {
	a, errA := basis.Parse(pyText(stored))
	b, errB := basis.Parse(pyText(current))
	if errA != nil || errB != nil {
		return pyText(stored) == pyText(current)
	}
	return a.Equal(b)
}
