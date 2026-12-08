package facts

// The host's daily plan review (facts/review.py): every active plan, one trading day at a time from where it was last
// reviewed through the session. All arithmetic is in the execution functions; this file owns the reads, the writes and
// the day order. Host events are idempotent per (plan, session, event). The caller owns the transaction.
//
// The writes to v3_plans and v3_plan_events are a temporary exception (OWNERSHIP.md): they belong to portfolio.

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	ledgers "github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	planrules "github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
	"github.com/boreasward/Bearing/backend/internal/domain/targets"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

// reviewBars covers the catch-up window, which is far shorter than a year of sessions.
const reviewBars = 400

// ReviewError is a plan whose review failed.
type ReviewError struct {
	PlanID int64  `json:"plan_id"`
	Ticker string `json:"ticker"`
	Error  string `json:"error"`
}

// Review is what one pass changed, the holdings it could not check and the plans that failed.
type Review struct {
	Changes   []model.PlanEvent `json:"changes"`
	Unchecked []string          `json:"unchecked"`
	Errors    []ReviewError     `json:"errors"`
}

// ReviewPlans is one pass over every active plan. Each plan is reviewed in its own savepoint: bad data in one rolls
// back only that one.
func ReviewPlans(conn *gorm.DB, asOf AsOf) (Review, error) {
	out := Review{Changes: []model.PlanEvent{}, Unchecked: []string{}, Errors: []ReviewError{}}
	plans, err := repository.PlansByStatus(conn, repository.ActiveStatuses, 0)
	if err != nil {
		return out, err
	}
	for _, plan := range plans {
		one := reviewer{asOf: asOf, plan: plan, unchecked: slices.Clone(out.Unchecked)}
		err := guarded(conn, func(tx *gorm.DB) error {
			one.conn = tx
			return one.run()
		})
		if err != nil {
			slog.Warn("plan review failed", "plan", plan.ID, "ticker", plan.Ticker, "error", err)
			message := []rune(err.Error())
			out.Errors = append(out.Errors, ReviewError{PlanID: plan.ID, Ticker: plan.Ticker,
				Error: string(message[:min(len(message), 200)])})
			continue
		}
		out.Changes = append(out.Changes, one.changes...)
		out.Unchecked = one.unchecked
	}
	return out, nil
}

// reviewer walks one plan.
type reviewer struct {
	conn      *gorm.DB
	asOf      AsOf
	plan      model.Plan
	params    signals.Params
	changes   []model.PlanEvent
	unchecked []string // the pass's list so far; the plan's own entries are kept only when it succeeds
}

func (r *reviewer) emit(day time.Time, event, reason string, before, after map[string]any) error {
	saved, err := repository.InsertEvent(r.conn, model.NewPlanEvent{PlanID: r.plan.ID, Session: day, Event: event,
		Reason: reason, Before: before, After: after, Source: "host"})
	if err == nil && saved != nil {
		r.changes = append(r.changes, *saved)
	}
	return err
}

func (r *reviewer) update(fields map[string]any) error {
	saved, err := repository.UpdatePlan(r.conn, r.plan.ID, fields)
	if err == nil {
		r.plan = saved
	}
	return err
}

// startAnchor is the first day to review: the session after reviewed_through, else the start, else the validity.
func startAnchor(p model.Plan) time.Time {
	switch {
	case p.ReviewedThrough != nil:
		return calendar.AddTradingDays(*p.ReviewedThrough, 1)
	case p.StartSession != nil:
		return *p.StartSession
	}
	return p.ValidFrom
}

func tradeDay(t ledgers.Trade) time.Time { return calendar.Day(t.ExecutedAt.In(calendar.NewYork())) }

