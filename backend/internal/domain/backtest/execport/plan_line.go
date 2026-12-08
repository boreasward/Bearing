package execport

// execution/plan_line.py: the pending review, the staged-exit holding check, the next-session action and the split
// adjustment. close_outcome and deviations are not here: neither the facts job nor the backtest calls them.

import (
	"fmt"
	"math/big"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

var stopBelowSwingATR = decimal.New(25, -2) // stage 3: the stop trails 0.25 ATR below the latest swing low

var sellReasonText = map[string]string{"thesis_broken": "论点失效", "trend_broken": "趋势破坏"}

// Plan are the columns of a stored plan these functions read. A nil pointer is SQL NULL.
type Plan struct {
	EntryLow           *decimal.Decimal
	EntryHigh          *decimal.Decimal
	Stop               *decimal.Decimal
	Target1            *decimal.Decimal
	Target2            *decimal.Decimal
	Target3            *decimal.Decimal
	InitialStop        *decimal.Decimal
	ATR                *decimal.Decimal
	ConfirmedStopOrder *decimal.Decimal
	Shares             *int
	SellQuantity       *decimal.Decimal
	TrancheShares      *int
	Stage              int
	SellInstruction    *string
	ValidFrom          time.Time
	ValidUntil         time.Time
	StartSession       *time.Time
	StopHitSession     *time.Time
	StopQuantityStale  bool
}

// Event is one plan event. Before and After hold ints, strings, decimals or nil.
type Event struct {
	Event  string
	Reason string
	Before map[string]any
	After  map[string]any
}

func newEvent(name, reason string) Event {
	return Event{Event: name, Reason: reason, Before: map[string]any{}, After: map[string]any{}}
}

// optional is the value for an event's before/after: nil, not a typed nil pointer.
func optional(d *decimal.Decimal) any {
	if d == nil {
		return nil
	}
	return *d
}

func priceText(d decimal.Decimal) string { return indicators.PriceText(&d) }

// belowExactly reports whether the float a bar price was read from is below the level, compared exactly as Python
// compares a float with a Decimal.
func belowExactly(price, level decimal.Decimal) bool {
	return new(big.Rat).SetFloat64(indicators.Float(price)).Cmp(level.Rat()) < 0
}

// PendingCheck is the daily review of a pending plan, first hit wins: 1. close below stop (skipped without the day's
// bar), 2. earnings entering the validity window, 3. expiry. The bar's prices are the stored floats.
func PendingCheck(plan Plan, bar *indicators.Bar, earnings *Earnings, session time.Time) *Event {
	hit := func(name, reason string) *Event { e := newEvent(name, reason); return &e }
	if bar != nil && plan.Stop != nil && belowExactly(bar.Close, *plan.Stop) {
		return hit("invalidated", fmt.Sprintf("收盘 %s 跌破止损 %s，未买入", priceText(bar.Close), priceText(*plan.Stop)))
	}
	if invalid, _ := EarningsFlags(earnings, session, plan.ValidFrom, plan.ValidUntil); len(invalid) > 0 {
		return hit("invalidated", "财报进入有效期")
	}
	if !session.Before(plan.ValidUntil) {
		sessions := len(calendar.TradingDaysBetween(plan.ValidFrom, plan.ValidUntil))
		return hit("expired", fmt.Sprintf("%d 个交易日未买入", sessions))
	}
	return nil
}

// Base is the holding at the open of the day, the base of the tranche on the first target day. A nil *Base means "the
// same as is held" (the day-by-day simulation has no ledger); Unknown means the records do not add up.
type Base struct {
	Shares  int
	Unknown bool
}

// HoldingInput are holding_check's keyword arguments. Bar is nil when the day's bar is missing.
type HoldingInput struct {
	Plan       Plan
	Bar        *indicators.Bar
	Session    time.Time
	AvgCost    decimal.Decimal
	Quantity   int
	TrendBreak *string
	SwingLow   *decimal.Decimal
	ATR        *decimal.Decimal
	Base       *Base
	SoldSince  int
}

// Holding is the result of one day of the staged exits.
type Holding struct {
	Events          []Event
	Stop            *decimal.Decimal
	Stage           int
	TrancheShares   *int
	SellInstruction *string
	SellQuantity    *decimal.Decimal
	Unchecked       bool
	TrancheUnknown  bool
}

func is(s *string, values ...string) bool {
	for _, v := range values {
		if s != nil && *s == v {
			return true
		}
	}
	return false
}

// HoldingCheck walks one trading day. The incoming plan carries the stop in effect today (set at yesterday's close);
// a raised stop applies from the next session. The order on one bar is the conservative one: 1. stop, 2. trend break,
// 3. targets, 4. raise the stop; on the entry day no target is recognised and the stop is judged on the close only.
func HoldingCheck(in HoldingInput) Holding {
	plan, bar := in.Plan, in.Bar
	out := Holding{Events: []Event{}, Stop: plan.Stop, Stage: plan.Stage, TrancheShares: plan.TrancheShares,
		SellInstruction: plan.SellInstruction, SellQuantity: plan.SellQuantity}
	if bar == nil {
		out.Unchecked = true
		return out
	}
	entryDay := plan.StartSession != nil && in.Session.Equal(*plan.StartSession)
	protected := is(plan.SellInstruction, "thesis_broken", "trend_broken")

	// 1. The stop: on the entry day only the close counts (the low may predate the buy); no targets on the way out.
	if out.Stop != nil {
		var hit bool
		var how string
		if entryDay {
			hit = bar.Close.LessThan(*out.Stop)
			how = fmt.Sprintf("收盘 %s 跌破止损 %s", priceText(bar.Close), priceText(*out.Stop))
		} else {
			hit = bar.Low.LessThanOrEqual(*out.Stop)
			how = fmt.Sprintf("最低 %s 触及止损 %s", priceText(bar.Low), priceText(*out.Stop))
		}
		if hit {
			out.Events = append(out.Events, newEvent("stop_hit", how))
			return out
		}
	}
	// 2. Trend break: sell all that is left; no target sale on this day.
	trendBroken := in.TrendBreak != nil
	if trendBroken && !is(out.SellInstruction, "thesis_broken", "trend_broken") {
		e := newEvent("sell_instruction", *in.TrendBreak)
		if is(out.SellInstruction, "target") { // the replaced target sale stays in the event
			shares := 0
			if out.SellQuantity != nil {
				shares = int(out.SellQuantity.IntPart())
			}
			e.Before = map[string]any{"sell_instruction": "target", "sell_quantity": shares}
		}
		instruction := "trend_broken"
		out.SellInstruction, out.SellQuantity = &instruction, nil
		e.After = map[string]any{"sell_instruction": instruction}
		out.Events = append(out.Events, e)
	}
	// 3. Targets (not on the entry day).
	if !trendBroken && !entryDay {
		pool := max(in.SoldSince, 0) // shares already sold offset the first tranche, then the second
		targets := []struct {
			level *decimal.Decimal
			event string
		}{{plan.Target1, "target_hit"}, {plan.Target2, "target2_hit"}, {plan.Target3, "target3_hit"}}
		for i, target := range targets {
			number := i + 1
			if out.Stage >= number || target.level == nil || bar.High.LessThan(*target.level) {
				continue
			}
			out.Stage = number
			sold := 0
			if number <= 2 {
				if out.TrancheShares == nil {
					switch {
					case in.Base == nil:
						tranche := TrancheShares(in.Quantity)
						out.TrancheShares = &tranche
					case in.Base.Unknown:
						out.TrancheUnknown = true // left empty; a later day that adds up sets it
					default:
						tranche := TrancheShares(in.Base.Shares)
						out.TrancheShares = &tranche
					}
				}
				if out.TrancheShares != nil && !protected {
					offset := min(pool, *out.TrancheShares)
					pool -= offset
					due := *out.TrancheShares - offset
					current := 0
					if is(out.SellInstruction, "target") && out.SellQuantity != nil {
						current = int(out.SellQuantity.IntPart())
					}
					total := min(in.Quantity-1, current+due) // never more than is held, never the last share
					if due > 0 && total > current {
						sold = total - current
						instruction, quantity := "target", indicators.Int(int64(total))
						out.SellInstruction, out.SellQuantity = &instruction, &quantity
					}
				}
			}
			e := newEvent(target.event, fmt.Sprintf("最高 %s 触及第 %d 目标位 %s", priceText(bar.High), number, priceText(*target.level)))
			e.Before = map[string]any{"stage": out.Stage - 1}
			e.After = map[string]any{"stage": out.Stage, "sell_shares": sold}
			out.Events = append(out.Events, e)
		}
	}
	// 4. Raise the stop: only up, never above the close; a stop raised today applies from the next session. The steps
	// accumulate (cost / target 1 / target 2 and below the swing low) and the highest one under the close is taken.
	var steps []*decimal.Decimal
	if out.Stage >= 1 {
		steps = append(steps, &in.AvgCost)
	}
	if out.Stage >= 2 {
		steps = append(steps, plan.Target1)
	}
	if out.Stage >= 3 {
		steps = append(steps, plan.Target2)
		if in.SwingLow != nil && in.ATR != nil {
			trail := indicators.Sub(*in.SwingLow, indicators.Mul(stopBelowSwingATR, *in.ATR))
			steps = append(steps, &trail)
		}
	}
	var newStop *decimal.Decimal
	for _, step := range steps {
		if step == nil {
			continue
		}
		if c := Cent(*step); c.LessThan(bar.Close) && (newStop == nil || c.GreaterThan(*newStop)) {
			newStop = &c
		}
	}
	if newStop != nil && (out.Stop == nil || newStop.GreaterThan(*out.Stop)) {
		e := newEvent("stop_raised", fmt.Sprintf("止损 %s → %s", indicators.PriceText(out.Stop), priceText(*newStop)))
		e.Before = map[string]any{"stop": optional(out.Stop)}
		e.After = map[string]any{"stop": *newStop}
		out.Events = append(out.Events, e)
		out.Stop = newStop
	}
	return out
}

// Action is the next-session action of one open position. SellQuantity is set only for a target sale.
type Action struct {
	Kind         string
	Text         string
	Stop         *decimal.Decimal
	Reason       *string
	SellQuantity *decimal.Decimal
}

// NextAction is the first applicable rule: unresolved stop hit, a full-sale instruction, a target tranche, a missing
// bar, then the stop-order rules. position is nil without a holding.
func NextAction(plan Plan, position *Position, unchecked bool) Action {
	if plan.StopHitSession != nil && position != nil && position.Quantity.Sign() > 0 {
		return Action{Kind: "stop_hit_unresolved", Text: "止损已触及，未见卖出记录", Stop: plan.Stop}
	}
	if is(plan.SellInstruction, "thesis_broken", "trend_broken") {
		reason := sellReasonText[*plan.SellInstruction]
		return Action{Kind: "sell_next_open", Text: "下次开盘卖出", Reason: &reason}
	}
	if is(plan.SellInstruction, "target") && plan.SellQuantity != nil {
		// The third target sells nothing, so the text names the last target that did (1 or 2).
		reason := "目标位"
		return Action{Kind: "target_sell",
			Text:   fmt.Sprintf("下次开盘卖出 %s 股（第 %d 目标位）", plan.SellQuantity.String(), min(plan.Stage, 2)),
			Reason: &reason, SellQuantity: plan.SellQuantity}
	}
	if unchecked {
		return Action{Kind: "unchecked", Text: "缺日线，无法检查止损"}
	}
	order := Action{Kind: "stop_order", Stop: plan.Stop}
	switch confirmed := plan.ConfirmedStopOrder; {
	case confirmed == nil:
		order.Text = "未确认止损单"
	case plan.Stop != nil && confirmed.LessThan(*plan.Stop):
		order.Text = fmt.Sprintf("止损单需上调至 %s（当前挂单 %s）", priceText(*plan.Stop), priceText(*confirmed))
	case plan.StopQuantityStale && position != nil:
		order.Text = fmt.Sprintf("止损单数量需改为 %s 股", position.Quantity.String())
	default:
		return Action{Kind: "hold", Text: "继续持有", Stop: plan.Stop}
	}
	return order
}

// SplitAdjust adjusts a plan's levels for a split: prices / factor to the cent, ATR / factor, shares × factor. It
// returns (before, after) with only the adjusted columns; the plan is not changed.
func SplitAdjust(plan Plan, factor decimal.Decimal) (before, after map[string]any) {
	before, after = map[string]any{}, map[string]any{}
	set := func(key string, old, new any) { before[key], after[key] = old, new }
	for key, value := range map[string]*decimal.Decimal{
		"entry_low": plan.EntryLow, "entry_high": plan.EntryHigh, "stop": plan.Stop, "target1": plan.Target1,
		"target2": plan.Target2, "target3": plan.Target3, "initial_stop": plan.InitialStop,
		"confirmed_stop_order": plan.ConfirmedStopOrder,
	} {
		if value != nil {
			set(key, *value, Cent(indicators.Div(*value, factor)))
		}
	}
	if plan.ATR != nil {
		set("atr", *plan.ATR, indicators.Div(*plan.ATR, factor))
	}
	if plan.SellQuantity != nil {
		set("sell_quantity", *plan.SellQuantity, indicators.Mul(*plan.SellQuantity, factor))
	}
	for key, value := range map[string]*int{"shares": plan.Shares, "tranche_shares": plan.TrancheShares} {
		if value != nil {
			set(key, *value, indicators.Mul(indicators.Int(int64(*value)), factor))
		}
	}
	return before, after
}

// HeldSessions counts the sessions strictly after the start session through session.
func HeldSessions(start, session time.Time) int {
	return len(calendar.TradingDaysBetween(start.AddDate(0, 0, 1), session))
}
