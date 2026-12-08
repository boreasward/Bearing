package plan

import (
	"fmt"
	"math/big"
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/targets"
)

// Active and Ended are the two groups of plan statuses.
var (
	Active = []string{"pending", "open"}
	Ended  = []string{"closed", "expired", "invalidated", "replaced", "cancelled"}
)

// IsEnded reports whether status is one of Ended.
func IsEnded(status string) bool {
	for _, ended := range Ended {
		if status == ended {
			return true
		}
	}
	return false
}

// The fixed texts of 「下一个交易日的操作」 (spec §7.4).
const (
	textStopHitUnresolved = "止损已触及，未见卖出记录"
	textSellNextOpen      = "下次开盘卖出"
	textUnchecked         = "缺日线，无法检查止损"
	textStopOrder         = "未确认止损单"
	textHold              = "继续持有"
)

var sellReason = map[string]string{"thesis_broken": "论点失效", "trend_broken": "趋势破坏"}

var stopBelowSwingATR = basis.MustParse("0.25") // stage 3: the stop moves 0.25 ATR below the latest confirmed swing low

// Plan holds the columns of a plan the pure functions read. nil means the column is NULL.
type Plan struct {
	Kind               string // "planned" or "adopted"
	EntryLow           *decimal.Decimal
	EntryHigh          *decimal.Decimal
	Stop               *decimal.Decimal
	InitialStop        *decimal.Decimal
	Target1            *decimal.Decimal
	Target2            *decimal.Decimal
	Target3            *decimal.Decimal
	ATR                *decimal.Decimal
	ConfirmedStopOrder *decimal.Decimal
	Shares             *int64
	Stage              int
	TrancheShares      *int64
	SellInstruction    *string
	SellQuantity       *decimal.Decimal
	StartSession       time.Time
	StopHitSession     *time.Time
	StopQuantityStale  bool
	ValidFrom          time.Time
	ValidUntil         time.Time
}

// Bar is a daily bar with Decimal prices.
type Bar struct {
	Open  decimal.Decimal
	High  decimal.Decimal
	Low   decimal.Decimal
	Close decimal.Decimal
	// FloatClose is the stored float of the close, set where Python hands pending_check the bar as read: comparing a
	// float with a Decimal is exact there (31.2 is below 31.20). Nil: the close is already a Decimal.
	FloatClose *float64
}

func priceText(p *decimal.Decimal) string {
	if p == nil {
		return "—"
	}
	return basis.PriceText(*p)
}

func (b Bar) closeBelow(level decimal.Decimal) bool {
	if b.FloatClose != nil {
		return new(big.Rat).SetFloat64(*b.FloatClose).Cmp(level.Rat()) < 0
	}
	return b.Close.Cmp(level) < 0
}

// Hit is the outcome of the daily review of a pending plan.
type Hit struct {
	Event  string // "invalidated" or "expired"
	Reason string
}

// PendingCheck is the daily review of a pending plan (spec §6.3), first hit wins: close below the stop (skipped when the
// day's bar is missing), earnings entering the validity window, expiry at ValidUntil. nil: nothing happens.
func PendingCheck(p Plan, bar *Bar, earnings *Earnings, session time.Time) *Hit {
	if bar != nil && p.Stop != nil && bar.closeBelow(*p.Stop) {
		return &Hit{"invalidated", fmt.Sprintf("收盘 %s 跌破止损 %s，未买入", basis.PriceText(bar.Close), priceText(p.Stop))}
	}
	invalid, _ := EarningsFlags(earnings, session, p.ValidFrom, p.ValidUntil)
	if len(invalid) > 0 {
		return &Hit{"invalidated", "财报进入有效期"}
	}
	if !basis.DayBefore(session, p.ValidUntil) {
		return &Hit{"expired", fmt.Sprintf("%d 个交易日未买入", len(calendar.TradingDaysBetween(p.ValidFrom, p.ValidUntil)))}
	}
	return nil
}

