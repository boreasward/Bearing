// Package backtest replays the buy signals over history into hypothetical trades (analysis/backtest.py) and takes the
// group statistics of those trades (analysis/backtest_stats.py).
//
// Everything reads the daily bars it is given and nothing else: a signal, a plan level, a fill or an exit on one day
// never depends on a bar after that day. The bars carry the exact decimals of v3_backtest_bars.
package backtest

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	planrules "github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
	"github.com/boreasward/Bearing/backend/internal/domain/targets"
)

const (
	priorBars = 399 // a trade is walked from this many bars before its signal day
	highBars  = 252

	// The sample sizes of facts.factors.industry_strength.
	aboveMASamples = 50
	rsSamples      = 21
)

// Params are BacktestParams: cost, holding and control-group parameters.
type Params struct {
	Slippage       decimal.Decimal `json:"slippage"`
	HoldCap        int             `json:"hold_cap"`
	ControlPerYear int             `json:"control_per_year"`
	ControlStopATR decimal.Decimal `json:"control_stop_atr"`
	ControlSeed    int             `json:"control_seed"`
	ValidSessions  int             `json:"valid_sessions"`
	Window         int             `json:"window"`
}

// DefaultParams are the dataclass defaults.
func DefaultParams() Params {
	return Params{Slippage: decimal.New(5, -4), HoldCap: 252, ControlPerYear: 4, ControlStopATR: decimal.New(2, 0),
		ControlSeed: 20261120, ValidSessions: 5, Window: 320}
}

// Day is a session a plan is made from.
type Day struct {
	Index   int
	Session time.Time
	Kinds   []string
	Stop    decimal.Decimal
	Close   decimal.Decimal
	ATR     decimal.Decimal
	Levels  []checkup.Level
	Trend   string
}

// replay is the check-up of every day of one stock's bars that has a full window behind it.
type replay struct {
	bars   []indicators.Bar
	params signals.Params
	window int
	series *signals.Series
	days   []int
}

func newReplay(bars []indicators.Bar, start *time.Time, p signals.Params, window int) *replay {
	r := &replay{bars: bars, params: p, window: window, series: signals.NewSeries(bars, p)}
	for t := window - 1; t < len(bars); t++ {
		if start == nil || !bars[t].Date.Before(*start) {
			r.days = append(r.days, t)
		}
	}
	return r
}

func (r *replay) at(t int) { r.series.Window(t - r.window + 1) }

// ok is the check-up status: ok unless the window gives no trend.
func (r *replay) ok(t int) bool {
	r.at(t)
	return r.series.Trend(t) != "insufficient"
}

// day is the check-up's close, ATR, trend and key levels on the window ending at t.
func (r *replay) day(t int, kinds []string, stop decimal.Decimal) Day {
	r.at(t)
	window := r.bars[t-r.window+1 : t+1]
	atr := r.series.ATR(t)
	return Day{Index: t, Session: r.bars[t].Date, Kinds: kinds, Stop: stop, Close: r.series.C[t], ATR: *atr,
		Levels: checkup.KeyLevels(window, swings.Find(window, r.params.SwingK), atr, r.params),
		Trend:  r.series.Trend(t)}
}

// ReplaySignals gives one Day per session with a buy signal, from start on and only where a full window of bars
// precedes. The stop is the first signal's, as the daily plan takes it.
func ReplaySignals(bars []indicators.Bar, start *time.Time, p signals.Params, window int) []Day {
	r := newReplay(bars, start, p, window)
	var out []Day
	for _, t := range r.days {
		r.at(t)
		found := r.series.At(t, signals.BuyKinds, nil)
		if len(found) == 0 || !r.ok(t) {
			continue
		}
		var kinds []string
		for _, signal := range found {
			kinds = append(kinds, signal.Kind)
		}
		out = append(out, r.day(t, kinds, found[0].Stop.D()))
	}
	return out
}

// HypotheticalPlan is the plan Hypothetical walks: the daily flow's levels and validity, no share count.
func HypotheticalPlan(day Day, validSessions int) (retrospect.Plan, error) {
	var levels []targets.Level
	for _, level := range day.Levels {
		levels = append(levels, targets.Level{Price: level.Price.D(), Kind: level.Kind})
	}
	found, err := targets.SignalLevels(day.Close, day.ATR, day.Stop, levels, checkup.LevelText)
	if err != nil {
		return retrospect.Plan{}, err
	}
	_, until := planrules.Validity(day.Session, validSessions)
	stop := found.Stop
	return retrospect.Plan{Session: day.Session, Plan: planrules.Plan{ValidUntil: until, EntryLow: &found.EntryLow,
		EntryHigh: &found.EntryHigh, Stop: &stop, InitialStop: &stop,
		Target1: &found.Target1, Target2: &found.Target2, Target3: &found.Target3}}, nil
}

