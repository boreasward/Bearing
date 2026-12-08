package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

var assistantKeys = []string{
	"INVESTMENT_ASSISTANT_CONFIG", "INVESTMENT_ASSISTANT_RUNTIME_BASE", "FRED_API_KEY", "SEC_USER_AGENT",
}

func clearAssistantEnv(t *testing.T) {
	t.Helper()
	for _, key := range assistantKeys {
		t.Setenv(key, "")
		os.Unsetenv(key)
	}
}

func write(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAssistantDefaults(t *testing.T) {
	clearAssistantEnv(t)
	a, err := LoadAssistant(filepath.Join(t.TempDir(), "absent.json"))
	if err != nil {
		t.Fatal(err)
	}
	v := a.V3
	if v.CollectWorkers != 6 || v.SecWorkers != 3 || v.MinGroup != 3 || v.ValidSessions != 5 || v.WatchCap != 30 ||
		v.SignalMinSample != 10 || v.BriefsDir != "" || len(v.Signals) != 0 {
		t.Errorf("v3 = %+v", v)
	}
	if !slices.Equal(v.SignalHorizons, []int{5, 10, 20}) ||
		!slices.Equal(v.SectorETFs, []string{"QQQ", "SMH", "XLK", "XLV", "XLY", "XLP", "XLE", "XLF", "XLI", "XLB", "XLU", "XLRE", "XLC"}) {
		t.Errorf("horizons %v etfs %v", v.SignalHorizons, v.SectorETFs)
	}
	w := a.Workbench
	if w.RiskPct != 0.01 || w.SingleCap != 0.25 || w.TotalCap != 0.8 {
		t.Errorf("workbench = %+v", w)
	}
	want := Backtest{Start: "2016-01-01", FetchStart: "2014-07-01", HoldCap: 252, Slippage: 0.0005, MinSample: 30,
		ControlPerYear: 4, ControlStopATR: 2.0, ControlSeed: 20261120, MaxFetchFailure: 0.10, StaleDays: 90}
	if a.Backtest != want {
		t.Errorf("backtest = %+v", a.Backtest)
	}
}

func TestAssistantFileOverridesAndIgnoresUnknownKeys(t *testing.T) {
	clearAssistantEnv(t)
	path := write(t, "c.json", `{"removed_v2": 1, "v3": {"collect_workers": 2, "sector_etfs": [" smh ", "xlk"],
		"signals": {"breakout_window": 40}, "old_key": true}, "workbench": {"risk_pct": 0.02},
		"backtest": {"min_sample": 5}}`)
	t.Setenv("INVESTMENT_ASSISTANT_CONFIG", path)
	a, err := LoadAssistant("")
	if err != nil {
		t.Fatal(err)
	}
	if a.V3.CollectWorkers != 2 || !slices.Equal(a.V3.SectorETFs, []string{"SMH", "XLK"}) || a.V3.SecWorkers != 3 ||
		a.Workbench.RiskPct != 0.02 || a.Backtest.MinSample != 5 || a.Backtest.HoldCap != 252 {
		t.Errorf("%+v", a)
	}
	if got := a.V3.Signals["breakout_window"]; got == nil || got.(interface{ String() string }).String() != "40" {
		t.Errorf("signals = %v", a.V3.Signals)
	}
}

func TestAssistantValidationMessages(t *testing.T) {
	clearAssistantEnv(t)
	for body, want := range map[string]string{
		`{"workbench":{"risk_pct":0.06}}`:       "workbench.risk_pct must be in (0, 0.05]",
		`{"workbench":{"single_cap":0}}`:        "workbench.single_cap must be in (0, 1]",
		`{"v3":{"collect_workers":7}}`:          "v3.collect_workers must be in [1, 6]",
		`{"v3":{"sec_workers":0}}`:              "v3.sec_workers must be in [1, 4]",
		`{"v3":{"valid_sessions":21}}`:          "v3.valid_sessions must be in [1, 20]",
		`{"v3":{"daily_weekdays":[8]}}`:         "v3.daily_weekdays must be a non-empty subset of 1..7",
		`{"v3":{"signal_horizons":[10,5]}}`:     "v3.signal_horizons must be a non-empty ascending subset of (5, 10, 20)",
		`{"v3":{"signals":[1]}}`:                "v3.signals must be an object of SignalParams overrides",
		`{"backtest":{"start":"yesterday"}}`:    "backtest.start must be a YYYY-MM-DD date",
		`{"backtest":{"start":"2015-01-01"}}`:   "backtest.start must be at least 480 days after backtest.fetch_start (320 bars of room)",
		`{"backtest":{"hold_cap":0}}`:           "backtest.hold_cap must be a positive integer",
		`{"backtest":{"slippage":0.5}}`:         "backtest.slippage must be in [0, 0.01]",
		`{"backtest":{"max_fetch_failure":1}}`:  "backtest.max_fetch_failure must be in (0, 0.5]",
		`{"backtest":{"control_stop_atr":0}}`:   "backtest.control_stop_atr must be greater than 0",
		`{"v3":{"tool_result_max_bytes":1024}}`: "v3.tool_result_max_bytes must be in [65536, 8388608]",
	} {
		_, err := LoadAssistant(write(t, "c.json", body))
		if err == nil || err.Error() != want {
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}

func TestBriefsDirFallsBackInThreeSteps(t *testing.T) {
	clearAssistantEnv(t)
	root, err := RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	env := write(t, ".env", "")
	var a Assistant
	if got, err := BriefsDir(a, env); err != nil || got != filepath.Join(root, ".local/v3/briefs") {
		t.Errorf("default = %q %v", got, err)
	}
	t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", "/tmp/base")
	if got, _ := BriefsDir(a, env); got != "/tmp/base/briefs" {
		t.Errorf("runtime base = %q", got)
	}
	a.V3.BriefsDir = "/tmp/mine"
	if got, _ := BriefsDir(a, env); got != "/tmp/mine" {
		t.Errorf("configured = %q", got)
	}
}

func TestCredentialsComeFromTheEnvironmentOnly(t *testing.T) {
	clearAssistantEnv(t)
	empty, err := LoadCredentials(write(t, ".env", ""))
	if err != nil || empty != (Credentials{}) {
		t.Fatalf("%+v %v", empty, err)
	}
	t.Setenv("SEC_USER_AGENT", "example-ua")
	got, err := LoadCredentials(write(t, ".env", "FRED_API_KEY=example-key\nSEC_USER_AGENT=file-ua\n"))
	if err != nil || got != (Credentials{FREDAPIKey: "example-key", SECUserAgent: "example-ua"}) {
		t.Errorf("%+v %v", got, err)
	}
}

func TestFilingDirectories(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if got, err := LoadAssistant(path); err != nil || got.FilingsDir != "/srv/investment-assistant/filings" ||
		got.SECMonitorStateDir != "" {
		t.Errorf("defaults: %q %q %v", got.FilingsDir, got.SECMonitorStateDir, err)
	}
	content := `{"filings": {"output_dir": "/data/f"}, "sec_monitor": {"state_dir": "/data/m"}}`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadAssistant(path); err != nil || got.FilingsDir != "/data/f" || got.SECMonitorStateDir != "/data/m" {
		t.Errorf("configured: %q %q %v", got.FilingsDir, got.SECMonitorStateDir, err)
	}
}

// The messages are str(json.JSONDecodeError) of the same file read with read_text(encoding="utf-8") and json.loads
// (Python 3.11): the pages answer them as 400 {"error": <before the first colon>, "detail": <the rest>}.
func TestLoadAssistantErrors(t *testing.T) {
	clearAssistantEnv(t)
	for _, c := range []struct{ content, message string }{
		{"", "Expecting value: line 1 column 1 (char 0)"},
		{"  ", "Expecting value: line 1 column 3 (char 2)"},
		{"{", "Expecting property name enclosed in double quotes: line 1 column 2 (char 1)"},
		{"{ x", "Expecting property name enclosed in double quotes: line 1 column 3 (char 2)"},
		{"{\"a\" 1}", "Expecting ':' delimiter: line 1 column 6 (char 5)"},
		{"{\"a\": }", "Expecting value: line 1 column 7 (char 6)"},
		{"{\"a\": 1 \"b\": 2}", "Expecting ',' delimiter: line 1 column 9 (char 8)"},
		{"{\"a\": 1,}", "Expecting property name enclosed in double quotes: line 1 column 9 (char 8)"},
		{"[1,]", "Expecting value: line 1 column 4 (char 3)"},
		{"[1 2]", "Expecting ',' delimiter: line 1 column 4 (char 3)"},
		{"{} {}", "Extra data: line 1 column 4 (char 3)"},
		{"{\"a\": \"x", "Unterminated string starting at: line 1 column 7 (char 6)"},
		{"{\"a\": \"x\ty\"}", "Invalid control character at: line 1 column 9 (char 8)"},
		{"{\"a\": \"\\q\"}", "Invalid \\escape: line 1 column 8 (char 7)"},
		{"{\"a\": \"\\u12", "Invalid \\uXXXX escape: line 1 column 9 (char 8)"},
		{"{\"a\": \"\\u12g4\"}", "Invalid \\uXXXX escape: line 1 column 9 (char 8)"},
		{"{\"a\": tru}", "Expecting value: line 1 column 7 (char 6)"},
		{"{\n \"a\": 1,\n b: 2\n}", "Expecting property name enclosed in double quotes: line 3 column 2 (char 12)"},
		{"{\r\n \"a\": ,\r\n}", "Expecting value: line 2 column 7 (char 8)"},
		{"\ufeff{}", "Unexpected UTF-8 BOM (decode using utf-8-sig): line 1 column 1 (char 0)"},
		{"{\"名\": 1,, }", "Expecting property name enclosed in double quotes: line 1 column 9 (char 8)"},
		{"{\"a\": 01}", "Expecting ',' delimiter: line 1 column 8 (char 7)"},
		{"{\"a\": -}", "Expecting value: line 1 column 7 (char 6)"},
		{"{\"a\": 1.}", "Expecting ',' delimiter: line 1 column 8 (char 7)"},
		{"{'a': 1}", "Expecting property name enclosed in double quotes: line 1 column 2 (char 1)"},
		{"{\"a\": \"\\", "Unterminated string starting at: line 1 column 7 (char 6)"},
		{"[", "Expecting value: line 1 column 2 (char 1)"},
		{"[}", "Expecting value: line 1 column 2 (char 1)"},
		{"{\"a\"", "Expecting ':' delimiter: line 1 column 5 (char 4)"},
		{"{\"a\":1", "Expecting ',' delimiter: line 1 column 7 (char 6)"},
		{"\"abc", "Unterminated string starting at: line 1 column 1 (char 0)"},
		{"// c\n{}", "Expecting value: line 1 column 1 (char 0)"},
		{"{\"a\": \"\\u123", "Invalid \\uXXXX escape: line 1 column 9 (char 8)"},
	} {
		_, err := LoadAssistant(write(t, "c.json", c.content))
		var syntax *DecodeError
		if !errors.As(err, &syntax) || err.Error() != c.message {
			t.Errorf("%q: %v, want %s", c.content, err, c.message)
		}
	}

	// OSError and TypeError are not refusals: the pages answer 500
	unreadable := write(t, "locked.json", "{}")
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	paths := map[string]string{
		"directory": t.TempDir(), "null": write(t, "n.json", "null"), "number": write(t, "d.json", "5"),
		"boolean": write(t, "b.json", "true"),
	}
	if os.Geteuid() != 0 {
		paths["no permission"] = unreadable
	}
	for name, path := range paths {
		_, err := LoadAssistant(path)
		var fault *Fault
		if !errors.As(err, &fault) {
			t.Errorf("%s: %v, want a Fault", name, err)
		}
	}

	// "section in data" is False for an empty array or a string: the defaults. A path below a file does not exist.
	for name, path := range map[string]string{
		"array": write(t, "a.json", "[]"), "full array": write(t, "f.json", `[1, {"v3": 2}]`), "string": write(t, "s.json", `"x"`),
		"below a file": filepath.Join(write(t, "plain", ""), "c.json"),
	} {
		got, err := LoadAssistant(path)
		if err != nil || !reflect.DeepEqual(got, DefaultAssistant()) {
			t.Errorf("%s: %v %+v", name, err, got.Workbench)
		}
	}
}
