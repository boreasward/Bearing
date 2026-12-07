// Package retrospect holds the pure functions of the retrospect (execution/retrospect.py; v3.2 spec §5, v3.5 spec §5.5
// and §5.7): the validity window, deviation tags, the "had it been followed" simulation through the staged exits, one
// record per ended plan, week-end detection, the weekly summary and the rule statistics. No SQL; rows arrive as values.
// The JSON forms of the results are the ones GET /api/retrospect answers.
package retrospect

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	_ "time/tzdata" // New York must not depend on the host having zoneinfo

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
)

var newYork = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return loc
}()

// deviationCodes are the tags that count as a deviation; notFilled is not one of them.
var deviationCodes = map[string]bool{
	"not_bought_in_zone": true, "entry_out_of_zone": true, "over_bought": true, "stop_order_missing": true,
	"late_sell_after_stop": true, "late_sell_after_instruction": true, "early_sell": true, "over_cap": true,
}

const notFilled = "not_filled"

var tagText = map[string]string{
	"not_bought_in_zone":          "未买入：价格进过入场区间",
	notFilled:                     "未买入：价格未进入场区间",
	"entry_out_of_zone":           "买价出区间",
	"over_bought":                 "多买",
	"stop_order_missing":          "止损未挂",
	"late_sell_after_stop":        "止损触及后晚卖 %s 个交易日",
	"late_sell_after_instruction": "卖出指令后晚卖 %s 个交易日",
	"early_sell":                  "早卖",
	"over_cap":                    "买入后超出仓位上限",
}

// signalKinds is the signal types in the order the weekly summary lists them; the texts equal
// analysis.signals.SIGNAL_TEXT.
var signalKinds = []struct{ Kind, Text string }{
	{"pullback_end", "回调结束"},
	{"range_breakout", "整理突破"},
	{"oversold_base", "超跌企稳"},
	{"trend_break", "趋势破坏"},
	{"weakening", "形态走弱"},
}

const nominalShares = 3 // a plan without a share count is simulated with three shares, to show the thirds

var targetSellReason = map[string]string{"target_hit": "target1", "target2_hit": "target2", "target3_hit": "target3"}

// Plan is an ended plan with the columns the retrospect reads.
type Plan struct {
	plan.Plan
	ID           int64
	Ticker       string
	Status       string
	Session      time.Time // the day the plan was saved
	EndedSession *time.Time
	EndReason    *string
	SignalKinds  []string
	ResearchID   *int64
	Outcome      json.RawMessage // the outcome column as stored; empty means {}
}

// outcome is what the tags and the record read out of the stored outcome.
type outcome struct {
	RMultiple         json.RawMessage `json:"r_multiple"`
	RText             *string         `json:"r_text"`
	ExitReason        *string         `json:"exit_reason"`
	StopDelaySessions *int            `json:"stop_delay_sessions"`
	EntryInZone       *bool           `json:"entry_in_zone"`
}

func (p Plan) outcome() (outcome, error) {
	var out outcome
	if len(p.Outcome) == 0 || string(p.Outcome) == "null" {
		return out, nil
	}
	if err := json.Unmarshal(p.Outcome, &out); err != nil {
		return out, fmt.Errorf("outcome of plan %d: %w", p.ID, err)
	}
	return out, nil
}

// Event is a plan event.
type Event struct {
	Event   string
	Reason  string
	Session time.Time
}

// Bar is one daily bar with Decimal prices.
type Bar struct {
	Date time.Time
	plan.Bar
	Volume int64 // only the context readings use it
}

// Tag is one deviation label of a plan.
type Tag struct {
	Code     string `json:"code"`
	Text     string `json:"text"`
	Sessions *int   `json:"sessions"`
}

func tag(code string) Tag { return Tag{Code: code, Text: tagText[code]} }

func lateTag(code string, sessions int) Tag {
	return Tag{Code: code, Text: fmt.Sprintf(tagText[code], fmt.Sprint(sessions)), Sessions: &sessions}
}

