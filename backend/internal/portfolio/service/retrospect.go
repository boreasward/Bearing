package service

// facts.retrospect: one record per ended plan, the weekly summary with as-of account snapshots and the rule statistics,
// all computed on read and never stored.

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

const (
	retroBarLimit    = 400 // the most bars one plan reads
	holdTailSessions = 120 // how far past the validity window the hypothetical result runs, so old records stop drifting
	retroNote        = "规则未经验证；样本不足的组不给数"
)

var ruleKeys = []string{"signal_kinds", "industry"}

// newYorkDay is value.astimezone(NY).date().
func newYorkDay(t time.Time) time.Time { return calendar.Day(t.In(calendar.NewYork())) }

func timeOf(d *basis.Date) *time.Time {
	if d == nil {
		return nil
	}
	t := d.Time()
	return &t
}

// levelsDay is the day whose basis the plan's levels are in: the last session the host reviewed it (splits are applied
// only there), else the day it was saved.
func levelsDay(row model.Plan) time.Time {
	if row.ReviewedThrough != nil {
		return row.ReviewedThrough.Time()
	}
	return row.Session.Time()
}

// attributed is the plan's own trades: tied to it by plan_id, or whose request id an event of the plan refers to.
func attributed(trades []model.Trade, planID int64, events []model.PlanEvent) ([]model.Trade, error) {
	refs := map[string]bool{}
	for _, event := range events {
		var list []any
		if len(event.Refs) > 0 && string(event.Refs) != "null" {
			if err := json.Unmarshal(event.Refs, &list); err != nil {
				return nil, fmt.Errorf("refs of plan %d: %w", planID, err)
			}
		}
		for _, ref := range list {
			if text, ok := ref.(string); ok {
				refs[text] = true
			}
		}
	}
	var out []model.Trade
	for _, t := range trades {
		if (t.PlanID != nil && *t.PlanID == planID) || refs[t.RequestID] {
			out = append(out, t)
		}
	}
	return out, nil
}

// retroBars reads the plan's bars to the end of its own window, as Decimals, in the basis of its levels.
func retroBars(tx *gorm.DB, env Env, row model.Plan, session time.Time, splits []basis.Split) ([]retrospect.Bar, error) {
	end := calendar.AddTradingDays(row.ValidUntil.Time(), holdTailSessions+2)
	if session.Before(end) {
		end = session
	}
	rows, err := repository.ReadBars(tx, row.Ticker, basis.DateOf(end), env.CutoffAt, retroBarLimit)
	if err != nil {
		return nil, err
	}
	bars := make([]basis.DecimalBar, len(rows))
	for i, bar := range rows {
		values := [4]decimal.Decimal{}
		for j, stored := range []decimal.Decimal{bar.Open, bar.High, bar.Low, bar.Close} {
			if values[j], err = basis.CloseValue(stored); err != nil {
				return nil, fmt.Errorf("bar of %s on %s: %w", row.Ticker, bar.PriceDate, err)
			}
		}
		volume := bar.Volume
		bars[i] = basis.DecimalBar{
			PriceDate: bar.PriceDate.Time(), Open: &values[0], High: &values[1], Low: &values[2], Close: &values[3], Volume: &volume,
		}
	}
	moved := basis.BarsAsOfDecimal(bars, splits, levelsDay(row))
	out := make([]retrospect.Bar, len(moved))
	for i, bar := range moved {
		out[i] = retrospect.Bar{Date: bar.PriceDate, Volume: *bar.Volume, Bar: plan.Bar{Open: *bar.Open, High: *bar.High, Low: *bar.Low, Close: *bar.Close}}
	}
	return out, nil
}

// indicatorBars are the bars as the analysis owners read them.
func indicatorBars(bars []retrospect.Bar) []indicators.Bar {
	out := make([]indicators.Bar, len(bars))
	for i, bar := range bars {
		out[i] = indicators.Bar{Date: bar.Date, Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close,
			Volume: bar.Volume}
	}
	return out
}

// signalContext gives the day's trend break, the swing low after the third target and the ATR, as the daily review reads
// them. The trend break's no-repeat look-back stops at the fill day.
func signalContext(p signals.Params) retrospect.ContextFunc {
	return func(history []retrospect.Bar, since *time.Time, start time.Time) (retrospect.Context, error) {
		var repeatSince *time.Time
		if !start.IsZero() {
			repeatSince = &start
		}
		bars := indicatorBars(history)
		var trendBreak *string
		for _, signal := range signals.On(bars, p, repeatSince) {
			if signal.Kind == "trend_break" {
				reason := checkup.SignalReason(signal)
				trendBreak = &reason
				break
			}
		}
		return retrospect.Context{TrendBreak: trendBreak, SwingLow: swings.LowSince(bars, since, p.SwingK),
			ATR: indicators.ATR14(bars)}, nil
	}
}

