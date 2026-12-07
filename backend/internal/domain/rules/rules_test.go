package rules_test

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/rules"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

const module = "rules"

type filingInput struct {
	ID         int64
	Form       string
	Items      []string
	FilingDate string     `json:"filing_date"`
	AcceptedAt *time.Time `json:"accepted_at"`
}

func day(t *testing.T, text string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func (f filingInput) filing(t *testing.T) rules.Filing {
	return rules.Filing{ID: f.ID, Form: f.Form, Items: f.Items, FilingDate: day(t, f.FilingDate), AcceptedAt: f.AcceptedAt}
}

type input struct {
	Ticker     string
	SignalDate string `json:"signal_date"`
	Bars       []indicators.Bar
	Filings    []filingInput
	Position   *struct {
		Quantity decimal.Decimal
		AvgCost  decimal.Decimal `json:"avg_cost"`
		OpenedAt time.Time       `json:"opened_at"`
	}
	PlanState *struct {
		Stop      decimal.Decimal
		Target1   decimal.Decimal
		T1Reached bool `json:"t1_reached"`
		Mode      string
	} `json:"plan_state"`
}

func TestGoldenPrecondition(t *testing.T) {
	cases := golden.Load(t, module)
	for _, c := range append(golden.Prefixed(t, cases, "rules.precondition."), golden.Named(t, cases, "rules.empty_bars")) {
		var in input
		c.Decode(t, &in)
		var got any
		if reason := rules.Precondition(in.Bars, day(t, in.SignalDate)); reason != "" {
			got = reason
		}
		c.Check(t, got)
	}
}

func TestGoldenEvaluate(t *testing.T) {
	count := 0
	for _, c := range golden.Load(t, module) {
		if c.Source != "investment_assistant.analysis.rules.evaluate" {
			continue
		}
		count++
		var in input
		c.Decode(t, &in)
		var filings []rules.Filing
		for _, f := range in.Filings {
			filings = append(filings, f.filing(t))
		}
		var position *rules.Position
		if p := in.Position; p != nil {
			position = &rules.Position{Quantity: p.Quantity, AvgCost: p.AvgCost, OpenedAt: p.OpenedAt}
		}
		var state *rules.PlanState
		if s := in.PlanState; s != nil {
			state = &rules.PlanState{Stop: s.Stop, Target1: s.Target1, T1Reached: s.T1Reached, Mode: s.Mode}
		}
		c.Check(t, rules.Evaluate(day(t, in.SignalDate), in.Bars, filings, position, state))
	}
	if count < 13 {
		t.Errorf("only %d evaluate cases", count)
	}
}

func TestGoldenSessions(t *testing.T) {
	cases := golden.Load(t, module)
	c := golden.Named(t, cases, "rules.earnings_session")
	var moments []time.Time
	c.Decode(t, &moments)
	var got []any
	for _, m := range moments {
		if session := rules.EarningsSession(m); session != nil {
			got = append(got, session.Format(time.DateOnly))
		} else {
			got = append(got, nil)
		}
	}
	c.Check(t, got)

	c = golden.Named(t, cases, "rules.filing_session")
	var filings []filingInput
	c.Decode(t, &filings)
	var sessions []string
	for _, f := range filings {
		sessions = append(sessions, rules.FilingSession(f.filing(t)).Format(time.DateOnly))
	}
	c.Check(t, sessions)
}
