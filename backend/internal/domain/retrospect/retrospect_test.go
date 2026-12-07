package retrospect_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

func day(t testing.TB, text string) time.Time {
	t.Helper()
	v, err := time.Parse("2006-01-02", text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func dec(p *string) *decimal.Decimal {
	if p == nil {
		return nil
	}
	v := basis.MustParse(*p)
	return &v
}

type planArg struct {
	ID          int64    `json:"id"`
	Ticker      string   `json:"ticker"`
	Status      string   `json:"status"`
	Kind        string   `json:"kind"`
	Session     string   `json:"session"`
	EndedDay    *string  `json:"ended_session"`
	EndReason   *string  `json:"end_reason"`
	EntryLow    *string  `json:"entry_low"`
	EntryHigh   *string  `json:"entry_high"`
	Stop        *string  `json:"stop"`
	InitialStop *string  `json:"initial_stop"`
	Target1     *string  `json:"target1"`
	Target2     *string  `json:"target2"`
	Target3     *string  `json:"target3"`
	ValidFrom   string   `json:"valid_from"`
	ValidUntil  string   `json:"valid_until"`
	Shares      *int64   `json:"shares"`
	SignalKinds []string `json:"signal_kinds"`
	ResearchID  *int64   `json:"research_id"`

	Outcome json.RawMessage `json:"outcome"`
}

func (a planArg) plan(t testing.TB) retrospect.Plan {
	out := retrospect.Plan{
		Plan: plan.Plan{Kind: a.Kind, EntryLow: dec(a.EntryLow), EntryHigh: dec(a.EntryHigh), Stop: dec(a.Stop),
			InitialStop: dec(a.InitialStop), Target1: dec(a.Target1), Target2: dec(a.Target2), Target3: dec(a.Target3),
			Shares: a.Shares, ValidFrom: day(t, a.ValidFrom), ValidUntil: day(t, a.ValidUntil)},
		ID: a.ID, Ticker: a.Ticker, Status: a.Status, Session: day(t, a.Session), EndReason: a.EndReason,
		SignalKinds: a.SignalKinds, ResearchID: a.ResearchID, Outcome: a.Outcome,
	}
	if a.EndedDay != nil {
		v := day(t, *a.EndedDay)
		out.EndedSession = &v
	}
	return out
}

type tradeArg struct {
	ID         string  `json:"id"`
	Side       string  `json:"side"`
	Quantity   string  `json:"quantity"`
	Price      string  `json:"price"`
	ExecutedAt string  `json:"executed_at"`
	VoidedAt   *string `json:"voided_at"`
}

func trades(t testing.TB, args []tradeArg) []account.Trade {
	var out []account.Trade
	for _, a := range args {
		at, err := time.Parse(time.RFC3339, a.ExecutedAt)
		if err != nil {
			t.Fatal(err)
		}
		trade := account.Trade{ID: a.ID, Side: a.Side, Quantity: basis.MustParse(a.Quantity), Price: basis.MustParse(a.Price), ExecutedAt: at}
		if a.VoidedAt != nil {
			trade.VoidedAt = &at
		}
		out = append(out, trade)
	}
	return out
}

type eventArg struct{ Event, Reason, Session string }

func events(t testing.TB, args []eventArg) []retrospect.Event {
	var out []retrospect.Event
	for _, a := range args {
		out = append(out, retrospect.Event{Event: a.Event, Reason: a.Reason, Session: day(t, a.Session)})
	}
	return out
}

type barArg struct {
	PriceDate              string `json:"price_date"`
	Open, High, Low, Close string
}

func bars(t testing.TB, args []barArg) []retrospect.Bar {
	var out []retrospect.Bar
	for _, a := range args {
		out = append(out, retrospect.Bar{Date: day(t, a.PriceDate), Bar: plan.Bar{Open: basis.MustParse(a.Open),
			High: basis.MustParse(a.High), Low: basis.MustParse(a.Low), Close: basis.MustParse(a.Close)}})
	}
	return out
}

type reading struct {
	TrendBreak         *string `json:"trend_break"`
	SwingLow           *string `json:"swing_low"`
	SwingLowAfterThird *string `json:"swing_low_after_third"`
	Atr                *string `json:"atr"`
}

// stub is the Python export's stub_context.
func stub(table map[string]reading) retrospect.ContextFunc {
	return func(history []retrospect.Bar, since *time.Time, start time.Time) (retrospect.Context, error) {
		last := history[len(history)-1].Date
		seen := table[last.Format("2006-01-02")]
		out := retrospect.Context{ATR: dec(seen.Atr), SwingLow: dec(seen.SwingLow)}
		if since != nil {
			out.SwingLow = dec(seen.SwingLowAfterThird)
		}
		if last.After(start) {
			out.TrendBreak = seen.TrendBreak
		}
		return out, nil
	}
}

func TestGoldenValidityWindow(t *testing.T) {
	for _, c := range contracttest.Cases(t, "retrospect", "validity_window") {
		var args struct {
			Session    string
			ValidUntil string `json:"valid_until"`
		}
		c.Decode(t, &args)
		start, end := retrospect.ValidityWindow(day(t, args.Session), day(t, args.ValidUntil))
		c.Check(t, []basis.Date{basis.DateOf(start), basis.DateOf(end)})
	}
}

func TestGoldenDeviationTags(t *testing.T) {
	for _, c := range contracttest.Cases(t, "retrospect", "deviation_tags") {
		var args struct {
			Plan   planArg
			Events []eventArg
			Trades []tradeArg
			Bars   []barArg
		}
		c.Decode(t, &args)
		got, err := retrospect.DeviationTags(args.Plan.plan(t), events(t, args.Events), trades(t, args.Trades), bars(t, args.Bars))
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		c.Check(t, got)
	}
}

func TestGoldenHypothetical(t *testing.T) {
	for _, c := range contracttest.Cases(t, "retrospect", "hypothetical") {
		var args struct {
			Plan        planArg
			Bars        []barArg
			Context     map[string]reading
			MaxSessions *int `json:"max_sessions"`
			ZoneFill    bool `json:"zone_fill"`
		}
		c.Decode(t, &args)
		got, err := retrospect.Hypothetical(args.Plan.plan(t), bars(t, args.Bars), stub(args.Context),
			retrospect.Options{MaxSessions: args.MaxSessions, ZoneFill: args.ZoneFill})
		if err != nil {
			if c.Error == nil {
				t.Errorf("%s: %v", c.Name, err)
			}
			continue
		}
		c.Check(t, got)
	}
}

func TestGoldenPlanRecord(t *testing.T) {
	for _, c := range contracttest.Cases(t, "retrospect", "plan_record") {
		var args struct {
			Plan      planArg
			Events    []eventArg
			Trades    []tradeArg
			Bars      []barArg
			Context   map[string]reading
			Candidate *struct {
				TriggerRules []string `json:"trigger_rules"`
				Industry     *string
			}
			Industry *string
		}
		c.Decode(t, &args)
		var candidate *retrospect.Candidate
		if args.Candidate != nil {
			candidate = &retrospect.Candidate{TriggerRules: args.Candidate.TriggerRules, Industry: args.Candidate.Industry}
		}
		got, err := retrospect.PlanRecord(retrospect.RecordInput{
			Plan: args.Plan.plan(t), Events: events(t, args.Events), Trades: trades(t, args.Trades), Bars: bars(t, args.Bars),
			Candidate: candidate, Context: stub(args.Context), Industry: args.Industry,
		})
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		c.Check(t, got)
	}
}

func TestGoldenWeek(t *testing.T) {
	for _, c := range contracttest.Cases(t, "retrospect", "is_week_end") {
		var args struct{ Session string }
		c.Decode(t, &args)
		c.Check(t, retrospect.IsWeekEnd(day(t, args.Session)))
	}
	for _, c := range contracttest.Cases(t, "retrospect", "week_bounds") {
		var args struct{ Session string }
		c.Decode(t, &args)
		start, end := retrospect.WeekBounds(day(t, args.Session))
		c.Check(t, []basis.Date{basis.DateOf(start), basis.DateOf(end)})
	}
}

func TestGoldenWeeklySummary(t *testing.T) {
	for _, c := range contracttest.Cases(t, "retrospect", "weekly_summary") {
		var args struct {
			Records     []retrospect.Record
			WeekStart   string  `json:"week_start"`
			WeekEnd     string  `json:"week_end"`
			EquityStart *string `json:"equity_start"`
			EquityEnd   *string `json:"equity_end"`
			RealizedPnl string  `json:"realized_pnl"`
			SignalsWeek []struct {
				Kind    string
				Outcome *string
			} `json:"signals_week"`
		}
		c.Decode(t, &args)
		in := retrospect.WeekInput{
			Records: args.Records, WeekStart: day(t, args.WeekStart), WeekEnd: day(t, args.WeekEnd),
			EquityStart: dec(args.EquityStart), EquityEnd: dec(args.EquityEnd), RealizedPnl: basis.MustParse(args.RealizedPnl),
		}
		for _, s := range args.SignalsWeek {
			row := retrospect.Signal{Kind: s.Kind}
			if s.Outcome != nil {
				row.Outcome = *s.Outcome
			}
			in.Signals = append(in.Signals, row)
		}
		c.Check(t, retrospect.WeeklySummary(in))
	}
}

func TestGoldenRuleStats(t *testing.T) {
	for _, c := range contracttest.Cases(t, "retrospect", "rule_stats") {
		var args struct {
			Records   []retrospect.Record
			Key       string
			Realized  bool
			MinSample int `json:"min_sample"`
		}
		c.Decode(t, &args)
		c.Check(t, retrospect.RuleStats(args.Records, args.Key, args.Realized, args.MinSample))
	}
}

// The weekly tag counts keep the order the tags were first seen in, as the Python dict does.
func TestTagCountsKeepFirstSeenOrder(t *testing.T) {
	end := day(t, "2026-11-06")
	ended := basis.DateOf(end)
	record := func(texts ...string) retrospect.Record {
		var tags []retrospect.Tag
		for _, text := range texts {
			tags = append(tags, retrospect.Tag{Code: "early_sell", Text: text})
		}
		return retrospect.Record{EndedSession: &ended, Tags: tags}
	}
	got := retrospect.WeeklySummary(retrospect.WeekInput{
		Records:   []retrospect.Record{record("早卖", "多买"), record("买价出区间", "早卖")},
		WeekStart: day(t, "2026-11-02"), WeekEnd: end, RealizedPnl: basis.Zero(),
	})
	data, err := json.Marshal(got.TagCounts)
	if err != nil || string(data) != `{"早卖":2,"多买":1,"买价出区间":1}` {
		t.Fatalf("%s %v", data, err)
	}
}