// ordered is the unvoided trades of one side, by execution time and id text.
func ordered(trades []account.Trade, side string) []account.Trade {
	var out []account.Trade
	for _, t := range trades {
		if t.Side == side && t.VoidedAt == nil {
			out = append(out, t)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].ExecutedAt.Equal(out[j].ExecutedAt) {
			return out[i].ExecutedAt.Before(out[j].ExecutedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func newYorkDate(t time.Time) time.Time { return plan.Day(t.In(newYork)) }

// ValidityWindow runs from the session after the plan was saved to its final valid_until (an extension overwrites
// valid_from).
func ValidityWindow(session, validUntil time.Time) (time.Time, time.Time) {
	return plan.AddTradingDays(session, 1), plan.Day(validUntil)
}

var errNoZone = errors.New("the plan has no entry zone")

// touchedZone reports whether any bar of the validity window entered the entry zone.
func touchedZone(p Plan, bars []Bar) (bool, error) {
	start, end := ValidityWindow(p.Session, p.ValidUntil)
	for _, bar := range bars {
		if basis.DayBefore(bar.Date, start) || basis.DayBefore(end, bar.Date) {
			continue
		}
		if p.EntryHigh == nil || p.EntryLow == nil {
			return false, errNoZone
		}
		if bar.Low.Cmp(*p.EntryHigh) <= 0 && bar.High.Cmp(*p.EntryLow) >= 0 {
			return true, nil
		}
	}
	return false, nil
}

func reasonContains(events []Event, keyword string) bool {
	for _, e := range events {
		if e.Event == "deviation" && strings.Contains(e.Reason, keyword) {
			return true
		}
	}
	return false
}

func overCap(events []Event) bool {
	for _, e := range events {
		if e.Event == "deviation" && strings.HasPrefix(e.Reason, "买入后仓位占比") {
			return true
		}
	}
	return false
}

func hasEvent(events []Event, names ...string) bool {
	for _, e := range events {
		for _, name := range names {
			if e.Event == name {
				return true
			}
		}
	}
	return false
}

// instructionDelay is the number of sessions the sale came after a sell instruction of session X: it counts only when
// the last sale is later than the session after X, from the second session after X to the sale.
func instructionDelay(events []Event, sells []account.Trade) (int, bool) {
	var x *time.Time
	for _, e := range events {
		if e.Event == "sell_instruction" && (x == nil || basis.DayBefore(*x, e.Session)) {
			session := e.Session
			x = &session
		}
	}
	if x == nil || len(sells) == 0 {
		return 0, false
	}
	y := newYorkDate(sells[len(sells)-1].ExecutedAt)
	if !basis.DayBefore(plan.AddTradingDays(*x, 1), y) {
		return 0, false
	}
	sessions := len(plan.TradingDaysBetween(plan.AddTradingDays(*x, 2), y))
	return sessions, sessions >= 1
}

// DeviationTags are the deviation labels of a plan (spec §5.2); an adopted plan gets none, and not_filled is not a
// deviation.
func DeviationTags(p Plan, events []Event, trades []account.Trade, bars []Bar) ([]Tag, error) {
	tags := []Tag{}
	if p.Kind == "adopted" {
		return tags, nil
	}
	buys, sells := ordered(trades, "buy"), ordered(trades, "sell")
	result, err := p.outcome()
	if err != nil {
		return nil, err
	}
	if plan.IsEnded(p.Status) && p.Status != "closed" && len(buys) == 0 {
		touched, err := touchedZone(p, bars)
		if err != nil {
			return nil, err
		}
		if p.Status == "expired" && touched {
			tags = append(tags, tag("not_bought_in_zone")) // replaced / cancelled / invalidated: not the user's choice
		} else if !touched {
			tags = append(tags, tag(notFilled))
		}
	}
	if len(buys) > 0 && ((result.EntryInZone != nil && !*result.EntryInZone) || reasonContains(events, "不在入场区间")) {
		tags = append(tags, tag("entry_out_of_zone"))
	}
	if reasonContains(events, "多于计划") {
		tags = append(tags, tag("over_bought"))
	}
	if overCap(events) {
		tags = append(tags, tag("over_cap"))
	}
	if len(buys) > 0 && !hasEvent(events, "stop_order_confirmed") {
		tags = append(tags, tag("stop_order_missing"))
	}
	if result.StopDelaySessions != nil && *result.StopDelaySessions >= 1 {
		tags = append(tags, lateTag("late_sell_after_stop", *result.StopDelaySessions))
	}
	if sessions, late := instructionDelay(events, sells); late {
		tags = append(tags, lateTag("late_sell_after_instruction", sessions))
	}
	if result.ExitReason != nil && *result.ExitReason == "manual" && !hasEvent(events, "stop_hit", "sell_instruction") {
		tags = append(tags, tag("early_sell"))
	}
	return tags, nil
}

// Context is what the facts layer reads off the history of a day.
type Context struct {
	TrendBreak *string
	SwingLow   *decimal.Decimal
	ATR        *decimal.Decimal
}

// ContextFunc gives the readings of the last day of history. since is the day the simulation reached the third target
// (nil before), start the fill day.
type ContextFunc func(history []Bar, since *time.Time, start time.Time) (Context, error)

// Options of Hypothetical. MaxSessions, when set, closes the rest at the close of the day the position has been held that
// long. ZoneFill (the backtest's) fills only on a day that entered the entry zone, at the open clipped into the zone.
type Options struct {
	MaxSessions *int
	ZoneFill    bool
}

// Sell is one sale of the simulation; the rest of an unfinished one is booked at the last close with a nil reason.
type Sell struct {
	Session basis.Date `json:"session"`
	Price   basis.Dec  `json:"price"`
	Shares  int64      `json:"shares"`
	Reason  *string    `json:"reason"`
}

// Simulation is "what had happened if the plan had been followed" (spec §5.3).
type Simulation struct {
	Status       *string     `json:"status"` // "not_filled", "exited" or "unfinished"
	Reason       *string     `json:"reason"`
	FillSession  *basis.Date `json:"fill_session"`
	FillPrice    *basis.Dec  `json:"fill_price"`
	ExitSession  *basis.Date `json:"exit_session"`
	ExitPrice    *basis.Dec  `json:"exit_price"`
	ExitReason   *string     `json:"exit_reason"`
	SessionsHeld *int        `json:"sessions_held"`
	RMultiple    *basis.Dec  `json:"r_multiple"`
	Sells        []Sell      `json:"sells"`
	Stage        int         `json:"stage"`
	VoidSession  *basis.Date `json:"void_session"` // the day a close under the stop voided the unfilled plan
}

func str(s string) *string { return &s }

func datePtr(t time.Time) *basis.Date {
	d := basis.DateOf(t)
	return &d
}

func decPtr(d decimal.Decimal) *basis.Dec {
	v := basis.D(d)
	return &v
}

// Hypothetical fills in the validity window when low ≤ entry_high (at min(open, entry_high)); a close under the stop
// before that means not filled. After the fill the staged exits run day by day through plan.HoldingCheck: a target's
// third and a trend break's rest sell at the next open, a stop hit sells the rest at min(open, the stop in effect), and
// running out of bars leaves it unfinished, the rest counted at the last close. Replacements, cancellations and earnings
// are ignored: the point is the plan left alone.
func Hypothetical(p Plan, bars []Bar, context ContextFunc, options Options) (Simulation, error) {
	result := Simulation{Sells: []Sell{}}
	start, end := ValidityWindow(p.Session, p.ValidUntil)
	days := append([]Bar(nil), bars...)
	sort.SliceStable(days, func(i, j int) bool { return basis.DayBefore(days[i].Date, days[j].Date) })
	fillIndex := -1
	var fill decimal.Decimal
	for i, bar := range days {
		if basis.DayBefore(bar.Date, start) {
			continue
		}
		if basis.DayBefore(end, bar.Date) {
			break
		}
		if p.EntryHigh == nil || (options.ZoneFill && p.EntryLow == nil) {
			return Simulation{}, errNoZone
		}
		var fills bool
		price := bar.Open
		if options.ZoneFill {
			fills = bar.Low.Cmp(*p.EntryHigh) <= 0 && bar.High.Cmp(*p.EntryLow) >= 0
			if p.EntryLow.Cmp(price) > 0 {
				price = *p.EntryLow
			}
		} else {
			fills = bar.Low.Cmp(*p.EntryHigh) <= 0
		}
		if p.EntryHigh.Cmp(price) < 0 {
			price = *p.EntryHigh
		}
		if fills {
			fill, fillIndex = price, i
			result.FillSession, result.FillPrice = datePtr(bar.Date), decPtr(price)
			break
		}
		if p.Stop != nil && bar.Close.Cmp(*p.Stop) < 0 {
			result.Status, result.Reason, result.VoidSession = str("not_filled"), str("close_below_stop"), datePtr(bar.Date)
			return result, nil
		}
	}
	if fillIndex < 0 {
		result.Status, result.Reason = str("not_filled"), str("never_in_zone")
		return result, nil
	}

	total := int64(nominalShares)
	if p.Shares != nil && *p.Shares != 0 {
		total = *p.Shares
	}
	if p.InitialStop == nil {
		return Simulation{}, fmt.Errorf("plan %d has no initial stop", p.ID)
	}
	risk := basis.Sub(fill, *p.InitialStop)
	held := total
	gained := basis.Zero() // Σ (sale price − fill price) × shares
	sell := func(shares int64, price decimal.Decimal, session time.Time, reason *string) {
		gained = basis.Add(gained, basis.Mul(basis.Sub(price, fill), basis.FromInt(shares)))
		held -= shares
		if shares != 0 {
			result.Sells = append(result.Sells, Sell{basis.DateOf(session), basis.D(price), shares, reason})
		}
	}
	sim := plan.Plan{
		Stop: p.InitialStop, StartSession: days[fillIndex].Date, Target1: p.Target1, Target2: p.Target2, Target3: p.Target3,
	}
	finish := func(status string, exitSession time.Time, exitPrice decimal.Decimal, exitReason *string, sessions int) (Simulation, error) {
		sell(held, exitPrice, exitSession, exitReason)
		result.Stage = sim.Stage
		result.Status, result.ExitSession, result.ExitPrice = str(status), datePtr(exitSession), decPtr(exitPrice)
		result.ExitReason, result.SessionsHeld = exitReason, &sessions
		if !risk.IsZero() {
			r, err := basis.QuoQuantize(gained, basis.Mul(basis.FromInt(total), risk), -2, basis.HalfUp)
			if err != nil {
				return Simulation{}, err
			}
			result.RMultiple = &r
		}
		return result, nil
	}

	type pendingSell struct {
		shares int64
		reason string
	}
	var pending []pendingSell // yesterday's target sales: executed at today's open
	pendingExit := false      // yesterday's trend break: the rest sells at today's open
	var thirdDay *time.Time
	fillDay := days[fillIndex].Date
	countedDay, sessions := fillDay, 0
	for i := fillIndex; i < len(days); i++ {
		bar := days[i]
		sessions += plan.HeldSessions(countedDay, bar.Date)
		countedDay = bar.Date
		if pendingExit {
			return finish("exited", bar.Date, bar.Open, str("trend_broken"), sessions)
		}
		for _, p := range pending {
			reason := p.reason
			sell(min(p.shares, held), bar.Open, bar.Date, &reason)
		}
		if len(pending) > 0 {
			pending, sim.SellInstruction, sim.SellQuantity = nil, nil, nil
		}
		seen, err := context(days[:i+1], thirdDay, fillDay)
		if err != nil {
			return Simulation{}, err
		}
		ohlc := bar.Bar
		check := plan.HoldingCheck(plan.HoldingInput{
			Plan: sim, Bar: &ohlc, Session: bar.Date, AvgCost: fill, Quantity: held,
			TrendBreak: seen.TrendBreak, SwingLow: seen.SwingLow, ATR: seen.ATR,
		})
		broken := false
		for _, event := range check.Events {
			switch event.Event {
			case "stop_hit": // out at the stop in effect today (today's raise applies tomorrow)
				price := bar.Open
				if sim.Stop.Cmp(price) < 0 {
					price = *sim.Stop
				}
				reason := "initial_stop"
				if sim.Stage != 0 {
					reason = "trailing_stop"
				}
				return finish("exited", bar.Date, price, &reason, sessions)
			case "sell_instruction":
				broken = true
			}
			if reason, isTarget := targetSellReason[event.Event]; isTarget {
				if shares, _ := event.After["sell_shares"].(int64); shares != 0 {
					pending = append(pending, pendingSell{shares, reason})
				}
				if event.Event == "target3_hit" {
					day := bar.Date
					thirdDay = &day
				}
			}
		}
		pendingExit = broken
		sim.Stop, sim.Stage, sim.TrancheShares = check.Stop, check.Stage, check.TrancheShares
		sim.SellInstruction, sim.SellQuantity = check.SellInstruction, check.SellQuantity
		if options.MaxSessions != nil && sessions >= *options.MaxSessions {
			return finish("exited", bar.Date, bar.Close, str("cap"), sessions)
		}
	}
	last := days[len(days)-1]
	return finish("unfinished", last.Date, last.Close, nil, sessions)
}

// Planned is "what the plan said"; valid_from and valid_until are the retrospect window, not the stored columns.
type Planned struct {
	EntryLow    *basis.Dec `json:"entry_low"`
	EntryHigh   *basis.Dec `json:"entry_high"`
	InitialStop *basis.Dec `json:"initial_stop"`
	Target1     *basis.Dec `json:"target1"`
	Target2     *basis.Dec `json:"target2"`
	Target3     *basis.Dec `json:"target3"`
	ValidFrom   basis.Date `json:"valid_from"`
	ValidUntil  basis.Date `json:"valid_until"`
	Shares      *int64     `json:"shares"`
}

// FirstBuy is the first purchase.
type FirstBuy struct {
	Price    basis.Dec  `json:"price"`
	Session  basis.Date `json:"session"`
	Quantity basis.Dec  `json:"quantity"`
}

// LastSell is the last sale.
type LastSell struct {
	Price   basis.Dec  `json:"price"`
	Session basis.Date `json:"session"`
}

// Actual is "what was done".
type Actual struct {
	FirstBuy *FirstBuy `json:"first_buy"`
	LastSell *LastSell `json:"last_sell"`
	Quantity basis.Dec `json:"quantity"`
}

// Groups are the keys the rule statistics group by.
type Groups struct {
	SignalKinds []string `json:"signal_kinds"`
	Industry    *string  `json:"industry"`
}

// Record is one row of the retrospect.
type Record struct {
	PlanID       int64           `json:"plan_id"`
	Ticker       string          `json:"ticker"`
	Status       string          `json:"status"`
	Kind         string          `json:"kind"`
	OriginKind   string          `json:"origin_kind"` // "adopted", "signal", "research" or "rule"
	Session      basis.Date      `json:"session"`
	EndedSession *basis.Date     `json:"ended_session"`
	EndReason    *string         `json:"end_reason"`
	Planned      Planned         `json:"planned"`
	Actual       Actual          `json:"actual"`
	Outcome      json.RawMessage `json:"outcome"`
	RMultiple    *basis.Dec      `json:"r_multiple"`
	RText        *string         `json:"r_text"`
	Tags         []Tag           `json:"tags"`
	Followed     bool            `json:"followed"`
	Hypothetical *Simulation     `json:"hypothetical"`
	Groups       Groups          `json:"groups"`
}

// Candidate is the candidate row of the day an old plan was saved.
type Candidate struct {
	TriggerRules []string
	Industry     *string
}

// RecordInput is everything one record is assembled from.
type RecordInput struct {
	Plan      Plan
	Events    []Event
	Trades    []account.Trade
	Bars      []Bar
	Candidate *Candidate
	Context   ContextFunc
	Industry  *string
}

func signalText(kind string) string {
	for _, k := range signalKinds {
		if k.Kind == kind {
			return k.Text
		}
	}
	return kind
}

func opt(p *decimal.Decimal) *basis.Dec {
	if p == nil {
		return nil
	}
	return decPtr(*p)
}

// PlanRecord assembles one row (spec §5.1). Plans with signal kinds group by signal type, with the industry passed in;
// older plans keep the trigger rules of the day's candidate row, and plans made from research are "用户研究".
func PlanRecord(in RecordInput) (Record, error) {
	p := in.Plan
	buys, sells := ordered(in.Trades, "buy"), ordered(in.Trades, "sell")
	var actual Actual
	if len(buys) > 0 {
		actual.FirstBuy = &FirstBuy{basis.D(buys[0].Price), basis.DateOf(newYorkDate(buys[0].ExecutedAt)), basis.QuantityValue(buys[0].Quantity)}
	}
	if len(sells) > 0 {
		last := sells[len(sells)-1]
		actual.LastSell = &LastSell{basis.D(last.Price), basis.DateOf(newYorkDate(last.ExecutedAt))}
	}
	bought := basis.Zero()
	for _, t := range buys {
		bought = basis.Add(bought, t.Quantity)
	}
	actual.Quantity = basis.D(bought)

	tags, err := DeviationTags(p, in.Events, in.Trades, in.Bars)
	if err != nil {
		return Record{}, err
	}
	deviated, missed := false, false
	for _, t := range tags {
		if t.Code == notFilled {
			missed = true
		} else {
			deviated = true
		}
	}
	result, err := p.outcome()
	if err != nil {
		return Record{}, err
	}
	record := Record{
		PlanID: p.ID, Ticker: p.Ticker, Status: p.Status, Kind: p.Kind, Session: basis.DateOf(p.Session), EndReason: p.EndReason,
		Actual: actual, Outcome: p.Outcome, RText: result.RText, Tags: tags, Followed: !deviated && (len(buys) > 0 || missed),
	}
	if len(record.Outcome) == 0 || string(record.Outcome) == "null" {
		record.Outcome = json.RawMessage(`{}`)
	}
	if len(result.RMultiple) > 0 && string(result.RMultiple) != "null" {
		var r basis.Dec
		if err := r.UnmarshalJSON(result.RMultiple); err != nil {
			value, numberErr := basis.FromJSONNumber(string(result.RMultiple))
			if numberErr != nil {
				return Record{}, fmt.Errorf("r_multiple of plan %d: %w", p.ID, err)
			}
			r = basis.D(value)
		}
		record.RMultiple = &r
	}
	if p.EndedSession != nil {
		record.EndedSession = datePtr(*p.EndedSession)
	}
	switch {
	case p.Kind == "adopted":
		record.OriginKind, record.Groups = "adopted", Groups{SignalKinds: []string{}}
	case len(p.SignalKinds) > 0:
		kinds := make([]string, len(p.SignalKinds))
		for i, kind := range p.SignalKinds {
			kinds[i] = signalText(kind)
		}
		record.OriginKind, record.Groups = "signal", Groups{SignalKinds: kinds, Industry: in.Industry}
	case p.ResearchID != nil && *p.ResearchID != 0:
		record.OriginKind, record.Groups = "research", Groups{SignalKinds: []string{"用户研究"}, Industry: str("用户研究")}
	default:
		groups := Groups{SignalKinds: []string{}}
		if in.Candidate != nil {
			groups.SignalKinds = append(groups.SignalKinds, in.Candidate.TriggerRules...)
			groups.Industry = in.Candidate.Industry
		}
		record.OriginKind, record.Groups = "rule", groups
	}
	if p.Status != "closed" && p.Kind == "planned" {
		simulation, err := Hypothetical(p, in.Bars, in.Context, Options{})
		if err != nil {
			return Record{}, err
		}
		record.Hypothetical = &simulation
	}
	from, until := ValidityWindow(p.Session, p.ValidUntil)
	record.Planned = Planned{
		EntryLow: opt(p.EntryLow), EntryHigh: opt(p.EntryHigh), InitialStop: opt(p.InitialStop), Target1: opt(p.Target1),
		Target2: opt(p.Target2), Target3: opt(p.Target3), ValidFrom: basis.DateOf(from), ValidUntil: basis.DateOf(until),
		Shares: p.Shares,
	}
	return record, nil
}
