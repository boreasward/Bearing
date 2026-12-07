package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Assistant is the part of the Python AssistantConfig (investment_assistant/config.py) that the portfolio and research
// services read: the workbench, v3 and backtest sections. Keys, defaults, casting and validation follow config.py; any
// other section or key in the file is ignored, as there. Python reads the file for every request, so services call
// LoadAssistant per request (a changed file takes effect at once).
type Assistant struct {
	Workbench Workbench
	V3        V3
	Backtest  Backtest
}

// Workbench is the position-sizing section.
type Workbench struct {
	RiskPct   float64
	SingleCap float64
	TotalCap  float64
}

// V3 is the v3 agent-first section (the keys the Go services use are the ones with comments).
type V3 struct {
	CollectWorkers     int
	SecWorkers         int
	MinGroup           int
	ValidSessions      int // how many sessions a plan stays valid
	BriefBudgetMinutes int
	ChatTurnSeconds    int
	RetroMinSample     int // the smallest sample the retrospect statistics show
	DailyWeekdays      []int
	DailyHour          int
	DailyMinute        int
	ToolResultMaxBytes int
	SectorETFs         []string
	BriefsDir          string
	WatchCap           int
	SignalHorizons     []int
	SignalMinSample    int
	Signals            map[string]any // overrides of the signal parameters, kept as decoded JSON (numbers as json.Number)
}

// Backtest is the v3.6 backtest section.
type Backtest struct {
	Start           string
	FetchStart      string
	HoldCap         int
	Slippage        float64
	MinSample       int
	ControlPerYear  int
	ControlStopATR  float64
	ControlSeed     int
	MaxFetchFailure float64
	StaleDays       int
}

// DefaultAssistant is the configuration of an absent or empty file.
func DefaultAssistant() Assistant {
	return Assistant{
		Workbench: Workbench{RiskPct: 0.01, SingleCap: 0.25, TotalCap: 0.8},
		V3: V3{
			CollectWorkers: 6, SecWorkers: 3, MinGroup: 3, ValidSessions: 5, BriefBudgetMinutes: 20,
			ChatTurnSeconds: 300, RetroMinSample: 10, DailyWeekdays: []int{2, 3, 4, 5, 6}, DailyHour: 11,
			DailyMinute: 30, ToolResultMaxBytes: 524288,
			SectorETFs: []string{"QQQ", "SMH", "XLK", "XLV", "XLY", "XLP", "XLE", "XLF", "XLI", "XLB", "XLU", "XLRE", "XLC"},
			WatchCap:   30, SignalHorizons: []int{5, 10, 20}, SignalMinSample: 10, Signals: map[string]any{},
		},
		Backtest: Backtest{
			Start: "2016-01-01", FetchStart: "2014-07-01", HoldCap: 252, Slippage: 0.0005, MinSample: 30,
			ControlPerYear: 4, ControlStopATR: 2.0, ControlSeed: 20261120, MaxFetchFailure: 0.10, StaleDays: 90,
		},
	}
}

// LoadAssistant reads the configuration file at path; a missing file is the defaults. Validation failures are errors
// whose text is Python's ValueError message (the HTTP layer reports them as such).
func LoadAssistant(path string) (Assistant, error) {
	cfg := DefaultAssistant()
	if path == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Assistant{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var root map[string]any
	if err := decoder.Decode(&root); err != nil {
		return Assistant{}, fmt.Errorf("%s: %w", path, err)
	}
	if section, ok := root["workbench"]; ok {
		values, ok := section.(map[string]any)
		if !ok {
			return Assistant{}, fmt.Errorf("workbench must be an object")
		}
		if err := fillWorkbench(&cfg.Workbench, values); err != nil {
			return Assistant{}, err
		}
		if err := validateWorkbench(cfg.Workbench); err != nil {
			return Assistant{}, err
		}
	}
	if values, ok := root["v3"].(map[string]any); ok {
		if err := fillV3(&cfg.V3, values); err != nil {
			return Assistant{}, err
		}
		if err := validateV3(&cfg.V3); err != nil {
			return Assistant{}, err
		}
	}
	if values, ok := root["backtest"].(map[string]any); ok {
		if err := fillBacktest(&cfg.Backtest, values); err != nil {
			return Assistant{}, err
		}
		if err := validateBacktest(cfg.Backtest); err != nil {
			return Assistant{}, err
		}
	}
	return cfg, nil
}

// pyInt is int(value) of a decoded JSON value: numbers truncate toward zero, bool is 0 or 1, a string is parsed as
// Python's int() does (surrounding whitespace, sign, underscores between digits).
func pyInt(value any) (int, error) {
	switch v := value.(type) {
	case json.Number:
		if i, err := strconv.ParseInt(v.String(), 10, 64); err == nil {
			return int(i), nil
		}
		f, err := v.Float64()
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
			return 0, fmt.Errorf("int() argument must be a number, not %q", v.String())
		}
		return int(math.Trunc(f)), nil
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case string:
		text := strings.ReplaceAll(strings.TrimSpace(v), "_", "")
		i, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid literal for int() with base 10: %q", v)
		}
		return int(i), nil
	}
	return 0, fmt.Errorf("int() argument must be a string or a real number, not %T", value)
}

