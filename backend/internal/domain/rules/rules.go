// Package rules ports analysis/rules.py, the v1 signal rules: pure functions over bars known at the cutoff.
//
// Thresholds are fixed a priori. Indicators use adj_close; gaps compare T's open with T-1's close; drawdowns compare
// split-adjusted closes with position cost. The values are floats, as in Python.
package rules

import (
	"math"
	"math/big"
	"slices"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

const (
	Version = "1"
	MinBars = 200
	// Benchmark is the base of relative and sector strength; without its bar the whole run fails.
	Benchmark = "QQQ"

	earningsGap   = 0.03
	daysAboveMA50 = 10
	costStop      = 0.08
	trailingStop  = 0.12
	abnormalSigma = 2.5
	maxFactorJump = 0.2
)

var (
	filingForms = []string{"10-Q", "10-K", "8-K"}
	priceRules  = []string{"earnings_gap_up", "trend_break", "earnings_gap_down", "position_drawdown", "abnormal_move",
		"plan_stop", "plan_target"}
)

// Candidate is a rule that fired.
type Candidate struct {
	RuleID      string         `json:"rule_id"`
	Action      string         `json:"action"`
	Inputs      map[string]any `json:"inputs"`
	RuleVersion string         `json:"rule_version"`
}

// Skip is a rule that could not be evaluated.
type Skip struct {
	RuleID string         `json:"rule_id"`
	Reason string         `json:"reason"`
	Detail map[string]any `json:"detail"`
}

// Result of one ticker on one session.
type Result struct {
	Candidates []Candidate `json:"candidates"`
	Skips      []Skip      `json:"skips"`
}

// Filing is what the rules read of a filing.
type Filing struct {
	ID         int64
	Form       string
	Items      []string
	FilingDate time.Time
	AcceptedAt *time.Time
}

// Position is an open holding.
type Position struct {
	Quantity decimal.Decimal
	AvgCost  decimal.Decimal
	OpenedAt time.Time
}

// PlanState is the active plan of a holding.
type PlanState struct {
	Stop      decimal.Decimal
	Target1   decimal.Decimal
	T1Reached bool
	Mode      string
}

// round10 is round(x, 10).
func round10(x float64) float64 {
	v, _ := strconv.ParseFloat(strconv.FormatFloat(x, 'f', 10, 64), 64) // FormatFloat's output always parses
	return v
}

// wall is the New York day and clock time of a moment, in seconds after midnight.
func wall(t time.Time) (time.Time, int) {
	local := t.In(calendar.NewYork())
	return calendar.Day(local), local.Hour()*3600 + local.Minute()*60 + local.Second()
}

const (
	marketOpen  = 9*3600 + 30*60
	marketClose = 16 * 3600
)

// EarningsSession is the session whose open first reflects an earnings release; nil when released intraday.
func EarningsSession(acceptedAt time.Time) *time.Time {
	day, clock := wall(acceptedAt)
	if !calendar.IsTradingDay(day) || clock >= marketClose {
		next := calendar.AddTradingDays(day, 1)
		return &next
	}
	if clock < marketOpen {
		return &day
	}
	return nil
}

// FilingSession is the session on which a filing is new to the user.
func FilingSession(f Filing) time.Time {
	day, late := f.FilingDate, false
	if f.AcceptedAt != nil {
		var clock int
		day, clock = wall(*f.AcceptedAt)
		late = clock >= marketClose
	}
	if late || !calendar.IsTradingDay(day) {
		return calendar.AddTradingDays(day, 1)
	}
	return day
}

// Precondition is "" when the bars can be used for the session, else the reason they cannot.
func Precondition(bars []indicators.Bar, signalDate time.Time) string {
	if len(bars) == 0 || !bars[len(bars)-1].Date.Equal(signalDate) {
		return "missing_signal_bar"
	}
	if len(bars) < MinBars {
		return "insufficient_history"
	}
	previous := 0.0
	for i, b := range indicators.Tail(bars, MinBars) {
		factor := indicators.Float(b.AdjClose) / indicators.Float(b.Close)
		if factor <= 0 || (i > 0 && math.Abs(factor/previous-1) > maxFactorJump) {
			return "adjustment_anomaly"
		}
		previous = factor
	}
	return ""
}

type series struct {
	bars []indicators.Bar
	adj  []float64
	t    int
	date time.Time
}

func (s series) ma(n, at int) float64 {
	total := 0.0
	for _, v := range s.adj[at-n+1 : at+1] {
		total += v
	}
	return total / float64(n)
}

func (s series) base(extra ...int64) map[string]any {
	return map[string]any{"signal_date": s.date.Format(time.DateOnly), "bar_ids": append(extra, s.bars[s.t].ID)}
}

func candidate(id, action string, inputs map[string]any, values, thresholds map[string]any) *Candidate {
	inputs["values"], inputs["thresholds"] = values, thresholds
	return &Candidate{RuleID: id, Action: action, Inputs: inputs, RuleVersion: Version}
}

func (s series) earningsGap(f Filing) *Candidate {
	today, previous := s.bars[s.t], s.bars[s.t-1]
	open, close, before := indicators.Float(today.Open), indicators.Float(today.Close), indicators.Float(previous.Close)
	gap := round10(open/before - 1)
	inputs := s.base(previous.ID)
	inputs["filing_ids"] = []int64{f.ID}
	values := map[string]any{"open": open, "close": close, "prev_close": before, "gap": gap}
	thresholds := map[string]any{"gap": earningsGap}
	if gap >= earningsGap && close >= open {
		return candidate("earnings_gap_up", "buy", inputs, values, thresholds)
	}
	if gap <= -earningsGap && close <= open {
		return candidate("earnings_gap_down", "sell", inputs, values, thresholds)
	}
	return nil
}

func (s series) trendBreak() *Candidate {
	close, ma50 := s.adj[s.t], s.ma(50, s.t)
	for k := 1; k <= daysAboveMA50; k++ {
		if !(s.adj[s.t-k] > s.ma(50, s.t-k)) {
			return nil
		}
	}
	if close < ma50 {
		return candidate("trend_break", "sell", s.base(), map[string]any{"close": close, "ma50": round10(ma50)},
			map[string]any{"days_above_ma50": daysAboveMA50})
	}
	return nil
}

func (s series) positionDrawdown(p Position) *Candidate {
	close, cost := indicators.Float(s.bars[s.t].Close), indicators.Float(p.AvgCost)
	opened, _ := wall(p.OpenedAt)
	high, found := 0.0, false
	for _, b := range s.bars {
		if c := indicators.Float(b.Close); !b.Date.Before(opened) && (!found || c > high) {
			high, found = c, true
		}
	}
	if !found { // opened after the signal session: nothing to compare with
		return nil
	}
	fromCost, fromHigh := round10(close/cost-1), round10(close/high-1)
	triggered := []string{}
	if fromCost <= -costStop {
		triggered = append(triggered, "cost")
	}
	if fromHigh <= -trailingStop {
		triggered = append(triggered, "trailing")
	}
	if len(triggered) == 0 {
		return nil
	}
	return candidate("position_drawdown", "sell", s.base(), map[string]any{"close": close, "avg_cost": cost,
		"high_since_opened": high, "from_cost": fromCost, "from_high": fromHigh, "triggered": triggered},
		map[string]any{"cost_stop": costStop, "trailing_stop": trailingStop})
}

// stdev is statistics.stdev: the sample deviation from an exact sum of squares.
func stdev(values []float64) float64 {
	exact := func(f float64) *big.Rat { return new(big.Rat).SetFloat64(f) }
	total := new(big.Rat)
	for _, v := range values {
		total.Add(total, exact(v))
	}
	mean := total.Quo(total, big.NewRat(int64(len(values)), 1))
	squares := new(big.Rat)
	for _, v := range values {
		d := new(big.Rat).Sub(exact(v), mean)
		squares.Add(squares, d.Mul(d, d))
	}
	variance := squares.Quo(squares, big.NewRat(int64(len(values)-1), 1))
	root, _ := new(big.Float).SetPrec(200).Sqrt(new(big.Float).SetPrec(200).SetRat(variance)).Float64()
	return root
}

func (s series) abnormalMove() *Candidate {
	var returns []float64
	for i := s.t - 20; i <= s.t; i++ {
		returns = append(returns, s.adj[i]/s.adj[i-1]-1)
	}
	today, deviation := returns[len(returns)-1], stdev(returns[:len(returns)-1])
	if today != 0 && math.Abs(today) >= abnormalSigma*deviation {
		return candidate("abnormal_move", "watch", s.base(),
			map[string]any{"return": round10(today), "stdev_20": round10(deviation)},
			map[string]any{"sigma": abnormalSigma})
	}
	return nil
}

func (s series) planStop(p PlanState) *Candidate {
	low, stop := indicators.Float(s.bars[s.t].Low), indicators.Float(p.Stop)
	if low > stop {
		return nil
	}
	// The thresholds are frozen in the plan; this only reports the stop of the day.
	return candidate("plan_stop", "sell", s.base(), map[string]any{"low": low, "stop": stop, "mode": p.Mode},
		map[string]any{})
}

func (s series) planTarget(p PlanState) *Candidate {
	if p.T1Reached {
		return nil
	}
	high, target := indicators.Float(s.bars[s.t].High), indicators.Float(p.Target1)
	if high < target {
		return nil
	}
	return candidate("plan_target", "sell", s.base(),
		map[string]any{"high": high, "target1": target, "sell_fraction": 0.5}, map[string]any{})
}

// Evaluate gives the candidates and skip reasons of one ticker on one session; bars are oldest first. A planned
// position uses plan_stop / plan_target and skips position_drawdown.
func Evaluate(signalDate time.Time, bars []indicators.Bar, filings []Filing, position *Position, plan *PlanState) Result {
	out := Result{Candidates: []Candidate{}, Skips: []Skip{}}
	add := func(c *Candidate) {
		if c != nil {
			out.Candidates = append(out.Candidates, *c)
		}
	}

	var ids []int64
	var forms []string
	for _, f := range filings {
		if slices.Contains(filingForms, f.Form) && FilingSession(f).Equal(signalDate) {
			ids = append(ids, f.ID)
			forms = append(forms, f.Form)
		}
	}
	if len(ids) > 0 {
		slices.Sort(ids)
		slices.Sort(forms)
		add(&Candidate{RuleID: "new_filing", Action: "watch", RuleVersion: Version, Inputs: map[string]any{
			"signal_date": signalDate.Format(time.DateOnly), "filing_ids": ids,
			"values": map[string]any{"forms": slices.Compact(forms)}}})
	}

	if reason := Precondition(bars, signalDate); reason != "" {
		for _, id := range priceRules {
			out.Skips = append(out.Skips, Skip{RuleID: id, Reason: reason, Detail: map[string]any{}})
		}
		return out
	}

	s := series{bars: bars, t: len(bars) - 1, date: signalDate}
	for _, b := range bars {
		s.adj = append(s.adj, indicators.Float(b.AdjClose))
	}
	add(s.trendBreak())

	previous := calendar.AddTradingDays(signalDate, -1)
	for _, f := range filings {
		if f.Form != "8-K" || !slices.Contains(f.Items, "2.02") {
			continue
		}
		if f.AcceptedAt == nil {
			if !f.FilingDate.Before(previous) && !f.FilingDate.After(signalDate) {
				out.Skips = append(out.Skips, Skip{RuleID: "earnings_gap_up", Reason: "earnings_time_unknown",
					Detail: map[string]any{"filing_id": f.ID}})
			}
			continue
		}
		if session := EarningsSession(*f.AcceptedAt); session != nil && session.Equal(signalDate) {
			add(s.earningsGap(f))
		}
	}

	if position != nil && position.Quantity.Sign() > 0 {
		if plan != nil {
			add(s.planStop(*plan))
			add(s.planTarget(*plan))
		} else {
			add(s.positionDrawdown(*position))
		}
	}
	if len(ids) == 0 {
		add(s.abnormalMove())
	}
	return out
}