// Event is one thing the holding check saw; Before and After hold the changed fields.
type Event struct {
	Event  string
	Reason string
	Before map[string]any
	After  map[string]any
}

// HoldingInput is one trading day of an open plan. Plan carries the stop in effect today.
type HoldingInput struct {
	Plan       Plan
	Bar        *Bar // nil: the day's bar is missing
	Session    time.Time
	AvgCost    decimal.Decimal
	Quantity   int64   // held at today's close; it caps the sale
	TrendBreak *string // today's trend-break reason
	SwingLow   *decimal.Decimal
	ATR        *decimal.Decimal
	// BaseQuantity is the holding at today's open, the base of the tranche on the first target day; nil with
	// BaseUnknown false means "the same as Quantity". BaseUnknown means the records do not add up: the tranche stays
	// empty and no sale is added until a later day can set it.
	BaseQuantity *int64
	BaseUnknown  bool
	// SoldSince is the shares already sold with a New York trade date on or after today; it offsets the tranches due.
	SoldSince int64
}

// Holding is what a day changed.
type Holding struct {
	Events          []Event
	Stop            *decimal.Decimal
	Stage           int
	TrancheShares   *int64
	SellInstruction *string
	// SellQuantity is either the plan's column value passed through, or the whole number of shares computed today.
	SellQuantity   *decimal.Decimal
	Unchecked      bool
	TrancheUnknown bool
}

func text(s string) *string { return &s }

func optionalDec(p *decimal.Decimal) any {
	if p == nil {
		return nil
	}
	return basis.D(*p)
}

