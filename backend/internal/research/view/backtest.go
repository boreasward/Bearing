package view

// facts.backtest_view: everything reads only the last run that finished done and degrades quietly to no_run.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

var statusNote = map[string]string{
	"no_run": "还没有回测结果", "stale_params": "信号参数已变，需要重跑回测", "insufficient": "样本不足",
}

const (
	notFromSignalNote = "这份计划不是由买入信号生成的"
	notInRunNote      = "上次回测不含这只股票，重跑后才有"
	optimisticKind    = "oversold_base"
	historyLimit      = 10
	controlAllText    = "全部股票"
)

var (
	pageNotes  = []string{"数字来自今天的成分股，偏乐观", "不含 agent 二次确认和财报回避", "规则未经样本外验证"}
	regimeText = map[string]string{"risk_on": "进攻", "neutral": "中性", "risk_off": "防守", "insufficient": "样本不足"}
	tradeText  = map[string]string{"exited": "已结束", "unfinished": "进行中", "not_filled": "未成交", "skipped": "已有计划"}
	exitText   = map[string]string{"initial_stop": "初始止损", "trailing_stop": "移动止损", "trend_broken": "趋势破坏", "cap": "到上限"}
	horizons   = []string{"5", "10", "20"}
)

func note(status string) *string {
	if text, ok := statusNote[status]; ok {
		return &text
	}
	return nil
}

func kindText(kind string) string {
	if text, ok := signalText[kind]; ok {
		return text
	}
	return kind
}

func regimeLabel(regime string) string {
	if text, ok := regimeText[regime]; ok {
		return text
	}
	return regime
}

func levelText(kind string, regime, industry *string) string {
	parts := []string{kindText(kind)}
	if regime != nil {
		parts = append(parts, regimeLabel(*regime))
	}
	if industry != nil {
		parts = append(parts, *industry)
	}
	return strings.Join(parts, " × ")
}

// BacktestRun is a finished run of v3_backtest_runs.
type BacktestRun struct {
	ID         int64
	Through    basis.Date
	Params     json.RawMessage
	Summary    json.RawMessage
	Report     json.RawMessage
	FinishedAt *basis.Instant
}

// decodeObject reads a JSON object keeping number literals; null and "" are an empty object.
func decodeObject(raw json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	err := decoder.Decode(&out)
	return out, err
}

// firstSession is the first trading day on or after day: where a run's signals start.
func firstSession(day time.Time) time.Time {
	for !plan.IsTradingDay(day) {
		day = day.AddDate(0, 0, 1)
	}
	return day
}

// ParamsMatch reports whether a run's recorded parameters are those of the configuration. A run made before the zone
// fill is not shown.
func ParamsMatch(raw json.RawMessage, cfg config.Assistant) bool {
	params, err := decodeObject(raw)
	if err != nil {
		return false
	}
	current := map[string]any{}
	for key, value := range signalDefaults {
		current[key] = value
	}
	for key, value := range cfg.V3.Signals {
		if _, known := current[key]; !known {
			return false
		}
		current[key] = value
	}
	stored, ok := params["signals"].(map[string]any)
	if !ok || len(stored) != len(current) {
		return false
	}
	for key, value := range current {
		recorded, ok := stored[key]
		if !ok || !sameParam(recorded, value) {
			return false
		}
	}
	start, err := time.Parse("2006-01-02", cfg.Backtest.Start)
	if err != nil {
		return false
	}
	if params["zone_fill"] != true {
		return false
	}
	for key, value := range map[string]any{
		"slippage": cfg.Backtest.Slippage, "hold_cap": cfg.Backtest.HoldCap, "valid_sessions": cfg.V3.ValidSessions,
		"control_stop_atr": cfg.Backtest.ControlStopATR, "min_sample": cfg.Backtest.MinSample,
		"control_per_year": cfg.Backtest.ControlPerYear, "control_seed": cfg.Backtest.ControlSeed,
		"start": firstSession(start).Format("2006-01-02"),
	} {
		recorded, ok := params[key]
		if !ok || !sameParam(recorded, value) {
			return false
		}
	}
	return true
}

