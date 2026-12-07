package execport

// execution/retrospect.py, hypothetical() only: 「如果照做会怎样」, which the backtest walks every signal plan through.

import (
	"slices"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// nominalShares shows the thirds of a plan that has no share count.
const nominalShares = 3

var targetSellReason = map[string]string{"target_hit": "target1", "target2_hit": "target2", "target3_hit": "target3"}

// SimPlan are the columns of the plan the simulation reads.
type SimPlan struct {
	Session     time.Time
	ValidUntil  time.Time
	EntryLow    decimal.Decimal
	EntryHigh   decimal.Decimal
	Stop        *decimal.Decimal
	InitialStop decimal.Decimal
	Target1     *decimal.Decimal
	Target2     *decimal.Decimal
	Target3     *decimal.Decimal
	Shares      *int
}

// Reading is the check-up of one day of the simulation.
type Reading struct {
	TrendBreak *string
	SwingLow   *decimal.Decimal
	ATR        *decimal.Decimal
}

// Context gives the readings of the last bar of history. since is the day the third target was reached (nil before),
// start the fill day: the trend break's "not repeated" rule only counts back to it.
type Context func(history []indicators.Bar, since *time.Time, start time.Time) Reading

// SimInput are hypothetical()'s keyword arguments.
type SimInput struct {
	Plan        SimPlan
	Bars        []indicators.Bar
	Context     Context
	MaxSessions *int // held this many sessions and still on: the rest is sold at that close, reason cap
	ZoneFill    bool // the backtest: only a day inside the entry zone fills, at the open clamped into the zone
}

// Sell is one sale; Reason is nil for the mark of an unfinished trade's rest.
type Sell struct {
	Session time.Time
	Price   decimal.Decimal
	Shares  int
	Reason  *string
}

// Simulation is hypothetical()'s result. VoidSession is the day the close broke the stop before any fill.
type Simulation struct {
	Status       string // not_filled / exited / unfinished
	Reason       *string
	FillSession  *time.Time
	FillPrice    *decimal.Decimal
	ExitSession  *time.Time
	ExitPrice    *decimal.Decimal
	ExitReason   *string
	SessionsHeld *int
	RMultiple    *decimal.Decimal
	Sells        []Sell
	Stage        int
	VoidSession  *time.Time
}

// pyMin and pyMax keep the first of two equal values, as Python's min and max do.
func pyMin(a, b decimal.Decimal) decimal.Decimal {
	if b.LessThan(a) {
		return b
	}
	return a
}

func pyMax(a, b decimal.Decimal) decimal.Decimal {
	if b.GreaterThan(a) {
		return b
	}
	return a
}

// Hypothetical simulates following the plan: it fills inside the validity window; a close below the stop before the
// fill voids it; after the fill each day goes through HoldingCheck. Target thirds and the rest after a trend break are
// sold at the next open, a stop hit at min(open, the stop in effect). Out of bars: unfinished, marked at the last
// close. R is the gain of all sales over (shares × initial risk).
func Hypothetical(in SimInput) Simulation {
	plan := in.Plan
	result := Simulation{Sells: []Sell{}}
	notFilled := func(reason string) Simulation {
		result.Status, result.Reason = "not_filled", &reason
		return result
	}
	start := calendar.AddTradingDays(plan.Session, 1)
	ordered := slices.Clone(in.Bars)
	slices.SortStableFunc(ordered, func(a, b indicators.Bar) int { return a.Date.Compare(b.Date) })
	fillIndex := -1
	for i, bar := range ordered {
		if bar.Date.Before(start) {
			continue
		}
		if bar.Date.After(plan.ValidUntil) {
			break
		}
		fills := bar.Low.LessThanOrEqual(plan.EntryHigh)
		price := pyMin(bar.Open, plan.EntryHigh)
		if in.ZoneFill {
			fills = fills && bar.High.GreaterThanOrEqual(plan.EntryLow)
			price = pyMin(pyMax(bar.Open, plan.EntryLow), plan.EntryHigh)
		}
		if fills {
			day := bar.Date
			result.FillSession, result.FillPrice, fillIndex = &day, &price, i
			break
		}
		if plan.Stop != nil && bar.Close.LessThan(*plan.Stop) {
			day := bar.Date
			result.VoidSession = &day
			return notFilled("close_below_stop")
		}
	}
	if fillIndex < 0 {
		return notFilled("never_in_zone")
	}

	fill, fillSession := *result.FillPrice, *result.FillSession
	total := nominalShares
	if plan.Shares != nil && *plan.Shares != 0 {
		total = *plan.Shares
	}
	risk := indicators.Sub(fill, plan.InitialStop)
	held, gained := total, indicators.Zero
	sell := func(shares int, price decimal.Decimal, session time.Time, reason *string) {
		gained = indicators.Add(gained, indicators.Mul(indicators.Sub(price, fill), indicators.Int(int64(shares))))
		held -= shares
		if shares != 0 {
			result.Sells = append(result.Sells, Sell{session, price, shares, reason})
		}
	}
	initial := plan.InitialStop
	sim := Plan{Stop: &initial, StartSession: &fillSession,
		Target1: plan.Target1, Target2: plan.Target2, Target3: plan.Target3}
	finish := func(status string, session time.Time, price decimal.Decimal, reason *string, sessions int) Simulation {
		sell(held, price, session, reason)
		result.Stage, result.Status = sim.Stage, status
		result.ExitSession, result.ExitPrice, result.ExitReason, result.SessionsHeld = &session, &price, reason, &sessions
		if !risk.IsZero() {
			r := Cent(indicators.Div(gained, indicators.Mul(indicators.Int(int64(total)), risk)))
			result.RMultiple = &r
		}
		return result
	}
	exited := func(session time.Time, price decimal.Decimal, reason string, sessions int) Simulation {
		return finish("exited", session, price, &reason, sessions)
	}

	type order struct {
		shares int
		reason string
	}
	var pendingSells []order // yesterday's target sales, filled at today's open
	pendingExit := false     // yesterday's trend break: sell the rest at today's open
	var thirdDay *time.Time
	countedDay, sessions := fillSession, 0
	for i := fillIndex; i < len(ordered); i++ {
		bar := ordered[i]
		day := bar.Date
		sessions += HeldSessions(countedDay, day)
		countedDay = day
		if pendingExit {
			return exited(day, bar.Open, "trend_broken", sessions)
		}
		for _, o := range pendingSells {
			reason := o.reason
			sell(min(o.shares, held), bar.Open, day, &reason)
		}
		if len(pendingSells) > 0 {
			pendingSells, sim.SellInstruction, sim.SellQuantity = nil, nil, nil
		}
		seen := in.Context(ordered[:i+1], thirdDay, fillSession)
		check := HoldingCheck(HoldingInput{Plan: sim, Bar: &bar, Session: day, AvgCost: fill, Quantity: held,
			TrendBreak: seen.TrendBreak, SwingLow: seen.SwingLow, ATR: seen.ATR})
		stopHit, trendSell := false, false
		for _, e := range check.Events {
			stopHit = stopHit || e.Event == "stop_hit"
			trendSell = trendSell || e.Event == "sell_instruction"
		}
		if stopHit { // out at the stop in effect today: a raise made today applies tomorrow
			reason := "initial_stop"
			if sim.Stage > 0 {
				reason = "trailing_stop"
			}
			return exited(day, pyMin(bar.Open, *sim.Stop), reason, sessions)
		}
		for _, e := range check.Events {
			reason, isTarget := targetSellReason[e.Event]
			if !isTarget {
				continue
			}
			if shares, _ := e.After["sell_shares"].(int); shares != 0 {
				pendingSells = append(pendingSells, order{shares, reason})
			}
			if e.Event == "target3_hit" {
				thirdDay = &day
			}
		}
		pendingExit = trendSell
		sim.Stop, sim.Stage, sim.TrancheShares = check.Stop, check.Stage, check.TrancheShares
		sim.SellInstruction, sim.SellQuantity = check.SellInstruction, check.SellQuantity
		if in.MaxSessions != nil && sessions >= *in.MaxSessions {
			return exited(day, bar.Close, "cap", sessions)
		}
	}
	last := ordered[len(ordered)-1]
	return finish("unfinished", last.Date, last.Close, nil, sessions)
}