// HoldingCheck is one trading day of the staged exits (v3.5 spec §5.5). The order on one bar is the conservative one:
// 1. stop, 2. trend break, 3. targets, 4. raise the stop (effective from the next session), 5. on the entry day no
// target is recognised and the stop is judged on the close only. A missing bar marks the plan unchecked and changes
// nothing.
func HoldingCheck(in HoldingInput) Holding {
	p := in.Plan
	out := Holding{
		Events: []Event{}, Stop: p.Stop, Stage: p.Stage, TrancheShares: p.TrancheShares,
		SellInstruction: p.SellInstruction, SellQuantity: p.SellQuantity,
	}
	if in.Bar == nil {
		out.Unchecked = true
		return out
	}
	bar := *in.Bar
	entryDay := !basis.DayBefore(in.Session, p.StartSession) && !basis.DayBefore(p.StartSession, in.Session)
	instruction := func() string {
		if out.SellInstruction == nil {
			return ""
		}
		return *out.SellInstruction
	}
	protected := instruction() == "thesis_broken" || instruction() == "trend_broken"

	// 1. the stop: on the entry day only the close counts (the low may have come before the buy)
	if out.Stop != nil {
		var hit bool
		var how string
		if entryDay {
			hit = bar.Close.Cmp(*out.Stop) < 0
			how = fmt.Sprintf("收盘 %s 跌破止损 %s", basis.PriceText(bar.Close), priceText(out.Stop))
		} else {
			hit = bar.Low.Cmp(*out.Stop) <= 0
			how = fmt.Sprintf("最低 %s 触及止损 %s", basis.PriceText(bar.Low), priceText(out.Stop))
		}
		if hit {
			out.Events = append(out.Events, Event{"stop_hit", how, map[string]any{}, map[string]any{}})
			return out
		}
	}
	// 2. trend break: sell everything left, no target sale on that day
	brokenToday := in.TrendBreak != nil
	if brokenToday && instruction() != "thesis_broken" && instruction() != "trend_broken" {
		replaced := map[string]any{}
		if instruction() == "target" {
			var shares int64
			if out.SellQuantity != nil {
				shares = out.SellQuantity.IntPart()
			}
			replaced = map[string]any{"sell_instruction": "target", "sell_quantity": shares}
		}
		out.SellInstruction, out.SellQuantity = text("trend_broken"), nil
		out.Events = append(out.Events, Event{"sell_instruction", *in.TrendBreak, replaced,
			map[string]any{"sell_instruction": "trend_broken"}})
	}
	// 3. targets (not on the entry day)
	if !brokenToday && !entryDay {
		pool := max(in.SoldSince, 0) // shares already sold offset the first tranche, then the second
		for i, target := range []struct {
			level *decimal.Decimal
			event string
		}{{p.Target1, "target_hit"}, {p.Target2, "target2_hit"}, {p.Target3, "target3_hit"}} {
			number := i + 1
			if out.Stage >= number || target.level == nil || bar.High.Cmp(*target.level) < 0 {
				continue
			}
			out.Stage = number
			var sold int64
			if number <= 2 {
				if out.TrancheShares == nil {
					switch {
					case in.BaseUnknown:
						out.TrancheUnknown = true // the holding cannot be computed: set it on a later day
					case in.BaseQuantity != nil:
						shares := targets.TrancheShares(*in.BaseQuantity)
						out.TrancheShares = &shares
					default:
						shares := targets.TrancheShares(in.Quantity)
						out.TrancheShares = &shares
					}
				}
				if out.TrancheShares != nil && !protected {
					offset := min(pool, *out.TrancheShares)
					pool -= offset
					due := *out.TrancheShares - offset
					var current int64
					if instruction() == "target" && out.SellQuantity != nil {
						current = out.SellQuantity.IntPart()
					}
					total := min(in.Quantity-1, current+due) // no more than held, and never the last share
					if due > 0 && total > current {
						sold = total - current
						quantity := basis.FromInt(total)
						out.SellInstruction, out.SellQuantity = text("target"), &quantity
					}
				}
			}
			out.Events = append(out.Events, Event{
				target.event,
				fmt.Sprintf("最高 %s 触及第 %d 目标位 %s", basis.PriceText(bar.High), number, priceText(target.level)),
				map[string]any{"stage": out.Stage - 1},
				map[string]any{"stage": out.Stage, "sell_shares": sold},
			})
		}
	}
	// 4. raise the stop: only upwards and never above the close. The steps accumulate (cost / first target / second
	// target and below the swing low); the highest one under the close wins, so a lower step is not lost when the highest
	// is above the close.
	var steps []*decimal.Decimal
	if out.Stage >= 1 {
		cost := in.AvgCost
		steps = append(steps, &cost)
	}
	if out.Stage >= 2 {
		steps = append(steps, p.Target1)
	}
	if out.Stage >= 3 {
		steps = append(steps, p.Target2)
		if in.SwingLow != nil && in.ATR != nil {
			below := basis.Sub(*in.SwingLow, basis.Mul(stopBelowSwingATR, *in.ATR))
			steps = append(steps, &below)
		}
	}
	var newStop *decimal.Decimal
	for _, step := range steps {
		if step == nil {
			continue
		}
		if rounded := basis.Cent(*step); rounded.Cmp(bar.Close) < 0 && (newStop == nil || rounded.Cmp(*newStop) > 0) {
			newStop = &rounded
		}
	}
	if newStop != nil && (out.Stop == nil || newStop.Cmp(*out.Stop) > 0) {
		out.Events = append(out.Events, Event{
			"stop_raised", fmt.Sprintf("止损 %s → %s", priceText(out.Stop), priceText(newStop)),
			map[string]any{"stop": optionalDec(out.Stop)}, map[string]any{"stop": basis.D(*newStop)},
		})
		out.Stop = newStop
	}
	return out
}

// Action is the next-session action of one open position; its JSON form is the one the pages read.
type Action struct {
	Kind         string     `json:"kind"`
	Text         string     `json:"text"`
	Stop         *basis.Dec `json:"stop"`
	Reason       *string    `json:"reason"`
	SellQuantity *basis.Dec `json:"sell_quantity,omitempty"`
}

func dec(p *decimal.Decimal) *basis.Dec {
	if p == nil {
		return nil
	}
	v := basis.D(*p)
	return &v
}