func pyFloat(value any) (float64, error) {
	switch v := value.(type) {
	case json.Number:
		return v.Float64()
	case bool:
		if v {
			return 1, nil
		}
		return 0, nil
	case string:
		f, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(v), "_", ""), 64)
		if err != nil {
			return 0, fmt.Errorf("could not convert string to float: %q", v)
		}
		return f, nil
	}
	return 0, fmt.Errorf("float() argument must be a string or a real number, not %T", value)
}

func fillWorkbench(w *Workbench, values map[string]any) error {
	return setAll(values, map[string]func(any) error{
		"risk_pct":   floatSetter(&w.RiskPct),
		"single_cap": floatSetter(&w.SingleCap),
		"total_cap":  floatSetter(&w.TotalCap),
	})
}

func fillV3(v *V3, values map[string]any) error {
	return setAll(values, map[string]func(any) error{
		"collect_workers": intSetter(&v.CollectWorkers), "sec_workers": intSetter(&v.SecWorkers),
		"min_group": intSetter(&v.MinGroup), "valid_sessions": intSetter(&v.ValidSessions),
		"brief_budget_minutes": intSetter(&v.BriefBudgetMinutes), "chat_turn_seconds": intSetter(&v.ChatTurnSeconds),
		"retro_min_sample": intSetter(&v.RetroMinSample), "daily_hour": intSetter(&v.DailyHour),
		"daily_minute": intSetter(&v.DailyMinute), "tool_result_max_bytes": intSetter(&v.ToolResultMaxBytes),
		"watch_cap": intSetter(&v.WatchCap), "signal_min_sample": intSetter(&v.SignalMinSample),
		"daily_weekdays":  func(x any) error { return exactIntList("v3.daily_weekdays", x, &v.DailyWeekdays) },
		"signal_horizons": func(x any) error { return exactIntList("v3.signal_horizons", x, &v.SignalHorizons) },
		"sector_etfs": func(x any) error {
			list, ok := x.([]any)
			if !ok {
				return fmt.Errorf("v3.sector_etfs must be a list")
			}
			v.SectorETFs = v.SectorETFs[:0:0]
			for _, item := range list {
				v.SectorETFs = append(v.SectorETFs, strings.ToUpper(strings.TrimSpace(fmt.Sprint(item))))
			}
			return nil
		},
		"briefs_dir": func(x any) error { v.BriefsDir = fmt.Sprint(x); return nil },
		"signals": func(x any) error {
			m, ok := x.(map[string]any)
			if !ok {
				return fmt.Errorf("v3.signals must be an object of SignalParams overrides")
			}
			v.Signals = m
			return nil
		},
	})
}

func fillBacktest(b *Backtest, values map[string]any) error {
	text := func(dst *string) func(any) error { return func(x any) error { *dst = fmt.Sprint(x); return nil } }
	return setAll(values, map[string]func(any) error{
		"start": text(&b.Start), "fetch_start": text(&b.FetchStart),
		"hold_cap": intSetter(&b.HoldCap), "slippage": floatSetter(&b.Slippage), "min_sample": intSetter(&b.MinSample),
		"control_per_year": intSetter(&b.ControlPerYear), "control_stop_atr": floatSetter(&b.ControlStopATR),
		"control_seed": intSetter(&b.ControlSeed), "max_fetch_failure": floatSetter(&b.MaxFetchFailure),
		"stale_days": intSetter(&b.StaleDays),
	})
}

// setAll applies the keys the section knows, in the file's order of keys being irrelevant; unknown keys are ignored.
func setAll(values map[string]any, setters map[string]func(any) error) error {
	for key, setter := range setters {
		if value, ok := values[key]; ok {
			if err := setter(value); err != nil {
				return err
			}
		}
	}
	return nil
}

func intSetter(dst *int) func(any) error {
	return func(x any) error {
		i, err := pyInt(x)
		if err != nil {
			return err
		}
		*dst = i
		return nil
	}
}

func floatSetter(dst *float64) func(any) error {
	return func(x any) error {
		f, err := pyFloat(x)
		if err != nil {
			return err
		}
		*dst = f
		return nil
	}
}