// VisibleRun is the newest finished run with "ok" or "stale_params", or nil with "no_run".
func VisibleRun(tx *gorm.DB, cfg config.Assistant) (*BacktestRun, string, error) {
	var ready bool
	err := tx.Raw("SELECT to_regclass('v3_backtest_bars') IS NOT NULL AND to_regclass('v3_backtest_runs') IS NOT NULL " +
		"AND to_regclass('v3_backtest_trades') IS NOT NULL").Scan(&ready).Error
	if err != nil || !ready {
		return nil, "no_run", err
	}
	var runs []BacktestRun
	err = tx.Raw("SELECT id, through, params, summary, report, finished_at FROM v3_backtest_runs WHERE status = 'done' " +
		"ORDER BY id DESC LIMIT 1").Scan(&runs).Error
	if err != nil || len(runs) == 0 {
		return nil, "no_run", err
	}
	if !ParamsMatch(runs[0].Params, cfg) {
		return &runs[0], "stale_params", nil
	}
	return &runs[0], "ok", nil
}

// RunInfo says which run the numbers come from.
type RunInfo struct {
	ID      int64      `json:"id"`
	Through basis.Date `json:"through"`
	Stale   bool       `json:"stale"`
}

func runInfo(run *BacktestRun, cfg config.Assistant, today basis.Date) *RunInfo {
	days := int(today.Time().Sub(run.Through.Time()).Hours() / 24)
	return &RunInfo{ID: run.ID, Through: run.Through, Stale: days > cfg.Backtest.StaleDays}
}

// ControlText is a control group in the page's shape.
type ControlText struct {
	LevelText string          `json:"level_text"`
	Filled    json.RawMessage `json:"filled"`
	AvgR      *string         `json:"avg_r"`
	Ret20     *string         `json:"ret20"`
	EdgeR     *string         `json:"edge_r"`
	EdgeRet20 *string         `json:"edge_ret20"`
}

func controlText(control *ControlRef) *ControlText {
	if control == nil {
		return nil
	}
	var parts []string
	if control.Regime != nil && *control.Regime != "" {
		parts = append(parts, regimeLabel(*control.Regime))
	}
	if control.Industry != nil && *control.Industry != "" {
		parts = append(parts, *control.Industry)
	}
	text := strings.Join(parts, " × ")
	if text == "" {
		text = controlAllText
	}
	return &ControlText{text, control.Filled, control.AvgR, control.Ret20, control.EdgeR, control.EdgeRet20}
}

// OtherRef is the reference of a plan's further signal kinds.
type OtherRef struct {
	Kind      string          `json:"kind"`
	KindText  string          `json:"kind_text"`
	Level     *string         `json:"level"`
	LevelText *string         `json:"level_text"`
	Signals   json.RawMessage `json:"signals"`
	AvgR      *string         `json:"avg_r"`
}

// Reference is the historical reference of a plan or a signal kind.
type Reference struct {
	Status     string          `json:"status"`
	Note       *string         `json:"note"`
	Run        *RunInfo        `json:"run"`
	Kind       *string         `json:"kind"`
	KindText   *string         `json:"kind_text"`
	Level      *string         `json:"level"`
	LevelText  *string         `json:"level_text"`
	Optimistic bool            `json:"optimistic"`
	Stats      json.RawMessage `json:"stats"`
	Control    *ControlText    `json:"control"`
	Others     []OtherRef      `json:"others"`
}

func emptyReference(status string, kind *string, run *RunInfo) Reference {
	out := Reference{Status: status, Note: note(status), Run: run, Kind: kind, Others: []OtherRef{}}
	if kind != nil {
		if *kind != "" {
			text := kindText(*kind)
			out.KindText = &text
		}
		out.Optimistic = *kind == optimisticKind
	}
	return out
}

type byKindRow struct {
	Kind    string          `json:"kind"`
	Signals json.RawMessage `json:"signals"`
	Stats   json.RawMessage `json:"stats"`
	Control *ControlRef     `json:"control"`
}