func retroPlan(row model.Plan) (retrospect.Plan, error) {
	kinds, err := stringList(row.SignalKinds)
	if err != nil {
		return retrospect.Plan{}, fmt.Errorf("signal kinds of plan %d: %w", row.ID, err)
	}
	return retrospect.Plan{
		Plan: DomainPlan(row), ID: row.ID, Ticker: row.Ticker, Status: row.Status, Session: row.Session.Time(),
		EndedSession: timeOf(row.EndedSession), EndReason: row.EndReason, SignalKinds: kinds, ResearchID: row.ResearchID,
		Outcome: row.Outcome,
	}, nil
}

// records is one row per ended plan, newest first, replayed with bars up to session.
func records(tx *gorm.DB, env Env, session time.Time) ([]retrospect.Record, error) {
	params, err := signals.Default().With(env.Cfg.V3.Signals)
	if err != nil {
		return nil, pyapi.New(err.Error())
	}
	context := signalContext(params)
	industries, err := repository.WatchIndustries(tx)
	if err != nil {
		return nil, err
	}
	plans, err := repository.PlansByStatus(tx, plan.Ended, 0)
	if err != nil {
		return nil, err
	}
	trades := map[string][]model.Trade{}
	splits := map[string][]basis.Split{}
	out := []retrospect.Record{}
	for _, row := range plans {
		ticker := row.Ticker
		if _, read := trades[ticker]; !read {
			if trades[ticker], err = repository.Trades(tx, ticker); err != nil {
				return nil, err
			}
			if splits[ticker], err = repository.SplitEvents(tx, ticker, env.CutoffAt); err != nil {
				return nil, err
			}
		}
		events, err := repository.Events(tx, row.ID)
		if err != nil {
			return nil, err
		}
		own, err := attributed(trades[ticker], row.ID, events)
		if err != nil {
			return nil, err
		}
		bars, err := retroBars(tx, env, row, session, splits[ticker])
		if err != nil {
			return nil, err
		}
		domainPlan, err := retroPlan(row)
		if err != nil {
			return nil, err
		}
		input := retrospect.RecordInput{Plan: domainPlan, Trades: DomainTrades(own), Bars: bars, Context: context}
		for _, event := range events {
			input.Events = append(input.Events, retrospect.Event{Event: event.Event, Reason: event.Reason, Session: event.Session.Time()})
		}
		if len(domainPlan.SignalKinds) == 0 {
			candidate, err := repository.CandidateAt(tx, row.Session, ticker)
			if err != nil {
				return nil, err
			}
			if candidate != nil {
				rules, err := stringList(candidate.TriggerRules)
				if err != nil {
					return nil, fmt.Errorf("trigger rules of %s: %w", ticker, err)
				}
				input.Candidate = &retrospect.Candidate{TriggerRules: rules, Industry: candidate.Industry}
			}
		}
		if industry, ok := industries[ticker]; ok {
			input.Industry = &industry
		}
		record, err := retrospect.PlanRecord(input)
		if err != nil {
			return nil, fmt.Errorf("record of plan %d: %w", row.ID, err)
		}
		out = append(out, record)
	}
	return out, nil
}

// asofLedger is the account at the close of session: closes up to it, but only the cash flows, trades and splits
// effective by through (New York days). The closes read already contain every split before the cutoff, so they are moved
// back to through's basis.
func asofLedger(tx *gorm.DB, env Env, session, through time.Time) (account.LedgerView, error) {
	allTrades, err := repository.Trades(tx, "")
	if err != nil {
		return account.LedgerView{}, err
	}
	var trades []model.Trade
	for _, t := range allTrades {
		if !newYorkDay(t.ExecutedAt.Time()).After(through) {
			trades = append(trades, t)
		}
	}
	allFlows, err := repository.CashFlows(tx)
	if err != nil {
		return account.LedgerView{}, err
	}
	var flows []model.CashFlow
	for _, f := range allFlows {
		if !newYorkDay(f.EffectiveAt.Time()).After(through) {
			flows = append(flows, f)
		}
	}
	closes := map[string]decimal.Decimal{}
	splits := map[string][]basis.Split{}
	for _, ticker := range tickers(trades) {
		bars, err := repository.ReadBars(tx, ticker, basis.DateOf(session), env.CutoffAt, repository.BarLimit)
		if err != nil {
			return account.LedgerView{}, err
		}
		known, err := repository.SplitEvents(tx, ticker, env.CutoffAt)
		if err != nil {
			return account.LedgerView{}, err
		}
		if len(bars) > 0 {
			last, err := basis.CloseValue(bars[len(bars)-1].Close)
			if err != nil {
				return account.LedgerView{}, err
			}
			closes[ticker] = basis.PriceAsOf(last, known, through)
		}
		splits[ticker] = slices.DeleteFunc(known, func(s basis.Split) bool { return calendar.Day(s.Day).After(through) })
	}
	return account.Ledger(DomainCashFlows(flows), DomainTrades(trades), closes, splits)
}

