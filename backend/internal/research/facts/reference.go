package facts

// The historical reference of a pending plan (the brief's part of facts/backtest_view.py). Only the last finished
// backtest run is read, and it is not shown once the rules it was made with are no longer the rules.

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

const (
	notFromSignalNote = "这份计划不是由买入信号生成的"
	optimisticKind    = "oversold_base"
)

var statusNote = map[string]string{"no_run": "还没有回测结果", "stale_params": "信号参数已变，需要重跑回测",
	"insufficient": "样本不足"}

// sameValue compares two recorded parameter values: numerically when both read as numbers, by their text otherwise.
func sameValue(stored any, current string) bool {
	text := fmt.Sprint(stored)
	a, errA := decimal.NewFromString(text)
	b, errB := decimal.NewFromString(current)
	if errA == nil && errB == nil {
		return a.Equal(b)
	}
	return text == current
}

func decodeObject(data []byte) (map[string]any, error) {
	out := map[string]any{}
	if len(data) == 0 {
		return out, nil
	}
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	err := decoder.Decode(&out)
	return out, err
}

// FirstSession is the first trading day on or after day: where a backtest's signals start.
func FirstSession(day time.Time) time.Time {
	for !calendar.IsTradingDay(day) {
		day = day.AddDate(0, 0, 1)
	}
	return day
}

// paramsMatch says whether a run's recorded parameters are the current ones.
func paramsMatch(recorded json.RawMessage, asOf AsOf) (bool, error) {
	params, err := decodeObject(recorded)
	if err != nil {
		return false, err
	}
	current, err := SignalParams(asOf.Config)
	if err != nil {
		return false, err
	}
	data, err := json.Marshal(current)
	if err != nil {
		return false, err
	}
	wanted, err := decodeObject(data)
	if err != nil {
		return false, err
	}
	stored, ok := params["signals"].(map[string]any)
	if !ok || !slices.Equal(slices.Sorted(maps.Keys(stored)), slices.Sorted(maps.Keys(wanted))) {
		return false, nil
	}
	for key, value := range wanted {
		if !sameValue(stored[key], fmt.Sprint(value)) {
			return false, nil
		}
	}
	cfg := asOf.Config.Backtest
	start, err := time.Parse(time.DateOnly, cfg.Start)
	if err != nil {
		return false, fmt.Errorf("backtest.start: %w", err)
	}
	number := func(f float64) string { return strconv.FormatFloat(f, 'g', -1, 64) }
	if params["zone_fill"] != true { // a run made with the old fill rule is not shown
		return false, nil
	}
	for key, value := range map[string]string{
		"slippage": number(cfg.Slippage), "hold_cap": strconv.Itoa(cfg.HoldCap),
		"valid_sessions": strconv.Itoa(asOf.Config.V3.ValidSessions), "control_stop_atr": number(cfg.ControlStopATR),
		"min_sample": strconv.Itoa(cfg.MinSample), "control_per_year": strconv.Itoa(cfg.ControlPerYear),
		"control_seed": strconv.Itoa(cfg.ControlSeed), "start": FirstSession(start).Format(time.DateOnly),
	} {
		if found, ok := params[key]; !ok || !sameValue(found, value) {
			return false, nil
		}
	}
	return true, nil
}

// runState is the newest finished run and whether it may be shown: "ok", "stale_params" or "no_run".
type runState struct {
	run   *model.BacktestRun
	state string
}

func visibleRun(conn *gorm.DB, asOf AsOf) (runState, error) {
	none := runState{state: "no_run"}
	ready, err := repository.BacktestTablesReady(conn)
	if err != nil || !ready {
		return none, err
	}
	run, err := repository.LatestDoneRun(conn)
	if err != nil || run == nil {
		return none, err
	}
	match, err := paramsMatch(run.Params, asOf)
	if err != nil {
		return none, err
	}
	if !match {
		return runState{run: run, state: "stale_params"}, nil
	}
	return runState{run: run, state: "ok"}, nil
}

func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func kindText(kind string) string {
	if found, ok := signals.Text[kind]; ok {
		return found
	}
	return kind
}

func newReference(status, kind string, run *brief.ReferenceRun) *brief.Reference {
	out := &brief.Reference{Status: status, Note: text(statusNote[status]), Run: run, Kind: text(kind),
		Optimistic: kind == optimisticKind, Others: []brief.ReferenceOther{}}
	if kind != "" {
		out.KindText = text(kindText(kind))
	}
	return out
}

func runInfo(run *model.BacktestRun, asOf AsOf, today time.Time) (*brief.ReferenceRun, error) {
	if run.Through == nil {
		return nil, errors.New("the finished run has no last day")
	}
	through := run.Through.Format(time.DateOnly)
	days := int(today.Sub(*run.Through).Hours() / 24)
	return &brief.ReferenceRun{ID: run.ID, Through: &through, Stale: days > asOf.Config.Backtest.StaleDays}, nil
}

func decodeSummary(data json.RawMessage) (backtest.Summary, error) {
	var summary backtest.Summary
	var shape struct {
		Cells    *json.RawMessage `json:"cells"`
		Controls *json.RawMessage `json:"controls"`
		Tables   *struct {
			ByKind *json.RawMessage `json:"by_kind"`
		} `json:"tables"`
	}
	if err := json.Unmarshal(data, &shape); err != nil {
		return summary, err
	}
	if shape.Cells == nil || shape.Controls == nil || shape.Tables == nil || shape.Tables.ByKind == nil {
		return summary, errors.New("the stored summary lacks a part")
	}
	err := json.Unmarshal(data, &summary)
	return summary, err
}