// holdingOn is the average cost and the shares held at the end of day; zeros when nothing is held or the records do
// not add up. A back-filled review must not see later buys and sells.
func holdingOn(trades []ledgers.Trade, splits []basis.Split, day time.Time) (cost, quantity decimal.Decimal, err error) {
	var upto []ledgers.Trade
	for _, t := range trades {
		if !tradeDay(t).After(day) {
			upto = append(upto, t)
		}
	}
	book, err := ledgers.Build(upto, splits)
	var broken *ledgers.PositionError
	switch {
	case errors.As(err, &broken):
		return indicators.Zero, indicators.Zero, nil
	case err != nil:
		return indicators.Zero, indicators.Zero, err
	case book.Position == nil:
		return indicators.Zero, indicators.Zero, nil
	}
	return book.Position.AvgCost, book.Position.Quantity, nil
}

// shares is int(quantity / factor_after(splits, day)).
func shares(quantity decimal.Decimal, splits []basis.Split, day time.Time) int64 {
	return indicators.Div(quantity, basis.FactorAfter(splits, day)).Truncate(0).IntPart()
}

// trancheBase is the shares held at the open of day plus that day's buys: the base of a staged-exit tranche. Unknown
// when the records do not add up, so the tranche stays empty rather than becoming zero.
func trancheBase(trades []ledgers.Trade, splits []basis.Split, day time.Time) (base *int64, unknown bool, err error) {
	var seen []ledgers.Trade
	for _, t := range trades {
		if at := tradeDay(t); at.Before(day) || (at.Equal(day) && t.Side == "buy") {
			seen = append(seen, t)
		}
	}
	book, err := ledgers.Build(seen, splits)
	var broken *ledgers.PositionError
	switch {
	case errors.As(err, &broken):
		return nil, true, nil
	case err != nil:
		return nil, false, err
	case book.Position == nil:
		return new(int64), false, nil
	}
	held := shares(book.Position.Quantity, splits, day)
	return &held, false, nil
}

// soldSince is the shares sold on or after day, in the share basis of day.
func soldSince(trades []ledgers.Trade, splits []basis.Split, day time.Time) int64 {
	total := indicators.Zero
	for _, t := range trades {
		at := tradeDay(t)
		if t.Side != "sell" || t.VoidedAt != nil || at.Before(day) {
			continue
		}
		moved := indicators.Div(indicators.Mul(t.Quantity, basis.FactorAfter(splits, at)),
			basis.FactorAfter(splits, day))
		total = indicators.Add(total, moved)
	}
	return total.Truncate(0).IntPart()
}

func barOn(bars []indicators.Bar, day time.Time) *indicators.Bar {
	for i := range bars {
		if bars[i].Date.Equal(day) {
			return &bars[i]
		}
	}
	return nil
}