// DayContext gives Hypothetical its readings (trend break counted back to the fill day, swing low confirmed after
// since, the day's ATR), taken by date from one series of bars. The history handed to it must be a run of bars.
func DayContext(bars []indicators.Bar, p signals.Params) retrospect.ContextFunc {
	series := signals.NewSeries(bars, p)
	position := map[time.Time]int{}
	for i, bar := range bars {
		position[bar.Date] = i
	}
	return func(history []retrospect.Bar, since *time.Time, start time.Time) (retrospect.Context, error) {
		t := position[history[len(history)-1].Date]
		reading := retrospect.Context{ATR: series.ATR(t)}
		if found := series.At(t, []string{"trend_break"}, &start); len(found) > 0 {
			reason := checkup.SignalReason(found[0])
			reading.TrendBreak = &reason
		}
		if since != nil {
			for _, point := range series.Swings().Lows {
				if point.Index+p.SwingK <= t && series.Dates[point.Index+p.SwingK].After(*since) {
					price := point.Price.D()
					reading.SwingLow = &price
				}
			}
		}
		return reading, nil
	}
}

// NetR is R after costs: each share costs fill × (1 + s) and sells for price × (1 − s). Nil when the trade has no fill
// or the risk is not positive.
func NetR(sim retrospect.Simulation, initialStop, slippage decimal.Decimal) *decimal.Decimal {
	if sim.FillPrice == nil || len(sim.Sells) == 0 {
		return nil
	}
	fill := sim.FillPrice.Decimal()
	risk := indicators.Sub(fill, initialStop)
	if risk.Sign() <= 0 {
		return nil
	}
	one := indicators.Int(1)
	cost := indicators.Mul(fill, indicators.Add(one, slippage))
	gained, shares := indicators.Zero, int64(0)
	for _, leg := range sim.Sells {
		proceeds := indicators.Mul(leg.Price.Decimal(), indicators.Sub(one, slippage))
		gained = indicators.Add(gained, indicators.Mul(indicators.Int(leg.Shares), indicators.Sub(proceeds, cost)))
		shares += leg.Shares
	}
	r := basis.Cent(indicators.Div(gained, indicators.Mul(indicators.Int(shares), risk)))
	return &r
}

// ---------------------------------------------------------------- one row per trade

// Levels are the plan levels of a trade row.
type Levels struct {
	EntryLow  indicators.Dec `json:"entry_low"`
	EntryHigh indicators.Dec `json:"entry_high"`
	Stop      indicators.Dec `json:"stop"`
	Target1   indicators.Dec `json:"target1"`
	Target2   indicators.Dec `json:"target2"`
	Target3   indicators.Dec `json:"target3"`
}

// SellRow is one sale of a trade row.
type SellRow struct {
	Session indicators.Date `json:"session"`
	Price   indicators.Dec  `json:"price"`
	Shares  int             `json:"shares"`
	Reason  string          `json:"reason"`
}

// TradeRow is trade_row(); Regime, Industry and IndustryTier are added by the caller, who knows the pool.
type TradeRow struct {
	Ticker       string           `json:"ticker"`
	Session      indicators.Date  `json:"session"`
	Control      bool             `json:"control"`
	Kinds        []string         `json:"kinds"`
	Close        indicators.Dec   `json:"close"`
	ATR          indicators.Dec   `json:"atr"`
	Levels       Levels           `json:"levels"`
	Status       string           `json:"status"` // exited / not_filled / unfinished / skipped
	Reason       *string          `json:"reason"`
	FillSession  *indicators.Date `json:"fill_session"`
	FillPrice    *indicators.Dec  `json:"fill_price"`
	Sells        []SellRow        `json:"sells"`
	ExitSession  *indicators.Date `json:"exit_session"`
	ExitReason   *string          `json:"exit_reason"`
	SessionsHeld *int             `json:"sessions_held"`
	Stage        int              `json:"stage"`
	RGross       *indicators.Dec  `json:"r_gross"`
	RNet         *indicators.Dec  `json:"r_net"`
	Ret5         *indicators.Dec  `json:"ret5"`
	Ret10        *indicators.Dec  `json:"ret10"`
	Ret20        *indicators.Dec  `json:"ret20"`
	ATRPct       indicators.Dec   `json:"atr_pct"`
	OffHigh      indicators.Dec   `json:"off_high"`
	Trend        string           `json:"trend"`
	Regime       *string          `json:"regime,omitempty"`
	Industry     *string          `json:"industry,omitempty"`
	IndustryTier *string          `json:"industry_tier,omitempty"`
}

