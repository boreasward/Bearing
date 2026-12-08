package view

// facts.backtest_view: everything reads only the last run that finished done and degrades quietly to no_run.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/research/reference"
)

const (
	notInRunNote = "上次回测不含这只股票，重跑后才有"
	historyLimit = 10
)

var (
	pageNotes = []string{"数字来自今天的成分股，偏乐观", "不含 agent 二次确认和财报回避", "规则未经样本外验证"}
	tradeText = map[string]string{"exited": "已结束", "unfinished": "进行中", "not_filled": "未成交", "skipped": "已有计划"}
	exitText  = map[string]string{"initial_stop": "初始止损", "trailing_stop": "移动止损", "trend_broken": "趋势破坏", "cap": "到上限"}
	horizons  = []string{"5", "10", "20"}
)

// Reference is the historical reference of a plan or a signal kind.
type Reference = reference.Reference

// PlanReference is reference.Plan at the page's cutoff.
func PlanReference(tx *gorm.DB, env Env, ticker string, session basis.Date, signalKinds []string) (Reference, error) {
	return reference.Plan(tx, env.Cfg, env.CutoffAt.UTC(), ticker, session, signalKinds)
}

// KindReference is reference.Kind at the page's cutoff and session.
func KindReference(tx *gorm.DB, env Env, kind, ticker string) (Reference, error) {
	return reference.Kind(tx, env.Cfg, env.CutoffAt.UTC(), env.Session, kind, ticker)
}

type byKindRow struct {
	Kind    string            `json:"kind"`
	Signals json.RawMessage   `json:"signals"`
	Stats   json.RawMessage   `json:"stats"`
	Control *backtest.Control `json:"control"`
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
	Status string          `json:"status"`
	Note   *string         `json:"note"`
	Run    *reference.Info `json:"run"`
	Total  int             `json:"total"`
	Rows   []HistoryRow    `json:"rows"`
}

// TickerHistory is ticker_history for an upper-case ticker.
func TickerHistory(tx *gorm.DB, ticker string, cfg config.Assistant, today basis.Date) (History, error) {
	out := History{Status: "no_run", Note: reference.Note("no_run"), Rows: []HistoryRow{}}
	run, state, err := reference.VisibleRun(tx, cfg)
	if err != nil || run == nil {
		return out, err
	}
	out.Run = reference.InfoOf(run, cfg, today)
	if state != "ok" {
		out.Status, out.Note = state, reference.Note(state)
		return out, nil
	}
	if err := tx.Raw("SELECT count(*) FROM v3_backtest_trades WHERE run_id = ? AND ticker = ? AND NOT control", run.ID, ticker).
		Scan(&out.Total).Error; err != nil {
		return out, err
	}
	out.Status, out.Note = "ok", nil
	if out.Total == 0 {
		report, err := reference.DecodeObject(run.Report)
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
			row.KindsText = append(row.KindsText, signals.NameOf(kind))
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
	Kind       string                 `json:"kind"`
	KindText   string                 `json:"kind_text"`
	Optimistic bool                   `json:"optimistic"`
	Stats      json.RawMessage        `json:"stats"`
	Control    *reference.ControlText `json:"control"`
	Live       Live                   `json:"live"`
}

// PageRun is the run line of the backtest page.
type PageRun struct {
	reference.Info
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
			out = append(out, reference.PyText(item))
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

func pageRun(run *reference.Run, info reference.Info) (*PageRun, error) {
	params, err := reference.DecodeObject(run.Params)
	if err != nil {
		return nil, err
	}
	report, err := reference.DecodeObject(run.Report)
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
		Info: info, Start: params["start"], PoolAsOf: params["pool_as_of"], PoolSize: params["pool_size"],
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
		Status: "no_run", Note: reference.Note("no_run"), Notes: pageNotes, ByKind: []KindRow{},
		ByKindRegime: []map[string]any{}, ByKindIndustry: []map[string]any{}, ByYear: []map[string]any{},
	}
	run, state, err := reference.VisibleRun(tx, cfg)
	if err != nil || run == nil {
		return out, err
	}
	if out.Run, err = pageRun(run, *reference.InfoOf(run, cfg, today)); err != nil {
		return out, err
	}
	if state != "ok" {
		out.Status, out.Note = state, reference.Note(state)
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
			Kind: row.Kind, KindText: signals.NameOf(row.Kind), Optimistic: row.Kind == reference.OptimisticKind, Stats: row.Stats,
			Control: reference.ControlShown(row.Control), Live: score,
		})
	}
	for _, row := range all.ByKindRegime {
		row["level_text"] = reference.LevelText(reference.PyText(row["kind"]), textOf(row, "regime"), nil)
		out.ByKindRegime = append(out.ByKindRegime, row)
	}
	for _, row := range all.ByKindIndustry {
		row["level_text"] = reference.LevelText(reference.PyText(row["kind"]), nil, textOf(row, "industry"))
		out.ByKindIndustry = append(out.ByKindIndustry, row)
	}
	out.ByYear = append(out.ByYear, all.ByYear...)
	return out, nil
}