func levelText(kind string, regime, industry *string) string {
	parts := []string{kindText(kind)}
	if regime != nil {
		label, ok := brief.RegimeLabelText[*regime]
		if !ok {
			label = *regime
		}
		parts = append(parts, label)
	}
	if industry != nil {
		parts = append(parts, *industry)
	}
	return strings.Join(parts, " × ")
}

func controlOf(control *backtest.Control) *brief.ReferenceControl {
	if control == nil {
		return nil
	}
	var parts []string
	if control.Regime != nil && *control.Regime != "" {
		label, ok := brief.RegimeLabelText[*control.Regime]
		if !ok {
			label = *control.Regime
		}
		parts = append(parts, label)
	}
	if control.Industry != nil && *control.Industry != "" {
		parts = append(parts, *control.Industry)
	}
	level := strings.Join(parts, " × ")
	if level == "" {
		level = brief.ControlAllText
	}
	filled := control.Filled
	return &brief.ReferenceControl{LevelText: &level, Filled: &filled, AvgR: text(control.AvgR), Ret20: control.Ret20,
		EdgeR: text(control.EdgeR), EdgeRet20: control.EdgeRet20}
}

// referenceFor is the historical reference of a plan's signal kinds under the market label and industry: the finest
// level that has numbers, with the level named. kinds[0] is the main one.
func referenceFor(found runState, kinds []string, regime, industry *string, asOf AsOf,
	today time.Time) (*brief.Reference, error) {
	main := kinds[0]
	if found.run == nil {
		return newReference("no_run", main, nil), nil
	}
	info, err := runInfo(found.run, asOf, today)
	if err != nil {
		return nil, err
	}
	if found.state != "ok" {
		return newReference(found.state, main, info), nil
	}
	summary, err := decodeSummary(found.run.Summary)
	if err != nil {
		return nil, err
	}
	picked := backtest.Pick(summary, main, regime, industry)
	out := newReference("ok", main, info)
	counts := map[string]int{}
	for _, row := range summary.Tables.ByKind {
		counts[row.Kind] = row.Signals
	}
	for _, kind := range kinds[1:] {
		other := brief.ReferenceOther{Kind: kind, KindText: kindText(kind), Signals: counts[kind]}
		if found := backtest.Pick(summary, kind, regime, industry); found != nil {
			level, words := found.Level, levelText(kind, found.Regime, found.Industry)
			other.Level, other.LevelText, other.Signals, other.AvgR = &level, &words, found.Stats.Signals, text(found.Stats.AvgR)
		}
		out.Others = append(out.Others, other)
	}
	if picked == nil {
		out.Status, out.Note = "insufficient", text(statusNote["insufficient"])
		return out, nil
	}
	level, words := picked.Level, levelText(main, picked.Regime, picked.Industry)
	out.Level, out.LevelText = &level, &words
	signalsCount, filled := picked.Stats.Signals, picked.Stats.Filled
	out.Stats = &brief.ReferenceStats{Signals: &signalsCount, Filled: &filled, WinRate: text(picked.Stats.WinRate),
		AvgR: text(picked.Stats.AvgR)}
	out.Control = controlOf(picked.Control)
	return out, nil
}

// marketLabel is the market label of the session's latest run, nil when it has none.
func marketLabel(conn *gorm.DB, session time.Time) (*string, error) {
	run, err := repository.LatestRun(conn, &session)
	if err != nil || run == nil {
		return nil, err
	}
	var market struct {
		Label string `json:"label"`
	}
	if len(run.Market) > 0 {
		if err := json.Unmarshal(run.Market, &market); err != nil {
			return nil, err
		}
	}
	return text(market.Label), nil
}

// planReference is the reference shown on a plan's brief line: its signal kinds, the market label of the day it was
// saved and the stock's industry. A plan that did not come from a buy signal has no cell to look up.
func planReference(conn *gorm.DB, plan model.Plan, kinds []string, asOf AsOf, found runState) (*brief.Reference, error) {
	today := calendar.Day(asOf.Cutoff)
	var buys []string
	for _, kind := range kinds {
		if slices.Contains(signals.BuyKinds, kind) {
			buys = append(buys, kind)
		}
	}
	if found.run == nil {
		main := ""
		if len(buys) > 0 {
			main = buys[0]
		}
		return newReference("no_run", main, nil), nil
	}
	if len(buys) == 0 {
		info, err := runInfo(found.run, asOf, today)
		if err != nil {
			return nil, err
		}
		out := newReference("insufficient", "", info)
		out.Note = text(notFromSignalNote)
		return out, nil
	}
	regime, err := marketLabel(conn, plan.Session)
	if err != nil {
		return nil, err
	}
	sectors, err := repository.Sectors(conn, []string{plan.Ticker}, asOf.Cutoff)
	if err != nil {
		return nil, err
	}
	var industry *string
	if group := sectors[strings.ToUpper(plan.Ticker)].Group; group != nil && *group != "" {
		industry = group
	}
	return referenceFor(found, buys, regime, industry, asOf, today)
}