type tables struct {
	ByKind         []byKindRow      `json:"by_kind"`
	ByKindRegime   []map[string]any `json:"by_kind_regime"`
	ByKindIndustry []map[string]any `json:"by_kind_industry"`
	ByYear         []map[string]any `json:"by_year"`
}

func readTables(summary json.RawMessage) (tables, error) {
	var out struct {
		Tables tables `json:"tables"`
	}
	decoder := json.NewDecoder(bytes.NewReader(summary))
	decoder.UseNumber()
	if err := decoder.Decode(&out); err != nil {
		return tables{}, fmt.Errorf("backtest summary: %w", err)
	}
	return out.Tables, nil
}

// ReferenceFor is reference_for: kinds[0] is the main reference, the others go to Others, each at the level it can use.
// run is what VisibleRun answered, with its state.
func ReferenceFor(kinds []string, regime, industry *string, cfg config.Assistant, today basis.Date, run *BacktestRun, state string) (Reference, error) {
	if len(kinds) == 0 || slices.ContainsFunc(kinds, func(kind string) bool { return buyRank(kind) < 0 }) {
		return Reference{}, pyapi.New("invalid_argument: kind 必须是 " + strings.Join(buyKinds, "、") + " 之一")
	}
	main := kinds[0]
	if run == nil {
		return emptyReference("no_run", &main, nil), nil
	}
	info := runInfo(run, cfg, today)
	if state != "ok" {
		return emptyReference(state, &main, info), nil
	}
	found, err := Pick(run.Summary, main, regime, industry)
	if err != nil {
		return Reference{}, err
	}
	out := emptyReference("ok", &main, info)
	if len(kinds) > 1 {
		all, err := readTables(run.Summary)
		if err != nil {
			return Reference{}, err
		}
		signals := map[string]json.RawMessage{}
		for _, row := range all.ByKind {
			signals[row.Kind] = row.Signals
		}
		for _, kind := range kinds[1:] {
			other, err := Pick(run.Summary, kind, regime, industry)
			if err != nil {
				return Reference{}, err
			}
			row := OtherRef{Kind: kind, KindText: kindText(kind), Signals: signals[kind]}
			if row.Signals == nil {
				row.Signals = json.RawMessage("0")
			}
			if other != nil {
				var stats storedStats
				if err := json.Unmarshal(other.Stats, &stats); err != nil {
					return Reference{}, err
				}
				text := levelText(kind, other.Regime, other.Industry)
				row.Level, row.LevelText, row.Signals, row.AvgR = &other.Level, &text, stats.Signals, stats.AvgR
			}
			out.Others = append(out.Others, row)
		}
	}
	if found == nil {
		out.Status, out.Note = "insufficient", note("insufficient")
		return out, nil
	}
	text := levelText(main, found.Regime, found.Industry)
	out.Level, out.LevelText, out.Stats, out.Control = &found.Level, &text, found.Stats, controlText(found.Control)
	return out, nil
}

// industryOf is the ticker's industry group as classified by cutoff, or nil.
func industryOf(tx *gorm.DB, ticker string, cutoff time.Time) (*string, error) {
	var groups []*string
	err := tx.Raw(`SELECT "group" FROM sector_classifications WHERE ticker = ? AND fetched_at <= ? `+
		`ORDER BY fetched_at DESC, id DESC LIMIT 1`, strings.ToUpper(ticker), cutoff).Scan(&groups).Error
	if err != nil || len(groups) == 0 || groups[0] == nil || *groups[0] == "" {
		return nil, err
	}
	return groups[0], nil
}

// marketLabel is the market label of the session's latest run, or nil.
func marketLabel(tx *gorm.DB, session basis.Date) (*string, error) {
	var labels []*string
	err := tx.Raw("SELECT market->>'label' FROM v3_runs WHERE session = ? ORDER BY created_at DESC, id DESC LIMIT 1", session).
		Scan(&labels).Error
	if err != nil || len(labels) == 0 || labels[0] == nil || *labels[0] == "" {
		return nil, err
	}
	return labels[0], nil
}