func (r *reviewer) run() error {
	ticker := r.plan.Ticker
	// The bars are in the basis after the last split known at the cutoff; the plan's levels are in the basis of the
	// day reviewed (a split converts them on its day), so a catch-up moves bars and cost back to that day's basis.
	bars, err := repository.Bars(r.conn, ticker, r.asOf.Session, r.asOf.Cutoff, reviewBars)
	if err != nil {
		return err
	}
	earnings, err := repository.LatestEarnings(r.conn, ticker, r.asOf.Cutoff)
	if err != nil {
		return err
	}
	splits, err := splitsOf(r.conn, ticker, r.asOf.Cutoff)
	if err != nil {
		return err
	}
	rows, err := repository.Trades(r.conn, ticker)
	if err != nil {
		return err
	}
	trades := execTrades(rows)
	if r.params, err = SignalParams(r.asOf.Config); err != nil {
		return err
	}
	anchor := startAnchor(r.plan)
	var pending []basis.Split
	for _, split := range splits {
		if !split.Day.Before(anchor) {
			pending = append(pending, split)
		}
	}
	splitUpTo := func(day time.Time) error {
		for len(pending) > 0 && !pending[0].Day.After(day) {
			split := pending[0]
			pending = pending[1:]
			if err := r.applySplit(split); err != nil {
				return err
			}
		}
		return nil
	}
	for _, day := range calendar.TradingDaysBetween(anchor, r.asOf.Session) {
		if err := splitUpTo(day); err != nil {
			return err
		}
		dayBars := barsAsOf(bars, splits, day)
		cost, quantity, err := holdingOn(trades, splits, day) // the holding at that day's close, not today's
		if err != nil {
			return err
		}
		bar := barOn(dayBars, day)
		if r.plan.Kind == "adopted" && r.plan.Stop == nil && bar != nil {
			if err := r.fillAdoptedLevels(day, dayBars, basis.PriceAsOf(cost, splits, day)); err != nil {
				return err
			}
		}
		if r.plan.Status == "pending" {
			day0 := ohlc(bar)
			if day0 != nil { // the day's bar is handed over as read: its close compares as the stored float
				stored := indicators.Float(bar.Close)
				day0.FloatClose = &stored
			}
			if hit := planrules.PendingCheck(execPlan(r.plan), day0, execEarnings(earnings), day); hit != nil {
				if err := r.emit(day, hit.Event, hit.Reason, nil, nil); err != nil {
					return err
				}
				return r.update(map[string]any{"status": hit.Event, "ended_session": day, "end_reason": hit.Reason,
					"reviewed_through": day}) // final
			}
			if bar != nil { // without the bar nothing advances: a close below the stop can still be found later
				if err := r.update(map[string]any{"reviewed_through": day}); err != nil {
					return err
				}
			}
			continue
		}
		if bar == nil {
			if day.Equal(r.asOf.Session) {
				r.unchecked = append(r.unchecked, r.plan.Ticker)
			}
			continue
		}
		base, unknown, err := trancheBase(trades, splits, day)
		if err != nil {
			return err
		}
		in := planrules.HoldingInput{Session: day, Bar: ohlc(bar), AvgCost: basis.PriceAsOf(cost, splits, day),
			Quantity: shares(quantity, splits, day), BaseQuantity: base, BaseUnknown: unknown,
			SoldSince: soldSince(trades, splits, day)}
		if err := r.holdingDay(in, dayBars); err != nil {
			return err
		}
	}
	return splitUpTo(r.asOf.Session) // a split after the last bar, within the session
}

// swingLowAfterTarget3 is the latest swing low confirmed after the day the plan reached its third target; nil before
// stage 3 or when none has been confirmed since.
func (r *reviewer) swingLowAfterTarget3(history []indicators.Bar) (*decimal.Decimal, error) {
	if r.plan.Stage < 3 {
		return nil, nil
	}
	events, err := repository.Events(r.conn, r.plan.ID)
	if err != nil {
		return nil, err
	}
	var reached *time.Time
	for _, e := range events {
		if e.Event == "target3_hit" && (reached == nil || e.Session.After(*reached)) {
			day := e.Session
			reached = &day
		}
	}
	return swings.LowSince(history, reached, r.params.SwingK), nil
}

