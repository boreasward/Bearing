package repository

import (
	"errors"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
)

// The inserts keyed by request_id return the original row when the request is replayed.

// replayable runs an INSERT ... ON CONFLICT DO NOTHING RETURNING and, when nothing was inserted, reads the row that
// already holds the request id.
func replayable[T any](tx *gorm.DB, insert string, args []any, existing, requestID string) (T, error) {
	var zero T
	row, err := one[T](tx, insert, args...)
	if err == nil && row == nil {
		row, err = one[T](tx, existing, requestID)
	}
	if err != nil {
		return zero, err
	}
	if row == nil {
		return zero, errors.New("the row of request " + requestID + " is gone")
	}
	return *row, nil
}

const cashFlowReturning = "id, request_id, kind, amount, effective_at, note, created_at"

// InsertCashFlow records a cash flow; the returned row has no voided_at, as Python's insert has none.
func InsertCashFlow(tx *gorm.DB, requestID, kind string, amount decimal.Decimal, effective time.Time, note string) (model.CashFlowRow, error) {
	return replayable[model.CashFlowRow](tx,
		"INSERT INTO v3_cash_flows (request_id, kind, amount, effective_at, note) VALUES (?, ?, ?, ?, ?) "+
			"ON CONFLICT (request_id) DO NOTHING RETURNING "+cashFlowReturning,
		[]any{requestID, kind, basis.PyString(amount), effective, note},
		"SELECT "+cashFlowReturning+" FROM v3_cash_flows WHERE request_id = ?", requestID)
}

// CashFlow is the cash flow with the id, or nil.
func CashFlow(tx *gorm.DB, id int64) (*model.CashFlow, error) {
	return one[model.CashFlow](tx, "SELECT "+cashFlowSelect+cashFlowJoin+" WHERE c.id = ?", id)
}

// InsertEquity records a reconciliation.
func InsertEquity(tx *gorm.DB, requestID string, asOf basis.Date, equity decimal.Decimal, note string) (model.Equity, error) {
	return replayable[model.Equity](tx,
		"INSERT INTO v3_equity (request_id, as_of, equity, note) VALUES (?, ?, ?, ?) "+
			"ON CONFLICT (request_id) DO NOTHING RETURNING "+equityColumns,
		[]any{requestID, asOf, basis.PyString(equity), note},
		"SELECT "+equityColumns+" FROM v3_equity WHERE request_id = ?", requestID)
}

// Trade is the trade with the id, or nil.
func Trade(tx *gorm.DB, id int64) (*model.Trade, error) {
	return one[model.Trade](tx, "SELECT "+tradeSelect+tradeVoidJoin+" WHERE t.id = ?", id)
}

// VoidByRequest is the void recorded under the request id, or nil.
func VoidByRequest(tx *gorm.DB, requestID string) (*model.Void, error) {
	return one[model.Void](tx, "SELECT "+voidColumns+" FROM v3_voids WHERE request_id = ?", requestID)
}

// IsVoided reports whether the record already has a void.
func IsVoided(tx *gorm.DB, kind string, targetID int64) (bool, error) {
	row, err := one[model.Void](tx, "SELECT "+voidColumns+" FROM v3_voids WHERE kind = ? AND target_id = ? LIMIT 1", kind, targetID)
	return row != nil, err
}

// InsertVoid records a void.
func InsertVoid(tx *gorm.DB, requestID, kind string, targetID int64, reason string) (model.Void, error) {
	return replayable[model.Void](tx,
		"INSERT INTO v3_voids (request_id, kind, target_id, reason) VALUES (?, ?, ?, ?) "+
			"ON CONFLICT (request_id) DO NOTHING RETURNING "+voidColumns,
		[]any{requestID, kind, targetID, reason},
		"SELECT "+voidColumns+" FROM v3_voids WHERE request_id = ?", requestID)
}

// ActivePlan is the one valid plan (pending or open) of a ticker, or nil.
func ActivePlan(tx *gorm.DB, ticker string) (*model.Plan, error) {
	return one[model.Plan](tx, "SELECT "+planColumns+
		" FROM v3_plans WHERE ticker = ? AND status IN ('pending', 'open') ORDER BY id DESC LIMIT 1", ticker)
}

// Field is one column of a plan update.
type Field struct {
	Column string // a column name of v3_plans, written by this package's callers only
	Value  any    // jsonb columns take their JSON text as string
}

var jsonColumns = map[string]bool{"sizing": true, "warnings": true, "outcome": true, "target_sources": true, "signal_kinds": true}

// UpdatePlan changes the plan's current values and refreshes updated_at.
func UpdatePlan(tx *gorm.DB, id int64, fields ...Field) (model.Plan, error) {
	sets := make([]string, 0, len(fields)+1)
	args := make([]any, 0, len(fields)+1)
	for _, f := range fields {
		set := `"` + f.Column + `" = ?`
		if jsonColumns[f.Column] {
			set += "::jsonb"
		}
		sets, args = append(sets, set), append(args, f.Value)
	}
	row, err := one[model.Plan](tx, "UPDATE v3_plans SET "+strings.Join(sets, ", ")+
		", updated_at = clock_timestamp() WHERE id = ? RETURNING "+planColumns, append(args, id)...)
	if err != nil {
		return model.Plan{}, err
	}
	if row == nil {
		return model.Plan{}, gorm.ErrRecordNotFound
	}
	return *row, nil
}

const eventColumns = "id, plan_id, session, event, reason, before, after, source, refs, created_at"

// InsertEvent appends a change record. before, after and refs are JSON texts. A host record that is already there for
// the plan, session and event returns nil.
func InsertEvent(tx *gorm.DB, e model.PlanEvent) (*model.PlanEvent, error) {
	return one[model.PlanEvent](tx,
		"INSERT INTO v3_plan_events (plan_id, session, event, reason, before, after, source, refs) "+
			"VALUES (?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?::jsonb) "+
			"ON CONFLICT (plan_id, session, event) WHERE source = 'host' DO NOTHING RETURNING "+eventColumns,
		e.PlanID, e.Session, e.Event, e.Reason, string(e.Before), string(e.After), e.Source, string(e.Refs))
}
