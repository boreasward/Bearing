package service

import (
	"encoding/json"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// AccountStrip is the account line of the today page: amounts to the cent.
type AccountStrip struct {
	Cash          *basis.Dec      `json:"cash"`
	Equity        *basis.Dec      `json:"equity"`
	UnrealizedPnl basis.Dec       `json:"unrealized_pnl"`
	RealizedPnl   basis.Dec       `json:"realized_pnl"`
	CashNegative  bool            `json:"cash_negative"`
	Notes         []string        `json:"notes"`
	Exposure      ExposurePayload `json:"exposure"`
}

// TodayCounts are the numbers beside the page's sections.
type TodayCounts struct {
	Actions  int `json:"actions"`
	Holdings int `json:"holdings"`
	Pending  int `json:"pending"`
	Signals  int `json:"signals"`
}

// Today is the body of GET /api/today. Session is nil before the first run.
type Today struct {
	Session  *basis.Date       `json:"session"`
	CutoffAt string            `json:"cutoff_at"` // the process clock, always +00:00 (never the database session's zone)
	Actions  []TodayAction     `json:"actions"`
	Signals  []json.RawMessage `json:"signals"`
	Counts   TodayCounts       `json:"counts"`
	Account  AccountStrip      `json:"account"`
}

func moneyOrNil(d *decimal.Decimal) *basis.Dec {
	if d == nil {
		return nil
	}
	out := basis.MoneyValue(*d)
	return &out
}

func accountStrip(tx *gorm.DB, env Env) (AccountStrip, error) {
	book, err := ReadBook(tx, env)
	if err != nil {
		return AccountStrip{}, err
	}
	view, err := accountView(tx, env, book)
	if err != nil {
		return AccountStrip{}, err
	}
	unrealized := basis.Zero()
	for _, p := range book.View.Positions {
		if p.UnrealizedPnl != nil {
			unrealized = basis.Add(unrealized, *p.UnrealizedPnl)
		}
	}
	notes := book.View.Notes
	if notes == nil {
		notes = []string{}
	}
	return AccountStrip{
		Cash: moneyOrNil(book.View.Cash), Equity: moneyOrNil(book.View.Equity),
		UnrealizedPnl: basis.MoneyValue(unrealized), RealizedPnl: basis.MoneyValue(book.View.RealizedPnl),
		CashNegative: book.View.CashNegative, Notes: notes, Exposure: exposureOf(env, view, book).Payload(),
	}, nil
}

// ReadToday assembles the page from the current state. withRun false is the page before any run: nothing to do, and the
// account without closes (env.Session is the zero date, before every bar). signals are the research service's.
func ReadToday(tx *gorm.DB, env Env, withRun bool, signals []json.RawMessage) (Today, error) {
	out := Today{CutoffAt: basis.Isoformat(env.CutoffAt.UTC()), Actions: []TodayAction{}, Signals: signals}
	if out.Signals == nil {
		out.Signals = []json.RawMessage{}
	}
	if withRun {
		out.Session = &env.Session
		actions, err := PlanActions(tx, env)
		if err != nil {
			return Today{}, err
		}
		for _, a := range actions {
			if a.Kind != "hold" {
				out.Actions = append(out.Actions, a)
			}
		}
	}
	out.Counts = TodayCounts{Actions: len(out.Actions), Signals: len(out.Signals)}
	for status, count := range map[string]*int{"open": &out.Counts.Holdings, "pending": &out.Counts.Pending} {
		plans, err := repository.PlansByStatus(tx, []string{status}, 0)
		if err != nil {
			return Today{}, err
		}
		*count = len(plans)
	}
	var err error
	if out.Account, err = accountStrip(tx, env); err != nil {
		return Today{}, err
	}
	return out, nil
}