func (r *reviewer) holdingDay(in planrules.HoldingInput, bars []indicators.Bar) error {
	day := in.Session
	history := indicators.UpTo(bars, day)
	// the trend break's no-repeat counts only from the buy on: a break before it does not swallow the holding's first
	found := map[string]signals.Signal{}
	for _, signal := range signals.On(history, r.params, r.plan.StartSession) {
		found[signal.Kind] = signal
	}
	if signal, ok := found["trend_break"]; ok {
		reason := checkup.SignalReason(signal)
		in.TrendBreak = &reason
	}
	var err error
	if in.SwingLow, err = r.swingLowAfterTarget3(history); err != nil {
		return err
	}
	in.Plan, in.ATR = execPlan(r.plan), indicators.ATR14(history)
	result := planrules.HoldingCheck(in)
	if result.TrancheUnknown {
		// the ledger does not add up: the tranche is left empty and the result says so, once
		if !slices.Contains(r.unchecked, r.plan.Ticker) {
			r.unchecked = append(r.unchecked, r.plan.Ticker)
		}
	}
	fields := map[string]any{"reviewed_through": day, "stop": result.Stop, "stage": result.Stage,
		"tranche_shares": result.TrancheShares, "sell_instruction": result.SellInstruction,
		"sell_quantity": result.SellQuantity}
	if r.plan.RotationID != nil && (result.SellInstruction == nil || *result.SellInstruction != "rotation") {
		fields["rotation_id"] = nil // the table pairs a rotation instruction with its record and quantity
	}
	events := result.Events
	stopHit := false
	for _, e := range events {
		switch e.Event {
		case "stop_hit":
			fields["stop_hit_session"], stopHit = day, true
		case "target_hit":
			fields["target_hit_session"] = day
		}
	}
	if err := r.update(fields); err != nil {
		return err
	}
	if signal, ok := found["weakening"]; ok && !stopHit {
		events = append(events, planrules.Event{Event: "weakening", Reason: checkup.SignalReason(signal)})
	}
	for _, e := range events {
		if err := r.emit(day, e.Event, e.Reason, plainValues(e.Before), plainValues(e.After)); err != nil {
			return err
		}
	}
	return nil
}

func (r *reviewer) applySplit(split basis.Split) error {
	before, after := splitValues(planrules.SplitAdjust(execPlan(r.plan), split.Factor))
	if len(before) == 0 {
		return nil
	}
	reason := fmt.Sprintf("拆股 %s，价位、ATR 与股数按比例调整", indicators.Text(split.Factor))
	if err := r.emit(split.Day, "split_adjusted", reason, before, after); err != nil {
		return err
	}
	fields := map[string]any{}
	for key, value := range after {
		if d, ok := value.(decimal.Decimal); ok && (key == "shares" || key == "tranche_shares") {
			value = d.Round(0).IntPart() // the integer columns round half away from zero, as the database does
		}
		fields[key] = value
	}
	return r.update(fields)
}

// fillAdoptedLevels fills a recorded position that has no levels yet, once the bars up to this day give an ATR: the
// stop 2 ATR under the latest close, the entry band and three targets. The targets are not recomputed later.
func (r *reviewer) fillAdoptedLevels(day time.Time, bars []indicators.Bar, cost decimal.Decimal) error {
	history := indicators.UpTo(bars, day)
	atr := indicators.ATR14(history)
	if atr == nil || atr.Sign() <= 0 {
		return nil // not enough history: the next day tries again
	}
	close := history[len(history)-1].Close
	levels := planrules.RuleLevels(close, *atr)
	if cost.Sign() <= 0 {
		cost = close
	}
	var keys []targets.Level
	for _, level := range checkup.Run(history, r.params).Levels {
		keys = append(keys, targets.Level{Price: level.Price.D(), Kind: level.Kind})
	}
	adopted := targets.AdoptedTargets(cost, close, levels.Stop, *atr, keys, checkup.LevelText)
	// the table wants the entry band under the first target, which a cost far below the close can press down to it
	entryHigh := decimal.Min(levels.EntryHigh, basis.Cent(indicators.Sub(adopted.Target1, decimal.New(1, -2))))
	entryLow := decimal.Min(levels.EntryLow, entryHigh)
	reason := fmt.Sprintf("补录价位：最新收盘 %s，止损 %s（2 倍 ATR %s）", indicators.PriceText(&close),
		indicators.PriceText(&levels.Stop), indicators.PriceText(atr))
	after := map[string]any{"entry_low": entryLow, "entry_high": entryHigh, "stop": levels.Stop, "atr": *atr,
		"target1": adopted.Target1, "target2": adopted.Target2, "target3": adopted.Target3,
		"target_sources": adopted.TargetSources}
	if err := r.emit(day, "stop_set", reason, nil, after); err != nil {
		return err
	}
	return r.update(after)
}