// exactIntList accepts a JSON list whose items are all integer literals (Python checks `type(day) is int`, so 2.0 and
// true are refused); anything else is the validation error of that key.
func exactIntList(name string, x any, dst *[]int) error {
	list, ok := x.([]any)
	if !ok || len(list) == 0 {
		return fmt.Errorf("%s", listMessage(name))
	}
	out := make([]int, 0, len(list))
	for _, item := range list {
		number, ok := item.(json.Number)
		if !ok || strings.ContainsAny(number.String(), ".eE") {
			return fmt.Errorf("%s", listMessage(name))
		}
		i, err := strconv.Atoi(number.String())
		if err != nil {
			return fmt.Errorf("%s", listMessage(name))
		}
		out = append(out, i)
	}
	*dst = out
	return nil
}

func listMessage(name string) string {
	if name == "v3.daily_weekdays" {
		return "v3.daily_weekdays must be a non-empty subset of 1..7"
	}
	return "v3.signal_horizons must be a non-empty ascending subset of (5, 10, 20)"
}

func validateWorkbench(w Workbench) error {
	switch {
	case !(0 < w.RiskPct && w.RiskPct <= 0.05):
		return errors.New("workbench.risk_pct must be in (0, 0.05]")
	case !(0 < w.SingleCap && w.SingleCap <= 1):
		return errors.New("workbench.single_cap must be in (0, 1]")
	case !(0 < w.TotalCap && w.TotalCap <= 1):
		return errors.New("workbench.total_cap must be in (0, 1]")
	}
	return nil
}

func validateV3(v *V3) error {
	inRange := func(name string, value, low, high int) error {
		if value < low || value > high {
			return fmt.Errorf("v3.%s must be in [%d, %d]", name, low, high)
		}
		return nil
	}
	for _, check := range []error{
		inRange("collect_workers", v.CollectWorkers, 1, 6),
		inRange("sec_workers", v.SecWorkers, 1, 4),
		minimum("min_group", v.MinGroup, 2),
		inRange("valid_sessions", v.ValidSessions, 1, 20),
		inRange("brief_budget_minutes", v.BriefBudgetMinutes, 1, 120),
		inRange("chat_turn_seconds", v.ChatTurnSeconds, 30, 1800),
		inRange("retro_min_sample", v.RetroMinSample, 1, 100),
	} {
		if check != nil {
			return check
		}
	}
	if len(v.DailyWeekdays) == 0 {
		return errors.New(listMessage("v3.daily_weekdays"))
	}
	for _, day := range v.DailyWeekdays {
		if day < 1 || day > 7 {
			return errors.New(listMessage("v3.daily_weekdays"))
		}
	}
	for _, check := range []error{
		inRange("daily_hour", v.DailyHour, 0, 23),
		inRange("daily_minute", v.DailyMinute, 0, 59),
		inRange("tool_result_max_bytes", v.ToolResultMaxBytes, 65536, 8388608),
		inRange("watch_cap", v.WatchCap, 1, 200),
	} {
		if check != nil {
			return check
		}
	}
	if len(v.SignalHorizons) == 0 {
		return errors.New(listMessage("v3.signal_horizons"))
	}
	for i, days := range v.SignalHorizons {
		if (days != 5 && days != 10 && days != 20) || (i > 0 && days <= v.SignalHorizons[i-1]) {
			return errors.New(listMessage("v3.signal_horizons"))
		}
	}
	return inRange("signal_min_sample", v.SignalMinSample, 1, 100)
}

func minimum(name string, value, low int) error {
	if value < low {
		return fmt.Errorf("v3.%s must be >= %d", name, low)
	}
	return nil
}

func validateBacktest(b Backtest) error {
	days := map[string]time.Time{}
	for name, text := range map[string]string{"start": b.Start, "fetch_start": b.FetchStart} {
		day, err := time.Parse("2006-01-02", text)
		if err != nil || day.Format("2006-01-02") != text {
			// Python's date.fromisoformat also takes 20160101; the file is written as YYYY-MM-DD
			return fmt.Errorf("backtest.%s must be a YYYY-MM-DD date", name)
		}
		days[name] = day
	}
	if days["start"].Sub(days["fetch_start"]).Hours()/24 < 480 {
		return errors.New("backtest.start must be at least 480 days after backtest.fetch_start (320 bars of room)")
	}
	for name, value := range map[string]int{"hold_cap": b.HoldCap, "min_sample": b.MinSample, "control_per_year": b.ControlPerYear} {
		if value < 1 {
			return fmt.Errorf("backtest.%s must be a positive integer", name)
		}
	}
	switch {
	case !(b.ControlStopATR > 0):
		return errors.New("backtest.control_stop_atr must be greater than 0")
	case b.StaleDays < 1:
		return errors.New("backtest.stale_days must be a positive integer")
	case !(0 <= b.Slippage && b.Slippage <= 0.01):
		return errors.New("backtest.slippage must be in [0, 0.01]")
	case !(0 < b.MaxFetchFailure && b.MaxFetchFailure <= 0.5):
		return errors.New("backtest.max_fetch_failure must be in (0, 0.5]")
	}
	return nil
}