func cents(d decimal.Decimal) indicators.Dec { return indicators.Dec(indicators.PriceValue(d)) }

func timePtr(d *basis.Date) *time.Time {
	if d == nil {
		return nil
	}
	t := d.Time()
	return &t
}

func sessionPtr(d *basis.Date) *indicators.Date {
	if d == nil {
		return nil
	}
	out := indicators.Date(d.Time())
	return &out
}

func priceCents(d *basis.Dec) *indicators.Dec {
	if d == nil {
		return nil
	}
	v := cents(d.Decimal())
	return &v
}

// forward is the return of the close horizon bars later, nil when the bars end sooner.
func forward(bars []indicators.Bar, index, horizon int) *indicators.Dec {
	if index+horizon >= len(bars) {
		return nil
	}
	change := indicators.Sub(indicators.Div(bars[index+horizon].Close, bars[index].Close), indicators.Int(1))
	v := indicators.Dec(indicators.HalfUp(change, 3))
	return &v
}

func tradeRow(ticker string, day Day, plan retrospect.Plan, sim retrospect.Simulation, bars []indicators.Bar,
	control bool, params Params) TradeRow {
	high := bars[max(0, day.Index-highBars+1)].High
	for _, bar := range bars[max(0, day.Index-highBars+1) : day.Index+1] {
		if bar.High.GreaterThan(high) {
			high = bar.High
		}
	}
	row := TradeRow{
		Ticker: ticker, Session: indicators.Date(day.Session), Control: control,
		Kinds: append([]string{}, day.Kinds...), Close: cents(day.Close), ATR: cents(day.ATR),
		Levels: Levels{cents(*plan.EntryLow), cents(*plan.EntryHigh), cents(*plan.Stop), cents(*plan.Target1),
			cents(*plan.Target2), cents(*plan.Target3)},
		Status: *sim.Status, Reason: sim.Reason, FillSession: sessionPtr(sim.FillSession),
		FillPrice: priceCents(sim.FillPrice), Sells: []SellRow{}, ExitReason: sim.ExitReason,
		SessionsHeld: sim.SessionsHeld, Stage: sim.Stage,
		RGross: indicators.DecPtr(NetR(sim, *plan.InitialStop, indicators.Zero)),
		RNet:   indicators.DecPtr(NetR(sim, *plan.InitialStop, params.Slippage)),
		Ret5:   forward(bars, day.Index, 5), Ret10: forward(bars, day.Index, 10), Ret20: forward(bars, day.Index, 20),
		ATRPct:  indicators.Dec(indicators.HalfUp(indicators.Div(day.ATR, day.Close), 4)),
		OffHigh: indicators.Dec(indicators.HalfUp(indicators.Sub(indicators.Div(day.Close, high), indicators.Int(1)), 3)),
		Trend:   day.Trend,
	}
	for _, leg := range sim.Sells {
		if leg.Reason != nil { // an unfinished trade's rest is a mark, not a sale
			row.Sells = append(row.Sells,
				SellRow{indicators.Date(leg.Session.Time()), cents(leg.Price.Decimal()), int(leg.Shares), *leg.Reason})
		}
	}
	if *sim.Status != "unfinished" {
		row.ExitSession = sessionPtr(sim.ExitSession)
	}
	return row
}

// daily is the bars as the walk reads them.
func daily(bars []indicators.Bar) []retrospect.Bar {
	out := make([]retrospect.Bar, len(bars))
	for i, b := range bars {
		out[i] = retrospect.Bar{Date: b.Date, Volume: b.Volume,
			Bar: planrules.Bar{Open: b.Open, High: b.High, Low: b.Low, Close: b.Close}}
	}
	return out
}

// walk takes the plan through Hypothetical with the zone fill, at most HoldCap sessions held.
func walk(bars []indicators.Bar, day Day, plan retrospect.Plan, context retrospect.ContextFunc,
	params Params) (retrospect.Simulation, error) {
	return retrospect.Hypothetical(plan, daily(bars[max(0, day.Index-priorBars):]), context,
		retrospect.Options{MaxSessions: &params.HoldCap, ZoneFill: true})
}

