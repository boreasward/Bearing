package repository

// The ledger and the stored brief, read only: the portfolio and agent services own these tables.

import (
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/research/model"
)

// Trades are the ledger's trades oldest first, optionally one ticker's ("" is all); VoidedAt is the void's time.
func Trades(conn *gorm.DB, ticker string) ([]model.Trade, error) {
	where, args := "", []any{}
	if ticker != "" {
		where, args = " WHERE t.ticker = ?", []any{ticker}
	}
	return all(conn, func(rows scanner) (model.Trade, error) {
		var t model.Trade
		err := rows.Scan(&t.ID, &t.Ticker, &t.Side, &t.Quantity, &t.Price, &t.Fee, &t.ExecutedAt, &t.PlanID, &t.Note,
			&t.VoidedAt)
		return t, err
	}, "SELECT t.id, t.ticker, t.side, t.quantity, t.price, t.fee, t.executed_at, t.plan_id, t.note, v.created_at "+
		"FROM v3_trades t LEFT JOIN v3_voids v ON v.kind = 'trade' AND v.target_id = t.id"+where+
		" ORDER BY t.executed_at, t.id", args...)
}

// CashFlows are every cash flow with its void, effective_at first.
func CashFlows(conn *gorm.DB) ([]model.CashFlow, error) {
	return all(conn, func(rows scanner) (model.CashFlow, error) {
		var f model.CashFlow
		err := rows.Scan(&f.ID, &f.Kind, &f.Amount, &f.EffectiveAt, &f.Note, &f.VoidedAt)
		return f, err
	}, "SELECT c.id, c.kind, c.amount, c.effective_at, c.note, v.created_at FROM v3_cash_flows c "+
		"LEFT JOIN v3_voids v ON v.kind = 'cash_flow' AND v.target_id = c.id ORDER BY c.effective_at, c.id")
}

// LatestEquity is the newest reported equity by as_of, then id, or nil.
func LatestEquity(conn *gorm.DB) (*model.Equity, error) {
	return one(conn, func(rows scanner) (model.Equity, error) {
		var e model.Equity
		err := rows.Scan(&e.ID, &e.AsOf, &e.Equity)
		return e, err
	}, "SELECT id, as_of, equity FROM v3_equity ORDER BY as_of DESC, id DESC LIMIT 1")
}

// Brief is the stored brief of a session, or nil.
func Brief(conn *gorm.DB, session time.Time) (*model.Brief, error) {
	return one(conn, func(rows scanner) (model.Brief, error) {
		var b model.Brief
		var agenda, usage []byte
		err := rows.Scan(&b.Session, &b.RunID, &b.Status, &b.Error, &agenda, &b.Summary, &b.Runtime, &b.Provider,
			&b.Model, &usage, &b.ElapsedSeconds)
		b.Agenda, b.Usage = raw(agenda), raw(usage)
		return b, err
	}, "SELECT session, run_id, status, error, agenda, summary, runtime, provider, model, usage, elapsed_seconds "+
		"FROM v3_briefs WHERE session = ?", session)
}