func weeklyView(tx *gorm.DB, env Env, weekEnd time.Time) (retrospect.Summary, error) {
	weekStart, _ := retrospect.WeekBounds(weekEnd)
	all, err := records(tx, env, weekEnd)
	if err != nil {
		return retrospect.Summary{}, err
	}
	// the start snapshot is cut before the week's first trading day: flows and trades up to the day before it
	// (weekends and holidays included), closes of the previous session
	days := calendar.TradingDaysBetween(weekStart, weekEnd)
	if len(days) == 0 {
		return retrospect.Summary{}, fmt.Errorf("no trading day between %s and %s", weekStart, weekEnd)
	}
	start, err := asofLedger(tx, env, calendar.AddTradingDays(days[0], -1), days[0].AddDate(0, 0, -1))
	if err != nil {
		return retrospect.Summary{}, err
	}
	end, err := asofLedger(tx, env, weekEnd, weekEnd)
	if err != nil {
		return retrospect.Summary{}, err
	}
	var signals []retrospect.Signal
	for _, day := range days {
		rows, err := repository.SignalsOn(tx, basis.DateOf(day))
		if err != nil {
			return retrospect.Summary{}, err
		}
		for _, row := range rows {
			signal := retrospect.Signal{Kind: row.Kind}
			if row.Outcome != nil {
				signal.Outcome = *row.Outcome
			}
			signals = append(signals, signal)
		}
	}
	return retrospect.WeeklySummary(retrospect.WeekInput{
		Records: all, WeekStart: weekStart, WeekEnd: weekEnd, EquityStart: start.Equity, EquityEnd: end.Equity,
		RealizedPnl: basis.Sub(end.RealizedPnl, start.RealizedPnl), Signals: signals,
	}), nil
}

// WeekEndOf is the last trading day of the calendar week of day.
func WeekEndOf(day time.Time) (time.Time, error) {
	day = calendar.Day(day)
	monday := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
	sunday := monday.AddDate(0, 0, 6)
	var days []time.Time
	if sunday.Year() <= 9999 {
		days = calendar.TradingDaysBetween(monday, sunday)
	}
	if len(days) == 0 {
		return time.Time{}, pyapi.New("invalid_argument: " + day.Format("2006-01-02") + " 所在的日历周无法归一（越出日历或没有交易日）")
	}
	return days[len(days)-1], nil
}

// RuleTables are the statistics by signal kind and by industry.
type RuleTables map[string][]retrospect.Stat

// Retrospect is the body of GET /api/retrospect.
type Retrospect struct {
	Records []retrospect.Record `json:"records"`
	Weekly  retrospect.Summary  `json:"weekly"`
	Rules   struct {
		Realized     RuleTables `json:"realized"`
		Hypothetical RuleTables `json:"hypothetical"`
	} `json:"rules"`
	Empty     bool   `json:"empty"`
	MinSample int    `json:"min_sample"`
	Note      string `json:"note"`
}

// ReadRetrospect is retrospect_view: the latest limit records, the summary of the current week (or of the week of
// week) and the rule statistics over every record.
func ReadRetrospect(tx *gorm.DB, env Env, limit int, week *time.Time) (Retrospect, error) {
	all, err := records(tx, env, env.Session.Time())
	if err != nil {
		return Retrospect{}, err
	}
	_, weekEnd := retrospect.WeekBounds(env.Session.Time())
	if week != nil {
		if weekEnd, err = WeekEndOf(*week); err != nil {
			return Retrospect{}, err
		}
	}
	out := Retrospect{Empty: len(all) == 0, MinSample: env.Cfg.V3.RetroMinSample, Note: retroNote}
	if out.Weekly, err = weeklyView(tx, env, weekEnd); err != nil {
		return Retrospect{}, err
	}
	out.Rules.Realized, out.Rules.Hypothetical = RuleTables{}, RuleTables{}
	for _, key := range ruleKeys {
		out.Rules.Realized[key] = retrospect.RuleStats(all, key, true, out.MinSample)
		out.Rules.Hypothetical[key] = retrospect.RuleStats(all, key, false, out.MinSample)
	}
	out.Records = all[:min(limit, len(all))]
	return out, nil
}