// TickerTrades is every signal trade of one stock, ascending by signal day. A signal on or before the end of the
// previous trade, or while it is still on, is a row with status skipped / active_plan and is not walked.
func TickerTrades(bars []indicators.Bar, ticker string, p signals.Params, params Params, start *time.Time) ([]TradeRow, error) {
	context := DayContext(bars, p)
	rows := []TradeRow{}
	var busyUntil *time.Time
	on := false // the last trade is unfinished
	for _, day := range ReplaySignals(bars, start, p, params.Window) {
		plan, err := HypotheticalPlan(day, params.ValidSessions)
		if err != nil {
			return nil, err
		}
		var sim retrospect.Simulation
		if on || (busyUntil != nil && !day.Session.After(*busyUntil)) {
			reason := "active_plan"
			status := "skipped"
			sim = retrospect.Simulation{Status: &status, Reason: &reason}
		} else {
			if sim, err = walk(bars, day, plan, context, params); err != nil {
				return nil, err
			}
			if *sim.Status == "not_filled" && *sim.Reason == "never_in_zone" && bars[len(bars)-1].Date.Before(plan.ValidUntil) {
				status := "unfinished"
				sim.Status, sim.Reason = &status, nil // the validity window is not over yet
			}
			on = *sim.Status == "unfinished"
			switch {
			case *sim.Status != "not_filled":
				busyUntil = timePtr(sim.ExitSession)
			case sim.VoidSession != nil:
				busyUntil = timePtr(sim.VoidSession)
			default:
				until := plan.ValidUntil
				busyUntil = &until
			}
		}
		rows = append(rows, tradeRow(ticker, day, plan, sim, bars, false, params))
	}
	return rows, nil
}

// ControlTrades is the control group of one stock: per calendar year, ControlPerYear sessions drawn with a seeded
// generator from those with a check-up status ok, a positive ATR, no buy signal and a later bar. The plan is the
// signal plan with the stop ControlStopATR under the close; control trades never skip.
func ControlTrades(bars []indicators.Bar, ticker string, signalDays map[time.Time]bool, p signals.Params,
	params Params, start *time.Time) ([]TradeRow, error) {
	r := newReplay(bars, start, p, params.Window)
	candidates := map[int][]int{}
	for _, t := range r.days {
		if t >= len(bars)-1 || signalDays[bars[t].Date] || !r.ok(t) {
			continue
		}
		if atr := r.series.ATR(t); atr != nil && atr.Sign() > 0 {
			candidates[bars[t].Date.Year()] = append(candidates[bars[t].Date.Year()], t)
		}
	}
	context := DayContext(bars, p)
	rows := []TradeRow{}
	for _, year := range slices.Sorted(maps.Keys(candidates)) {
		pool := candidates[year]
		seed := strconv.Itoa(params.ControlSeed) + ":" + ticker + ":" + strconv.Itoa(year)
		var drawn []int
		for _, i := range sample(seed, len(pool), min(params.ControlPerYear, len(pool))) {
			drawn = append(drawn, pool[i])
		}
		slices.Sort(drawn)
		for _, t := range drawn {
			stop := indicators.Sub(r.series.C[t], indicators.Mul(params.ControlStopATR, *r.series.ATR(t)))
			day := r.day(t, []string{}, stop)
			plan, err := HypotheticalPlan(day, params.ValidSessions)
			if err != nil {
				return nil, err
			}
			sim, err := walk(bars, day, plan, context, params)
			if err != nil {
				return nil, err
			}
			rows = append(rows, tradeRow(ticker, day, plan, sim, bars, true, params))
		}
	}
	return rows, nil
}

// ---------------------------------------------------------------- the market and industry readings of every day

type closes struct {
	position map[time.Time]int
	values   []decimal.Decimal
}

func closesOf(bars []indicators.Bar) closes {
	history := slices.Clone(bars)
	slices.SortStableFunc(history, func(a, b indicators.Bar) int { return a.Date.Compare(b.Date) })
	out := closes{position: map[time.Time]int{}}
	for i, bar := range history {
		out.position[bar.Date] = i
		out.values = append(out.values, bar.AdjClose)
	}
	return out
}

// above reports whether the close at i is above the mean of the n closes ending there.
func (c closes) above(i, n int) bool {
	return c.values[i].GreaterThan(indicators.Div(indicators.Sum(c.values[i+1-n:i+1]), indicators.Int(int64(n))))
}