func cutoffDay(env Env) basis.Date { return basis.DateOf(env.CutoffAt.UTC()) }

// PlanReference is plan_reference: the plan's buy signals under the market of the day it was saved and the ticker's
// industry.
func PlanReference(tx *gorm.DB, env Env, ticker string, session basis.Date, signalKinds []string) (Reference, error) {
	today := cutoffDay(env)
	var kinds []string
	for _, kind := range signalKinds {
		if buyRank(kind) >= 0 {
			kinds = append(kinds, kind)
		}
	}
	run, state, err := VisibleRun(tx, env.Cfg)
	if err != nil {
		return Reference{}, err
	}
	switch {
	case run == nil && len(kinds) > 0:
		return emptyReference("no_run", &kinds[0], nil), nil
	case run == nil:
		return emptyReference("no_run", nil, nil), nil
	case len(kinds) == 0:
		out := emptyReference("insufficient", nil, runInfo(run, env.Cfg, today))
		text := notFromSignalNote
		out.Note = &text
		return out, nil
	}
	regime, err := marketLabel(tx, session)
	if err != nil {
		return Reference{}, err
	}
	industry, err := industryOf(tx, ticker, env.CutoffAt)
	if err != nil {
		return Reference{}, err
	}
	return ReferenceFor(kinds, regime, industry, env.Cfg, today, run, state)
}

// KindReference is reference_of: one signal kind, with the market and industry of ticker when one is given ("" is none).
func KindReference(tx *gorm.DB, env Env, kind, ticker string) (Reference, error) {
	var regime, industry *string
	var err error
	if ticker != "" {
		if regime, err = marketLabel(tx, env.Session); err != nil {
			return Reference{}, err
		}
		if industry, err = industryOf(tx, ticker, env.CutoffAt); err != nil {
			return Reference{}, err
		}
	}
	run, state, err := VisibleRun(tx, env.Cfg)
	if err != nil {
		return Reference{}, err
	}
	return ReferenceFor([]string{kind}, regime, industry, env.Cfg, cutoffDay(env), run, state)
}

// Places is _two_places and _three_places of a stored number or its text; null stays null.
func Places(raw json.RawMessage) (two, three *string, err error) {
	text := strings.Trim(string(raw), `"`)
	if text == "" || text == "null" {
		return nil, nil, nil
	}
	value, err := basis.Parse(text)
	if err != nil {
		return nil, nil, err
	}
	a, b := fixedPlaces(value, 2), fixedPlaces(value, 3)
	return &a, &b, nil
}

// HistoryRow is one signal trade of a stock in the visible run.
type HistoryRow struct {
	Session        basis.Date `json:"session"`
	KindsText      []string   `json:"kinds_text"`
	Status         string     `json:"status"`
	StatusText     string     `json:"status_text"`
	RNet           *string    `json:"r_net"`
	SessionsHeld   *int       `json:"sessions_held"`
	ExitReasonText *string    `json:"exit_reason_text"`
}

// History is the body of GET /api/backtest/history.
type History struct {
	Status string       `json:"status"`
	Note   *string      `json:"note"`
	Run    *RunInfo     `json:"run"`
	Total  int          `json:"total"`
	Rows   []HistoryRow `json:"rows"`
}