// NextAction is the first applicable rule of spec §7.4: unresolved stop hit, a full-sale instruction, a target tranche,
// a missing bar, then the stop-order rules. quantity is what is held (nil: no position).
func NextAction(p Plan, quantity *decimal.Decimal, unchecked bool) Action {
	if p.StopHitSession != nil && quantity != nil && quantity.Sign() > 0 {
		return Action{Kind: "stop_hit_unresolved", Text: textStopHitUnresolved, Stop: dec(p.Stop)}
	}
	if p.SellInstruction != nil {
		if reason, full := sellReason[*p.SellInstruction]; full {
			return Action{Kind: "sell_next_open", Text: textSellNextOpen, Reason: &reason}
		}
		if *p.SellInstruction == "target" {
			// the third target sells nothing: the text names the last target that did (1 or 2)
			shares := "None"
			if p.SellQuantity != nil {
				shares = basis.QuantityValue(*p.SellQuantity).String()
			}
			return Action{
				Kind: "target_sell", Text: fmt.Sprintf("下次开盘卖出 %s 股（第 %d 目标位）", shares, min(p.Stage, 2)),
				Reason: text("目标位"), SellQuantity: dec(p.SellQuantity),
			}
		}
	}
	if unchecked {
		return Action{Kind: "unchecked", Text: textUnchecked}
	}
	switch {
	case p.ConfirmedStopOrder == nil:
		return Action{Kind: "stop_order", Text: textStopOrder, Stop: dec(p.Stop)}
	case p.Stop != nil && p.ConfirmedStopOrder.Cmp(*p.Stop) < 0:
		return Action{
			Kind: "stop_order",
			Text: fmt.Sprintf("止损单需上调至 %s（当前挂单 %s）", priceText(p.Stop), priceText(p.ConfirmedStopOrder)),
			Stop: dec(p.Stop),
		}
	case p.StopQuantityStale && quantity != nil:
		return Action{
			Kind: "stop_order", Text: fmt.Sprintf("止损单数量需改为 %s 股", basis.QuantityValue(*quantity)), Stop: dec(p.Stop),
		}
	}
	return Action{Kind: "hold", Text: textHold, Stop: dec(p.Stop)}
}

// Outcome is the recorded outcome of a closed plan; its JSON form is what v3_plans.outcome stores.
type Outcome struct {
	RealizedPnl       basis.Dec  `json:"realized_pnl"`
	RealizedPct       *basis.Dec `json:"realized_pct"`
	RMultiple         *basis.Dec `json:"r_multiple"`
	RText             *string    `json:"r_text"`
	ExitReason        string     `json:"exit_reason"`
	StopDelaySessions *int       `json:"stop_delay_sessions"`
	EntryInZone       *bool      `json:"entry_in_zone"`
}