// RegimeByDay is regime.label(breadth(pool, day)) for each day, with the bars sorted only once.
func RegimeByDay(pool map[string][]indicators.Bar, days []time.Time) map[time.Time]string {
	var prepared []closes
	for _, bars := range pool {
		prepared = append(prepared, closesOf(bars))
	}
	out := map[time.Time]string{}
	for _, day := range days {
		var view indicators.BreadthView
		above50, above200 := 0, 0
		for _, c := range prepared {
			i, ok := c.position[day]
			if !ok {
				continue
			}
			if i+1 >= 50 {
				view.Eligible50++
				if c.above(i, 50) {
					above50++
				}
			}
			if i+1 >= 200 {
				view.Eligible200++
				if c.above(i, 200) {
					above200++
				}
			}
		}
		if view.Eligible200 > 0 {
			pct := float64(above200) / float64(view.Eligible200)
			view.Pct200 = &pct
		}
		if view.Eligible50 > 0 {
			pct := float64(above50) / float64(view.Eligible50)
			view.Pct50 = &pct
		}
		out[day] = regime.Label(view)
	}
	return out
}

// median is statistics.median of decimals.
func median(values []decimal.Decimal) decimal.Decimal {
	sorted := slices.SortedStableFunc(slices.Values(values), decimal.Decimal.Cmp)
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return indicators.Div(indicators.Add(sorted[n/2-1], sorted[n/2]), indicators.Int(2))
}

// IndustryTiersByDay is {day: {industry: tier}} equal to the tier of every group in industry_strength on that day:
// share of members above their 50-day mean and median 20-day relative strength against SPY, ranked over the groups
// with at least minGroup eligible members and cut into thirds. A ticker with a nil group is in none.
func IndustryTiersByDay(pool map[string][]indicators.Bar, spy []indicators.Bar, groups map[string]*string,
	days []time.Time, minGroup int) map[time.Time]map[string]string {
	type member struct {
		group string
		closes
	}
	members := map[string]bool{}
	var prepared []member
	for ticker, group := range groups {
		if group == nil {
			continue
		}
		members[*group] = true
		if bars, ok := pool[ticker]; ok {
			prepared = append(prepared, member{*group, closesOf(bars)})
		}
	}
	market := closesOf(spy)
	marketDays := slices.SortedFunc(maps.Keys(market.position), time.Time.Compare)
	out := map[time.Time]map[string]string{}
	for _, day := range days {
		known, found := slices.BinarySearchFunc(marketDays, day, time.Time.Compare)
		if found {
			known++
		}
		var spyReturn *decimal.Decimal
		if known >= rsSamples {
			v := indicators.Sub(indicators.Div(market.values[known-1], market.values[known-rsSamples]), indicators.Int(1))
			spyReturn = &v
		}
		eligible, above := map[string]int{}, map[string]int{}
		strengths := map[string][]decimal.Decimal{}
		for _, m := range prepared {
			i, ok := m.position[day]
			if !ok {
				continue
			}
			if i+1 >= aboveMASamples {
				eligible[m.group]++
				if m.above(i, aboveMASamples) {
					above[m.group]++
				}
			}
			if spyReturn != nil && i+1 >= rsSamples {
				own := indicators.Sub(indicators.Div(m.values[i], m.values[i+1-rsSamples]), indicators.Int(1))
				strengths[m.group] = append(strengths[m.group], indicators.Sub(own, *spyReturn))
			}
		}
		medians := map[string]decimal.Decimal{}
		for group, values := range strengths {
			medians[group] = median(values)
		}
		var ranked []string
		for group := range members {
			if eligible[group] >= minGroup {
				ranked = append(ranked, group)
			}
		}
		share := func(g string) float64 { return float64(above[g]) / float64(eligible[g]) }
		slices.SortFunc(ranked, func(a, b string) int {
			ma, hasA := medians[a]
			mb, hasB := medians[b]
			byStrength := 0
			switch { // the stronger median first; a group without one last
			case hasA && hasB:
				byStrength = mb.Cmp(ma)
			case hasA:
				byStrength = -1
			case hasB:
				byStrength = 1
			}
			return cmp.Or(cmp.Compare(share(b), share(a)), byStrength, cmp.Compare(a, b))
		})
		k, cut := len(ranked), int(math.Ceil(float64(len(ranked))/3))
		tiers := map[string]string{}
		for group := range members {
			tiers[group] = "insufficient"
		}
		for i, group := range ranked {
			switch rank := i + 1; {
			case k >= 3 && rank <= cut:
				tiers[group] = "favorable"
			case k >= 3 && rank > k-cut:
				tiers[group] = "unfavorable"
			default:
				tiers[group] = "neutral"
			}
		}
		out[day] = tiers
	}
	return out
}
