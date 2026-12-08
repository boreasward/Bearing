// Package reference ports the historical-reference part of facts/backtest_view.py: which finished run may be shown,
// and the numbers a plan or a signal kind is shown with. The page, the brief and the tools all use it.
package reference

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

var statusNote = map[string]string{
	"no_run": "还没有回测结果", "stale_params": "信号参数已变，需要重跑回测", "insufficient": "样本不足",
}

const (
	notFromSignalNote = "这份计划不是由买入信号生成的"
	// OptimisticKind is the signal kind whose numbers are the most flattered by today's constituents.
	OptimisticKind = "oversold_base"
)

// Note is the sentence of a status that has one.
func Note(status string) *string {
	if text, ok := statusNote[status]; ok {
		return &text
	}
	return nil
}

// LevelText names the level a number comes from: signal × market × industry.
func LevelText(kind string, label, industry *string) string {
	parts := []string{signals.NameOf(kind)}
	if label != nil {
		parts = append(parts, regime.Text(*label))
	}
	if industry != nil {
		parts = append(parts, *industry)
	}
	return strings.Join(parts, " × ")
}

// Run is a finished run of v3_backtest_runs.
type Run struct {
	ID         int64
	Through    basis.Date
	Params     json.RawMessage
	Summary    json.RawMessage
	Report     json.RawMessage
	FinishedAt *basis.Instant
}

