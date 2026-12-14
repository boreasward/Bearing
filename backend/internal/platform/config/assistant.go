// The assistant's own settings (investment_assistant/config.py): config/investment-assistant.json and the two source
// credentials. Phases 1+2 (portfolio, research views) and phase 3 (collection, facts job) share it.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// defaultAssistantPath is investment_assistant/runtime_paths.DEFAULT_CONFIG_PATH.
const defaultAssistantPath = "/opt/hermes-investment-assistant/config/investment-assistant.json"

// Workbench is the position sizing of a trade plan.
type Workbench struct{ RiskPct, SingleCap, TotalCap float64 }

// V3 is the facts job's section. Signals holds the SignalParams overrides as written (numbers are json.Number).
type V3 struct {
	CollectWorkers, SecWorkers, MinGroup, ValidSessions int
	BriefBudgetMinutes, ChatTurnSeconds, RetroMinSample int
	DailyWeekdays                                       []int
	DailyHour, DailyMinute, ToolResultMaxBytes          int
	SectorETFs                                          []string
	BriefsDir                                           string
	WatchCap                                            int
	SignalHorizons                                      []int
	SignalMinSample                                     int
	Signals                                             map[string]any
}

// Backtest is the historical replay's section; dates are YYYY-MM-DD.
type Backtest struct {
	Start, FetchStart         string
	HoldCap                   int
	Slippage                  float64
	MinSample, ControlPerYear int
	ControlStopATR            float64
	ControlSeed               int
	MaxFetchFailure           float64
	StaleDays                 int
}

// Assistant is the part of the config file the Go side reads. Unknown sections and keys are ignored.
type Assistant struct {
	Workbench Workbench
	V3        V3
	Backtest  Backtest
	// FilingsDir is filings.output_dir, where owned originals live; SECMonitorStateDir is sec_monitor.state_dir.
	FilingsDir, SECMonitorStateDir string
	// Webhooks is notify.webhooks: the Discord addresses that win over the environment, by channel.
	Webhooks map[string]string
}