// TickerHistory is ticker_history for an upper-case ticker.
func TickerHistory(tx *gorm.DB, ticker string, cfg config.Assistant, today basis.Date) (History, error) {
	out := History{Status: "no_run", Note: note("no_run"), Rows: []HistoryRow{}}
	run, state, err := VisibleRun(tx, cfg)
	if err != nil || run == nil {
		return out, err
	}
	out.Run = runInfo(run, cfg, today)
	if state != "ok" {
		out.Status, out.Note = state, note(state)
		return out, nil
	}
	if err := tx.Raw("SELECT count(*) FROM v3_backtest_trades WHERE run_id = ? AND ticker = ? AND NOT control", run.ID, ticker).
		Scan(&out.Total).Error; err != nil {
		return out, err
	}
	out.Status, out.Note = "ok", nil
	if out.Total == 0 {
		report, err := decodeObject(run.Report)
		if err != nil {
			return out, err
		}
		replayed, _ := report["tickers"].([]any)
		if replayed == nil || !slices.Contains(replayed, any(ticker)) {
			text := notInRunNote
			out.Status, out.Note = "insufficient", &text
		}
		return out, nil
	}
	var rows []struct {
		Session      basis.Date
		Kinds        json.RawMessage
		Status       string
		RNet         *basis.Dec
		SessionsHeld *int
		ExitReason   *string
	}
	err = tx.Raw("SELECT session, to_json(kinds) AS kinds, status, r_net, sessions_held, exit_reason FROM v3_backtest_trades "+
		"WHERE run_id = ? AND ticker = ? AND NOT control ORDER BY session DESC, id LIMIT ?", run.ID, ticker, historyLimit).Scan(&rows).Error
	if err != nil {
		return out, err
	}
	for _, r := range rows {
		var kinds []string
		if err := json.Unmarshal(r.Kinds, &kinds); err != nil {
			return out, err
		}
		row := HistoryRow{Session: r.Session, KindsText: []string{}, Status: r.Status, StatusText: r.Status, SessionsHeld: r.SessionsHeld}
		for _, kind := range kinds {
			row.KindsText = append(row.KindsText, kindText(kind))
		}
		if text, ok := tradeText[r.Status]; ok {
			row.StatusText = text
		}
		if r.RNet != nil {
			text := fixedPlaces(r.RNet.Decimal(), 2)
			row.RNet = &text
		}
		if r.ExitReason != nil {
			if text, ok := exitText[*r.ExitReason]; ok {
				row.ExitReasonText = &text
			}
		}
		out.Rows = append(out.Rows, row)
	}
	return out, nil
}

// Live is the live system's own score of a signal kind.
type Live struct {
	Count      int                `json:"count"`
	Ret        map[string]*string `json:"ret"`
	N          map[string]int     `json:"n"`
	Sufficient map[string]bool    `json:"sufficient"`
}

func emptyLive() Live {
	out := Live{Ret: map[string]*string{}, N: map[string]int{}, Sufficient: map[string]bool{}}
	for _, h := range horizons {
		out.Ret[h], out.N[h], out.Sufficient[h] = nil, 0, false
	}
	return out
}

func liveScores(tx *gorm.DB, cfg config.Assistant) (map[string]Live, error) {
	stats, err := SignalStats(tx, cfg.V3.SignalHorizons, cfg.V3.SignalMinSample)
	if err != nil {
		return nil, err
	}
	out := map[string]Live{}
	for _, row := range stats.Kinds {
		live := emptyLive()
		live.Count = row.Count
		for _, h := range horizons {
			score := row.Horizons[h]
			if score.Mean != nil {
				mean := fixedPlaces(score.Mean.Decimal(), 3)
				live.Ret[h] = &mean
			}
			live.N[h] = score.N
			live.Sufficient[h] = row.Sufficient && score.N >= cfg.V3.SignalMinSample
		}
		out[row.Kind] = live
	}
	return out, nil
}

// KindRow is a row of the by-kind table.
type KindRow struct {
	Kind       string          `json:"kind"`
	KindText   string          `json:"kind_text"`
	Optimistic bool            `json:"optimistic"`
	Stats      json.RawMessage `json:"stats"`
	Control    *ControlText    `json:"control"`
	Live       Live            `json:"live"`
}

// PageRun is the run line of the backtest page.
type PageRun struct {
	RunInfo
	Start         any            `json:"start"`
	PoolAsOf      any            `json:"pool_as_of"`
	PoolSize      any            `json:"pool_size"`
	Failed        []string       `json:"failed"`
	Errors        []string       `json:"errors"`
	MarketMissing []string       `json:"market_missing"`
	Behind        []string       `json:"behind"`
	FinishedAt    *basis.Instant `json:"finished_at"`
	Counts        map[string]any `json:"counts"`
	Params        map[string]any `json:"params"`
}