// DecodeObject reads a JSON object keeping number literals; null and "" are an empty object.
func DecodeObject(raw json.RawMessage) (map[string]any, error) {
	out := map[string]any{}
	if len(raw) == 0 || string(raw) == "null" {
		return out, nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	err := decoder.Decode(&out)
	return out, err
}

// FirstSession is the first trading day on or after day: where a run's signals start.
func FirstSession(day time.Time) time.Time {
	for !calendar.IsTradingDay(day) {
		day = day.AddDate(0, 0, 1)
	}
	return day
}

// PyText is str() of a decoded JSON value, as far as a recorded parameter can be one.
func PyText(value any) string {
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
	a, errA := basis.Parse(PyText(stored))
	b, errB := basis.Parse(PyText(current))
	if errA != nil || errB != nil {
		return PyText(stored) == PyText(current)
	}
	return a.Equal(b)
}

// ParamsMatch reports whether a run's recorded parameters are those of the configuration. A run made before the zone
// fill is not shown. A v3.signals the signal parameters cannot take is an error, as in Python.
func ParamsMatch(raw json.RawMessage, cfg config.Assistant) (bool, error) {
	params, err := DecodeObject(raw)
	if err != nil {
		return false, err
	}
	merged, err := signals.Default().With(cfg.V3.Signals)
	if err != nil {
		return false, err
	}
	encoded, err := json.Marshal(merged)
	if err != nil {
		return false, err
	}
	current, err := DecodeObject(encoded)
	if err != nil {
		return false, err
	}
	stored, ok := params["signals"].(map[string]any)
	if !ok || len(stored) != len(current) {
		return false, nil
	}
	for key, value := range current {
		recorded, ok := stored[key]
		if !ok || !sameParam(recorded, value) {
			return false, nil
		}
	}
	start, err := time.Parse(time.DateOnly, cfg.Backtest.Start)
	if err != nil {
		return false, fmt.Errorf("backtest.start: %w", err)
	}
	if params["zone_fill"] != true {
		return false, nil
	}
	for key, value := range map[string]any{
		"slippage": cfg.Backtest.Slippage, "hold_cap": cfg.Backtest.HoldCap, "valid_sessions": cfg.V3.ValidSessions,
		"control_stop_atr": cfg.Backtest.ControlStopATR, "min_sample": cfg.Backtest.MinSample,
		"control_per_year": cfg.Backtest.ControlPerYear, "control_seed": cfg.Backtest.ControlSeed,
		"start": FirstSession(start).Format(time.DateOnly),
	} {
		recorded, ok := params[key]
		if !ok || !sameParam(recorded, value) {
			return false, nil
		}
	}
	return true, nil
}

// VisibleRun is the newest finished run with "ok" or "stale_params", or nil with "no_run".
func VisibleRun(tx *gorm.DB, cfg config.Assistant) (*Run, string, error) {
	ready, err := repository.BacktestTablesReady(tx)
	if err != nil || !ready {
		return nil, "no_run", err
	}
	found, err := repository.LatestDoneRun(tx)
	if err != nil || found == nil {
		return nil, "no_run", err
	}
	if found.Through == nil {
		return nil, "no_run", errors.New("the finished run has no last day")
	}
	run := &Run{ID: found.ID, Through: basis.DateOf(*found.Through), Params: found.Params, Summary: found.Summary,
		Report: found.Report}
	if found.FinishedAt != nil {
		at := basis.InstantOf(*found.FinishedAt)
		run.FinishedAt = &at
	}
	match, err := ParamsMatch(run.Params, cfg)
	if err != nil {
		return nil, "no_run", err
	}
	if !match {
		return run, "stale_params", nil
	}
	return run, "ok", nil
}

// Info says which run the numbers come from.
type Info struct {
	ID      int64      `json:"id"`
	Through basis.Date `json:"through"`
	Stale   bool       `json:"stale"`
}

// InfoOf is _run_info.
func InfoOf(run *Run, cfg config.Assistant, today basis.Date) *Info {
	days := int(today.Time().Sub(run.Through.Time()).Hours() / 24)
	return &Info{ID: run.ID, Through: run.Through, Stale: days > cfg.Backtest.StaleDays}
}

// ControlText is a control group in the page's shape.
type ControlText struct {
	LevelText string  `json:"level_text"`
	Filled    int     `json:"filled"`
	AvgR      *string `json:"avg_r"`
	Ret20     *string `json:"ret20"`
	EdgeR     *string `json:"edge_r"`
	EdgeRet20 *string `json:"edge_ret20"`
}

// ControlShown is _control_text.
func ControlShown(control *backtest.Control) *ControlText {
	if control == nil {
		return nil
	}
	var parts []string
	if control.Regime != nil && *control.Regime != "" {
		parts = append(parts, regime.Text(*control.Regime))
	}
	if control.Industry != nil && *control.Industry != "" {
		parts = append(parts, *control.Industry)
	}
	text := strings.Join(parts, " × ")
	if text == "" {
		text = brief.ControlAllText
	}
	return &ControlText{text, control.Filled, control.AvgR, control.Ret20, control.EdgeR, control.EdgeRet20}
}

// Other is the reference of a plan's further signal kinds.
type Other struct {
	Kind      string  `json:"kind"`
	KindText  string  `json:"kind_text"`
	Level     *string `json:"level"`
	LevelText *string `json:"level_text"`
	Signals   int     `json:"signals"`
	AvgR      *string `json:"avg_r"`
}

// Reference is the historical reference of a plan or a signal kind.
type Reference struct {
	Status     string          `json:"status"` // ok / no_run / stale_params / insufficient
	Note       *string         `json:"note"`
	Run        *Info           `json:"run"`
	Kind       *string         `json:"kind"`
	KindText   *string         `json:"kind_text"`
	Level      *string         `json:"level"`
	LevelText  *string         `json:"level_text"`
	Optimistic bool            `json:"optimistic"`
	Stats      *backtest.Stats `json:"stats"`
	Control    *ControlText    `json:"control"`
	Others     []Other         `json:"others"`
}

func empty(status string, kind *string, run *Info) Reference {
	out := Reference{Status: status, Note: Note(status), Run: run, Kind: kind, Others: []Other{}}
	if kind != nil {
		if *kind != "" {
			text := signals.NameOf(*kind)
			out.KindText = &text
		}
		out.Optimistic = *kind == OptimisticKind
	}
	return out
}

func stored(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// For is reference_for: kinds[0] is the main reference, the others go to Others, each at the level it can use. run is
// what VisibleRun answered, with its state.
func For(kinds []string, label, industry *string, cfg config.Assistant, today basis.Date, run *Run,
	state string) (Reference, error) {
	if len(kinds) == 0 || slices.ContainsFunc(kinds, func(kind string) bool { return !slices.Contains(signals.BuyKinds, kind) }) {
		return Reference{}, pyapi.New("invalid_argument: kind 必须是 " + strings.Join(signals.BuyKinds, "、") + " 之一")
	}
	main := kinds[0]
	if run == nil {
		return empty("no_run", &main, nil), nil
	}
	info := InfoOf(run, cfg, today)
	if state != "ok" {
		return empty(state, &main, info), nil
	}
	var summary backtest.Summary
	if err := json.Unmarshal(run.Summary, &summary); err != nil {
		return Reference{}, fmt.Errorf("backtest summary: %w", err)
	}
	if summary.Cells == nil || summary.Controls == nil || summary.Tables.ByKind == nil {
		return Reference{}, errors.New("the stored summary lacks a part")
	}
	out := empty("ok", &main, info)
	counts := map[string]int{}
	for _, row := range summary.Tables.ByKind {
		counts[row.Kind] = row.Signals
	}
	for _, kind := range kinds[1:] {
		other := Other{Kind: kind, KindText: signals.NameOf(kind), Signals: counts[kind]}
		if found := backtest.Pick(summary, kind, label, industry); found != nil {
			level, words := found.Level, LevelText(kind, found.Regime, found.Industry)
			other.Level, other.LevelText, other.Signals, other.AvgR = &level, &words, found.Stats.Signals, stored(found.Stats.AvgR)
		}
		out.Others = append(out.Others, other)
	}
	picked := backtest.Pick(summary, main, label, industry)
	if picked == nil {
		out.Status, out.Note = "insufficient", Note("insufficient")
		return out, nil
	}
	level, words := picked.Level, LevelText(main, picked.Regime, picked.Industry)
	out.Level, out.LevelText, out.Stats, out.Control = &level, &words, &picked.Stats, ControlShown(picked.Control)
	return out, nil
}

// IndustryOf is industry_of: the ticker's industry group as classified by cutoff, or nil.
func IndustryOf(tx *gorm.DB, ticker string, cutoff time.Time) (*string, error) {
	var groups []*string
	err := tx.Raw(`SELECT "group" FROM sector_classifications WHERE ticker = ? AND fetched_at <= ? `+
		`ORDER BY fetched_at DESC, id DESC LIMIT 1`, strings.ToUpper(ticker), cutoff).Scan(&groups).Error
	if err != nil || len(groups) == 0 || groups[0] == nil || *groups[0] == "" {
		return nil, err
	}
	return groups[0], nil
}

// MarketLabel is the market label of the session's latest run, or nil.
func MarketLabel(tx *gorm.DB, session basis.Date) (*string, error) {
	var labels []*string
	err := tx.Raw("SELECT market->>'label' FROM v3_runs WHERE session = ? ORDER BY created_at DESC, id DESC LIMIT 1", session).
		Scan(&labels).Error
	if err != nil || len(labels) == 0 || labels[0] == nil || *labels[0] == "" {
		return nil, err
	}
	return labels[0], nil
}

// ForPlan is plan_reference: the plan's buy signals under the market of the day it was saved and the ticker's industry.
// run and state are what VisibleRun answered; cutoff's own calendar day is "today".
func ForPlan(tx *gorm.DB, cfg config.Assistant, cutoff time.Time, run *Run, state, ticker string, session basis.Date,
	signalKinds []string) (Reference, error) {
	today := basis.DateOf(cutoff)
	var kinds []string
	for _, kind := range signalKinds {
		if slices.Contains(signals.BuyKinds, kind) {
			kinds = append(kinds, kind)
		}
	}
	switch {
	case run == nil && len(kinds) > 0:
		return empty("no_run", &kinds[0], nil), nil
	case run == nil:
		return empty("no_run", nil, nil), nil
	case len(kinds) == 0:
		out := empty("insufficient", nil, InfoOf(run, cfg, today))
		text := notFromSignalNote
		out.Note = &text
		return out, nil
	}
	label, err := MarketLabel(tx, session)
	if err != nil {
		return Reference{}, err
	}
	industry, err := IndustryOf(tx, ticker, cutoff)
	if err != nil {
		return Reference{}, err
	}
	return For(kinds, label, industry, cfg, today, run, state)
}

// Plan is ForPlan with the newest run.
func Plan(tx *gorm.DB, cfg config.Assistant, cutoff time.Time, ticker string, session basis.Date,
	signalKinds []string) (Reference, error) {
	run, state, err := VisibleRun(tx, cfg)
	if err != nil {
		return Reference{}, err
	}
	return ForPlan(tx, cfg, cutoff, run, state, ticker, session, signalKinds)
}

// Kind is reference_of: one signal kind, with the market of session and the industry of ticker when one is given ("" is
// none).
func Kind(tx *gorm.DB, cfg config.Assistant, cutoff time.Time, session basis.Date, kind, ticker string) (Reference, error) {
	var label, industry *string
	var err error
	if ticker != "" {
		if label, err = MarketLabel(tx, session); err != nil {
			return Reference{}, err
		}
		if industry, err = IndustryOf(tx, ticker, cutoff); err != nil {
			return Reference{}, err
		}
	}
	run, state, err := VisibleRun(tx, cfg)
	if err != nil {
		return Reference{}, err
	}
	return For([]string{kind}, label, industry, cfg, basis.DateOf(cutoff), run, state)
}