// DefaultAssistant is the configuration of an absent or empty file.
func DefaultAssistant() Assistant {
	return Assistant{
		Workbench:  Workbench{RiskPct: 0.01, SingleCap: 0.25, TotalCap: 0.8},
		FilingsDir: "/srv/investment-assistant/filings",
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

// LoadDotenv puts the variables of envFile (the repository's .env when empty) into the process environment, where
// they are not set already: Python's load_dotenv, for a command that behaves as the Python one does.
func LoadDotenv(envFile string) error {
	if envFile == "" {
		root, err := RepoRoot()
		if err != nil {
			return nil // started outside the repository: there is no .env to read
		}
		envFile = filepath.Join(root, ".env")
	}
	content, err := os.ReadFile(envFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", envFile, err)
	}
	for key, value := range parseDotenv(string(content), os.LookupEnv) {
		if _, set := os.LookupEnv(key); !set {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// Variables is the whole environment as Load reads it, name to value: envFile (the repository's .env when empty) with
// the process environment over it. For what has to know which variables there are, as the proxy choice does.
func Variables(envFile string) (map[string]string, error) {
	if envFile == "" {
		root, err := RepoRoot()
		if err != nil {
			return nil, err
		}
		envFile = filepath.Join(root, ".env")
	}
	out, err := ReadEnvFile(envFile)
	if errors.Is(err, fs.ErrNotExist) {
		out = map[string]string{}
	} else if err != nil {
		return nil, fmt.Errorf("read %s: %w", envFile, err)
	}
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		out[name] = value
	}
	return out, nil
}

// environment reads like Load: the process environment wins over envFile (the repository's .env when empty).
func environment(envFile string) (func(string) string, error) {
	if envFile == "" {
		root, err := RepoRoot()
		if err != nil {
			return nil, err
		}
		envFile = filepath.Join(root, ".env")
	}
	content, err := os.ReadFile(envFile)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", envFile, err)
	}
	file := parseDotenv(string(content), os.LookupEnv) // same parser as Load: a bare $VAR stays literal
	return func(key string) string {
		if value, ok := os.LookupEnv(key); ok {
			return value
		}
		return file[key]
	}, nil
}

// ReadEnvFile is the variables a dotenv file defines, read like python-dotenv (${VAR} looks at the process first).
func ReadEnvFile(path string) (map[string]string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseDotenv(string(content), os.LookupEnv), nil
}

// AdoptEnvFile puts the wanted variables of a dotenv file into the process environment, as load_dotenv does: one that
// is already set, even to nothing, is kept. A missing file is not an error.
func AdoptEnvFile(path string, wanted func(key string) bool) error {
	values, err := ReadEnvFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for key, value := range values {
		if _, set := os.LookupEnv(key); !set && wanted(key) {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return nil
}

// Credentials are optional source settings and secrets.
type Credentials struct{ FREDAPIKey, SECUserAgent, TiingoAPIKey, CNSourceProxy string }

// LoadCredentials reads source settings from the current environment and local env file.
func LoadCredentials(envFile string) (Credentials, error) {
	get, err := environment(envFile)
	if err != nil {
		return Credentials{}, err
	}
	credentials := Credentials{
		FREDAPIKey: get("FRED_API_KEY"), SECUserAgent: get("SEC_USER_AGENT"),
		TiingoAPIKey: get("TIINGO_API_KEY"), CNSourceProxy: get("IA_CN_SOURCE_PROXY"),
	}
	credentials.RegisterSecrets()
	return credentials, nil
}

// RegisterSecrets also applies to credentials supplied by a custom source loader.
func (c Credentials) RegisterSecrets() {
	httpx.Secret(c.FREDAPIKey)
	httpx.Secret(c.TiingoAPIKey)
	proxy := strings.TrimSpace(c.CNSourceProxy)
	if parsed, err := url.Parse(proxy); err == nil && parsed.Host != "" && parsed.User != nil {
		httpx.Secret(proxy)
	}
}

// BriefsDir is where the daily brief lands: v3.briefs_dir, else $INVESTMENT_ASSISTANT_RUNTIME_BASE/briefs, else
// .local/v3/briefs. A relative answer is taken from the repository root, where the Python service runs. The path is
// written as Python's pathlib writes it, so that both name the same directory (and the same pi.lock above it).
func BriefsDir(a Assistant, envFile string) (string, error) {
	dir := a.V3.BriefsDir
	if dir == "" {
		get, err := environment(envFile)
		if err != nil {
			return "", err
		}
		if base := get("INVESTMENT_ASSISTANT_RUNTIME_BASE"); base != "" {
			dir = base + "/briefs"
		} else {
			dir = ".local/v3/briefs"
		}
	}
	dir = purePath(dir)
	if filepath.IsAbs(dir) {
		return dir, nil
	}
	root, err := RepoRoot()
	if err != nil {
		return "", err
	}
	if dir == "." {
		return root, nil
	}
	return root + "/" + dir, nil
}

// purePath is str(pathlib.PurePosixPath(path)): repeated and trailing slashes and "." segments go, ".." stays
// (filepath.Clean would resolve it, and a symbolic link before it makes that another place).
func purePath(path string) string {
	root := ""
	switch {
	case strings.HasPrefix(path, "//") && !strings.HasPrefix(path, "///"):
		root = "//"
	case strings.HasPrefix(path, "/"):
		root = "/"
	}
	parts := slices.DeleteFunc(strings.Split(path, "/"), func(part string) bool { return part == "" || part == "." })
	if out := root + strings.Join(parts, "/"); out != "" {
		return out
	}
	return "."
}

// ParentDir is str(pathlib.PurePosixPath(path).parent).
func ParentDir(path string) string {
	path = purePath(path)
	cut := strings.LastIndexByte(path, '/')
	switch {
	case path == "/" || path == "//" || path == ".":
		return path
	case cut < 0:
		return "."
	case strings.Trim(path[:cut+1], "/") == "":
		return path[:cut+1] // the parent is the root itself
	}
	return path[:cut]
}

// LoadAssistant reads path; empty means $INVESTMENT_ASSISTANT_CONFIG, else the deployed location. A missing file
// gives the defaults. The messages of a refused value are Python's.
func LoadAssistant(path string) (Assistant, error) {
	out := DefaultAssistant()
	if path == "" {
		get, err := environment("")
		if err != nil {
			return out, err
		}
		if path = get("INVESTMENT_ASSISTANT_CONFIG"); path == "" {
			path = defaultAssistantPath
		}
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) { // Path.exists() is False
		return out, nil
	}
	if err != nil {
		return out, &Fault{err}
	}
	file, err := document(string(raw))
	if err != nil {
		return out, err
	}
	for _, apply := range []func(map[string]any, *Assistant) error{applyWorkbench, applyV3, applyBacktest, applyDirectories, applyNotify} {
		if err := apply(file, &out); err != nil {
			return out, err
		}
	}
	return out, nil
}

// document is json.loads of the file as Python reads it (universal newlines), narrowed to what _config_from_dict then
// does with it: "section in data" finds nothing in an array or a string, and raises on a number, a boolean or null.
func document(text string) (map[string]any, error) {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if err := syntaxError(text); err != nil {
		if err.TooDeep {
			return nil, &Fault{err}
		}
		return nil, err
	}
	var data any
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil { // NaN and Infinity, which Python takes
		return nil, &DecodeError{Message: err.Error()}
	}
	switch value := data.(type) {
	case map[string]any:
		return value, nil
	case []any, string:
		return nil, nil
	default:
		return nil, &Fault{fmt.Errorf("the configuration is %v, not an object", value)}
	}
}

// section reads one object of the file, casting each known key like Python's _dataclass_from_dict.
type section struct {
	name   string
	values map[string]any
	err    error
}

func (s *section) fail(key, want string) {
	if s.err == nil {
		s.err = fmt.Errorf("%s.%s must be %s", s.name, key, want)
	}
}

func (s *section) number(key string) (float64, bool) {
	value, found := s.values[key]
	if !found {
		return 0, false
	}
	var text string
	switch v := value.(type) {
	case json.Number:
		text = v.String()
	case string:
		text = strings.TrimSpace(v)
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	default:
		s.fail(key, "a number")
		return 0, false
	}
	number, err := strconv.ParseFloat(text, 64)
	if err != nil {
		s.fail(key, "a number")
		return 0, false
	}
	return number, true
}

func (s *section) integer(key string, into *int) {
	if number, ok := s.number(key); ok {
		*into = int(math.Trunc(number))
	}
}

func (s *section) float(key string, into *float64) {
	if number, ok := s.number(key); ok {
		*into = number
	}
}

func (s *section) text(key string, into *string) {
	if value, found := s.values[key]; found {
		if text, ok := value.(string); ok {
			*into = text
		} else {
			s.fail(key, "a string")
		}
	}
}

// integers reads a list of whole numbers written as such; ok is false for anything else.
func integers(value any) ([]int, bool) {
	list, ok := value.([]any)
	if !ok {
		return nil, false
	}
	out := make([]int, 0, len(list))
	for _, item := range list {
		number, ok := item.(json.Number)
		if !ok {
			return nil, false
		}
		n, err := strconv.Atoi(number.String())
		if err != nil {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func applyWorkbench(file map[string]any, a *Assistant) error {
	values, ok := file["workbench"].(map[string]any)
	if !ok {
		return nil
	}
	s := &section{name: "workbench", values: values}
	c := &a.Workbench
	s.float("risk_pct", &c.RiskPct)
	s.float("single_cap", &c.SingleCap)
	s.float("total_cap", &c.TotalCap)
	switch {
	case s.err != nil:
		return s.err
	case !(c.RiskPct > 0 && c.RiskPct <= 0.05):
		return errors.New("workbench.risk_pct must be in (0, 0.05]")
	case !(c.SingleCap > 0 && c.SingleCap <= 1):
		return errors.New("workbench.single_cap must be in (0, 1]")
	case !(c.TotalCap > 0 && c.TotalCap <= 1):
		return errors.New("workbench.total_cap must be in (0, 1]")
	}
	return nil
}

func applyV3(file map[string]any, a *Assistant) error {
	values, ok := file["v3"].(map[string]any)
	if !ok {
		return nil
	}
	s := &section{name: "v3", values: values}
	c := &a.V3
	for key, into := range map[string]*int{
		"collect_workers": &c.CollectWorkers, "sec_workers": &c.SecWorkers, "min_group": &c.MinGroup,
		"valid_sessions": &c.ValidSessions, "brief_budget_minutes": &c.BriefBudgetMinutes,
		"chat_turn_seconds": &c.ChatTurnSeconds, "retro_min_sample": &c.RetroMinSample, "daily_hour": &c.DailyHour,
		"daily_minute": &c.DailyMinute, "tool_result_max_bytes": &c.ToolResultMaxBytes, "watch_cap": &c.WatchCap,
		"signal_min_sample": &c.SignalMinSample,
	} {
		s.integer(key, into)
	}
	s.text("briefs_dir", &c.BriefsDir)
	if s.err != nil {
		return s.err
	}
	weekdaysOK := true
	if value, found := values["daily_weekdays"]; found {
		c.DailyWeekdays, weekdaysOK = integers(value)
	}
	horizonsOK := true
	if value, found := values["signal_horizons"]; found {
		c.SignalHorizons, horizonsOK = integers(value)
	}
	signalsOK := true
	if value, found := values["signals"]; found {
		c.Signals, signalsOK = value.(map[string]any)
	}
	if value, found := values["sector_etfs"]; found {
		list, ok := value.([]any)
		if !ok {
			return errors.New("v3.sector_etfs must be a list")
		}
		c.SectorETFs = nil
		for _, item := range list {
			c.SectorETFs = append(c.SectorETFs, strings.ToUpper(strings.TrimSpace(fmt.Sprint(item))))
		}
	}
	within := func(v, low, high int) bool { return v >= low && v <= high }
	switch {
	case !within(c.CollectWorkers, 1, 6):
		return errors.New("v3.collect_workers must be in [1, 6]")
	case !within(c.SecWorkers, 1, 4):
		return errors.New("v3.sec_workers must be in [1, 4]")
	case c.MinGroup < 2:
		return errors.New("v3.min_group must be >= 2")
	case !within(c.ValidSessions, 1, 20):
		return errors.New("v3.valid_sessions must be in [1, 20]")
	case !within(c.BriefBudgetMinutes, 1, 120):
		return errors.New("v3.brief_budget_minutes must be in [1, 120]")
	case !within(c.ChatTurnSeconds, 30, 1800):
		return errors.New("v3.chat_turn_seconds must be in [30, 1800]")
	case !within(c.RetroMinSample, 1, 100):
		return errors.New("v3.retro_min_sample must be in [1, 100]")
	case !weekdaysOK || len(c.DailyWeekdays) == 0 ||
		slices.ContainsFunc(c.DailyWeekdays, func(d int) bool { return !within(d, 1, 7) }):
		return errors.New("v3.daily_weekdays must be a non-empty subset of 1..7")
	case !within(c.DailyHour, 0, 23):
		return errors.New("v3.daily_hour must be in [0, 23]")
	case !within(c.DailyMinute, 0, 59):
		return errors.New("v3.daily_minute must be in [0, 59]")
	case !within(c.ToolResultMaxBytes, 65536, 8388608):
		return errors.New("v3.tool_result_max_bytes must be in [65536, 8388608]")
	case !within(c.WatchCap, 1, 200):
		return errors.New("v3.watch_cap must be in [1, 200]")
	case !horizonsOK || len(c.SignalHorizons) == 0 || !ascendingHorizons(c.SignalHorizons):
		return errors.New("v3.signal_horizons must be a non-empty ascending subset of (5, 10, 20)")
	case !within(c.SignalMinSample, 1, 100):
		return errors.New("v3.signal_min_sample must be in [1, 100]")
	case !signalsOK:
		return errors.New("v3.signals must be an object of SignalParams overrides")
	}
	return nil
}

func ascendingHorizons(days []int) bool {
	for i, d := range days {
		if d != 5 && d != 10 && d != 20 || i > 0 && d <= days[i-1] {
			return false
		}
	}
	return true
}

func applyBacktest(file map[string]any, a *Assistant) error {
	values, ok := file["backtest"].(map[string]any)
	if !ok {
		return nil
	}
	s := &section{name: "backtest", values: values}
	c := &a.Backtest
	s.text("start", &c.Start)
	s.text("fetch_start", &c.FetchStart)
	s.integer("hold_cap", &c.HoldCap)
	s.float("slippage", &c.Slippage)
	s.integer("min_sample", &c.MinSample)
	s.integer("control_per_year", &c.ControlPerYear)
	s.float("control_stop_atr", &c.ControlStopATR)
	s.integer("control_seed", &c.ControlSeed)
	s.float("max_fetch_failure", &c.MaxFetchFailure)
	s.integer("stale_days", &c.StaleDays)
	if s.err != nil {
		return s.err
	}
	days := map[string]time.Time{}
	for _, field := range [][2]string{{"start", c.Start}, {"fetch_start", c.FetchStart}} {
		day, err := time.Parse(time.DateOnly, field[1])
		if err != nil {
			return fmt.Errorf("backtest.%s must be a YYYY-MM-DD date", field[0])
		}
		days[field[0]] = day
	}
	switch {
	case days["start"].Sub(days["fetch_start"]) < 480*24*time.Hour:
		return errors.New("backtest.start must be at least 480 days after backtest.fetch_start (320 bars of room)")
	case c.HoldCap < 1:
		return errors.New("backtest.hold_cap must be a positive integer")
	case c.MinSample < 1:
		return errors.New("backtest.min_sample must be a positive integer")
	case c.ControlPerYear < 1:
		return errors.New("backtest.control_per_year must be a positive integer")
	case !(c.ControlStopATR > 0):
		return errors.New("backtest.control_stop_atr must be greater than 0")
	case c.StaleDays < 1:
		return errors.New("backtest.stale_days must be a positive integer")
	case !(c.Slippage >= 0 && c.Slippage <= 0.01):
		return errors.New("backtest.slippage must be in [0, 0.01]")
	case !(c.MaxFetchFailure > 0 && c.MaxFetchFailure <= 0.5):
		return errors.New("backtest.max_fetch_failure must be in (0, 0.5]")
	}
	return nil
}

func applyDirectories(file map[string]any, a *Assistant) error {
	for _, entry := range []struct {
		section, key string
		into         *string
	}{{"filings", "output_dir", &a.FilingsDir}, {"sec_monitor", "state_dir", &a.SECMonitorStateDir}} {
		values, ok := file[entry.section].(map[string]any)
		if !ok {
			continue
		}
		s := &section{name: entry.section, values: values}
		s.text(entry.key, entry.into)
		if s.err != nil {
			return s.err
		}
	}
	return nil
}

// applyNotify takes notify.webhooks; a notify that is no object is ignored, as in Python.
func applyNotify(file map[string]any, out *Assistant) error {
	notify, _ := file["notify"].(map[string]any)
	webhooks, _ := notify["webhooks"].(map[string]any)
	for channel, value := range webhooks {
		if address, ok := value.(string); ok {
			if out.Webhooks == nil {
				out.Webhooks = map[string]string{}
			}
			out.Webhooks[channel] = address
		}
	}
	return nil
}