// CloseOutcome is spec §8.4: profit, risk multiple, exit reason, stop discipline and whether the first buy was inside
// the entry zone.
func CloseOutcome(p Plan, closed []account.Closed, trades []account.Trade, sessionsSinceStopHit *int) Outcome {
	quantity, cost, realized := basis.Zero(), basis.Zero(), basis.Zero()
	for _, lot := range closed {
		quantity = basis.Add(quantity, lot.Quantity)
		cost = basis.Add(cost, basis.Mul(lot.Quantity, lot.EntryCostPerShare))
		realized = basis.Add(realized, lot.RealizedPnl)
	}
	out := Outcome{RealizedPnl: basis.D(realized)}
	if p.Kind == "adopted" {
		out.RText = text("补录，不计")
	} else if !quantity.IsZero() && p.InitialStop != nil {
		riskPerShare := basis.Sub(basis.MustQuo(cost, quantity), *p.InitialStop)
		if !riskPerShare.IsZero() {
			r, _ := basis.QuoQuantize(basis.MustQuo(realized, quantity), riskPerShare, -2, basis.HalfUp) // the divisor is not zero
			out.RMultiple = &r
		}
	}
	instruction := ""
	if p.SellInstruction != nil {
		instruction = *p.SellInstruction
	}
	switch {
	case p.StopHitSession != nil:
		out.ExitReason = "trailing_stop"
		if p.Stage == 0 {
			out.ExitReason = "initial_stop"
		}
		out.StopDelaySessions = sessionsSinceStopHit
	case instruction == "max_hold" || instruction == "thesis_broken" || instruction == "trend_broken" || instruction == "rotation":
		out.ExitReason = instruction
	default:
		out.ExitReason = "manual"
	}
	if !cost.IsZero() {
		pct := basis.D(basis.MustQuo(realized, cost))
		out.RealizedPct = &pct
	}
	var buys []account.Trade
	for _, t := range trades {
		if t.Side == "buy" && t.VoidedAt == nil {
			buys = append(buys, t)
		}
	}
	sort.SliceStable(buys, func(i, j int) bool {
		if !buys[i].ExecutedAt.Equal(buys[j].ExecutedAt) {
			return buys[i].ExecutedAt.Before(buys[j].ExecutedAt)
		}
		return buys[i].ID < buys[j].ID
	})
	if len(buys) > 0 && p.EntryLow != nil && p.EntryHigh != nil {
		inZone := p.EntryLow.Cmp(buys[0].Price) <= 0 && buys[0].Price.Cmp(*p.EntryHigh) <= 0
		out.EntryInZone = &inZone
	}
	return out
}

// SplitAdjust is the change of a plan's levels for a split (spec §7.1): prices / factor rounded to cents, ATR / factor,
// share counts × factor. It returns the values before and after, only for the adjusted columns.
func SplitAdjust(p Plan, factor decimal.Decimal) (before, after map[string]basis.Dec) {
	before, after = map[string]basis.Dec{}, map[string]basis.Dec{}
	set := func(key string, old, changed decimal.Decimal) {
		before[key], after[key] = basis.D(old), basis.D(changed)
	}
	for key, value := range map[string]*decimal.Decimal{
		"entry_low": p.EntryLow, "entry_high": p.EntryHigh, "stop": p.Stop, "target1": p.Target1, "target2": p.Target2,
		"target3": p.Target3, "initial_stop": p.InitialStop, "confirmed_stop_order": p.ConfirmedStopOrder,
	} {
		if value != nil {
			set(key, *value, basis.Cent(basis.MustQuo(*value, factor)))
		}
	}
	if p.ATR != nil {
		set("atr", *p.ATR, basis.MustQuo(*p.ATR, factor))
	}
	if p.SellQuantity != nil {
		set("sell_quantity", *p.SellQuantity, basis.Mul(*p.SellQuantity, factor))
	}
	for key, value := range map[string]*int64{"shares": p.Shares, "tranche_shares": p.TrancheShares} {
		if value != nil {
			set(key, basis.FromInt(*value), basis.Mul(basis.FromInt(*value), factor))
		}
	}
	return before, after
}

// HeldSessions counts the trading sessions strictly after the start session through session.
func HeldSessions(startSession, session time.Time) int {
	return len(calendar.TradingDaysBetween(calendar.Day(startSession).AddDate(0, 0, 1), session))
}

// Deviations is one sentence per recorded-trade deviation from the plan (spec §6.5).
func Deviations(p Plan, price, quantity decimal.Decimal) []string {
	out := []string{}
	if p.EntryLow != nil && p.EntryHigh != nil && !(p.EntryLow.Cmp(price) <= 0 && price.Cmp(*p.EntryHigh) <= 0) {
		out = append(out, fmt.Sprintf("成交价 %s 不在入场区间 %s–%s",
			basis.PyString(price), basis.PyString(*p.EntryLow), basis.PyString(*p.EntryHigh)))
	}
	if p.Shares != nil && quantity.Cmp(basis.FromInt(*p.Shares)) > 0 {
		out = append(out, fmt.Sprintf("买入 %s 股，多于计划的 %d 股", basis.PyString(quantity), *p.Shares))
	}
	return out
}