// names is list(value or []) of a report entry: a list's strings, or an object's keys (errors maps ticker to reason).
func names(value any) []string {
	out := []string{}
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			out = append(out, pyText(item))
		}
	case map[string]any:
		for key := range v {
			out = append(out, key)
		}
		sort.Strings(out)
	}
	return out
}

func sorted(values []string) []string {
	sort.Strings(values)
	return values
}

func pageRun(run *BacktestRun, info RunInfo) (*PageRun, error) {
	params, err := decodeObject(run.Params)
	if err != nil {
		return nil, err
	}
	report, err := decodeObject(run.Report)
	if err != nil {
		return nil, err
	}
	counts := map[string]any{"signals": 0, "controls": 0, "unfinished": 0}
	if recorded, ok := report["counts"].(map[string]any); ok {
		for key, value := range recorded {
			counts[key] = value
		}
	}
	return &PageRun{
		RunInfo: info, Start: params["start"], PoolAsOf: params["pool_as_of"], PoolSize: params["pool_size"],
		Failed: names(report["failed"]), Errors: sorted(names(report["errors"])),
		MarketMissing: sorted(names(report["market_missing"])), Behind: sorted(names(report["behind"])),
		FinishedAt: run.FinishedAt, Counts: counts, Params: params,
	}, nil
}

// Backtest is the body of GET /api/backtest.
type Backtest struct {
	Status         string           `json:"status"`
	Note           *string          `json:"note"`
	Run            *PageRun         `json:"run"`
	Notes          []string         `json:"notes"`
	ByKind         []KindRow        `json:"by_kind"`
	ByKindRegime   []map[string]any `json:"by_kind_regime"`
	ByKindIndustry []map[string]any `json:"by_kind_industry"`
	ByYear         []map[string]any `json:"by_year"`
}

func textOf(row map[string]any, key string) *string {
	if text, ok := row[key].(string); ok {
		return &text
	}
	return nil
}

// ReadBacktest is backtest_view.
func ReadBacktest(tx *gorm.DB, cfg config.Assistant, today basis.Date) (Backtest, error) {
	out := Backtest{
		Status: "no_run", Note: note("no_run"), Notes: pageNotes, ByKind: []KindRow{},
		ByKindRegime: []map[string]any{}, ByKindIndustry: []map[string]any{}, ByYear: []map[string]any{},
	}
	run, state, err := VisibleRun(tx, cfg)
	if err != nil || run == nil {
		return out, err
	}
	if out.Run, err = pageRun(run, *runInfo(run, cfg, today)); err != nil {
		return out, err
	}
	if state != "ok" {
		out.Status, out.Note = state, note(state)
		return out, nil
	}
	all, err := readTables(run.Summary)
	if err != nil {
		return out, err
	}
	live, err := liveScores(tx, cfg)
	if err != nil {
		return out, err
	}
	out.Status, out.Note = "ok", nil
	for _, row := range all.ByKind {
		score, ok := live[row.Kind]
		if !ok {
			score = emptyLive()
		}
		out.ByKind = append(out.ByKind, KindRow{
			Kind: row.Kind, KindText: kindText(row.Kind), Optimistic: row.Kind == optimisticKind, Stats: row.Stats,
			Control: controlText(row.Control), Live: score,
		})
	}
	for _, row := range all.ByKindRegime {
		row["level_text"] = levelText(pyText(row["kind"]), textOf(row, "regime"), nil)
		out.ByKindRegime = append(out.ByKindRegime, row)
	}
	for _, row := range all.ByKindIndustry {
		row["level_text"] = levelText(pyText(row["kind"]), nil, textOf(row, "industry"))
		out.ByKindIndustry = append(out.ByKindIndustry, row)
	}
	out.ByYear = append(out.ByYear, all.ByYear...)
	return out, nil
}
