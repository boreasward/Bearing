package repository

import (
	"errors"
	"fmt"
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

// loadable refuses an instant psycopg could not read back from the row just written: in the zone of the database
// session its year is not one of 1 to 9999. The transaction is rolled back, as Python's is. The text is Postgres's own.
func loadable(tx *gorm.DB, at basis.Instant) error {
	var texts []string
	err := tx.Raw("SELECT t::text FROM (SELECT ?::timestamptz AS t) AS stored "+
		"WHERE extract(year FROM t) NOT BETWEEN 1 AND 9999", at).Scan(&texts).Error
	if err != nil || len(texts) == 0 {
		return err
	}
	kind := "too large (after year 10K)"
	if strings.HasSuffix(texts[0], "BC") {
		kind = "too small (before year 1)"
	}
	return fmt.Errorf("timestamp %s: '%s'", kind, texts[0])
}

const cashFlowReturning = "id, request_id, kind, amount, effective_at, note, created_at"

// InsertCashFlow records a cash flow; the returned row has no voided_at, as Python's insert has none.
func InsertCashFlow(tx *gorm.DB, requestID, kind string, amount decimal.Decimal, effective time.Time, note string) (model.CashFlowRow, error) {
	row, err := replayable[model.CashFlowRow](tx,
		"INSERT INTO v3_cash_flows (request_id, kind, amount, effective_at, note) VALUES (?, ?, ?, ?, ?) "+
			"ON CONFLICT (request_id) DO NOTHING RETURNING "+cashFlowReturning,
		[]any{requestID, kind, basis.PyString(amount), effective, note},
		"SELECT "+cashFlowReturning+" FROM v3_cash_flows WHERE request_id = ?", requestID)
	if err == nil {
		err = loadable(tx, row.EffectiveAt)
	}
	return row, err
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

// tradeColumns are the table's own columns, as the insert and the replay lookup return them.
const tradeColumns = "id, request_id, ticker, side, quantity, price, fee, executed_at, plan_id, note, voided_at, created_at"

// TradeByRequest is the trade already recorded under the request id, or nil.
func TradeByRequest(tx *gorm.DB, requestID string) (*model.Trade, error) {
	return one[model.Trade](tx, "SELECT "+tradeColumns+" FROM v3_trades WHERE request_id = ?", requestID)
}

// NewTrade is a trade to record.
type NewTrade struct {
	RequestID  string
	Ticker     string
	Side       string
	Quantity   decimal.Decimal
	Price      decimal.Decimal
	Fee        decimal.Decimal
	ExecutedAt time.Time
	PlanID     *int64
	Note       string
}

// InsertTrade records a trade.
func InsertTrade(tx *gorm.DB, t NewTrade) (model.Trade, error) {
	row, err := replayable[model.Trade](tx,
		"INSERT INTO v3_trades (request_id, ticker, side, quantity, price, fee, executed_at, plan_id, note) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (request_id) DO NOTHING RETURNING "+tradeColumns,
		[]any{t.RequestID, t.Ticker, t.Side, basis.PyString(t.Quantity), basis.PyString(t.Price), basis.PyString(t.Fee),
			t.ExecutedAt, t.PlanID, t.Note},
		"SELECT "+tradeColumns+" FROM v3_trades WHERE request_id = ?", t.RequestID)
	if err == nil {
		err = loadable(tx, row.ExecutedAt)
	}
	return row, err
}

// NewPlan is an adopted plan to record: the columns that are not fixed by being adopted. The level fields are nil
// without bars to take them from; TargetSources is JSON text.
type NewPlan struct {
	Session, ValidFrom, ValidUntil                            basis.Date
	Ticker, Thesis, AgentSession                              string
	EntryLow, EntryHigh, Stop, Target1, Target2, Target3, Atr *string
	TargetSources                                             *string
	MaxHoldSessions                                           int
}

// InsertAdoptedPlan records an open plan the host made for a buy that had none.
func InsertAdoptedPlan(tx *gorm.DB, p NewPlan) (model.Plan, error) {
	row, err := one[model.Plan](tx,
		"INSERT INTO v3_plans (session, ticker, origin, entry_type, entry_low, entry_high, stop, target1, initial_stop, "+
			"atr, levels_source, max_hold_sessions, valid_from, valid_until, sizing, warnings, thesis, invalidation, counter, "+
			`refs, agent_session, status, kind, "trailing", start_session, outcome, target2, target3, target_sources, stage) `+
			"VALUES (?, ?, 'host', 'next_open', ?, ?, ?, ?, ?, ?, 'host', ?, ?, ?, '{}'::jsonb, '[]'::jsonb, ?, '', '', "+
			"'[]'::jsonb, ?, 'open', 'adopted', false, ?, '{}'::jsonb, ?, ?, ?::jsonb, 0) RETURNING "+planColumns,
		p.Session, p.Ticker, p.EntryLow, p.EntryHigh, p.Stop, p.Target1, p.Stop, p.Atr, p.MaxHoldSessions, p.ValidFrom,
		p.ValidUntil, p.Thesis, p.AgentSession, p.Session, p.Target2, p.Target3, p.TargetSources)
	if err != nil {
		return model.Plan{}, err
	}
	if row == nil {
		return model.Plan{}, gorm.ErrRecordNotFound
	}
	return *row, nil
}

// SignalPlan is the row save_plan writes for a buy signal: a pending plan with the host's levels. The prices are
// decimal texts; Sizing, Warnings, Refs, TargetSources and SignalKinds are JSON texts.
type SignalPlan struct {
	Session, ValidFrom, ValidUntil                       basis.Date
	Ticker, Origin, EntryType                            string
	EntryLow, EntryHigh, Stop, Target1, Target2, Target3 string
	Atr                                                  string
	MaxHoldSessions                                      int
	Shares                                               *int64
	Sizing, Warnings, Refs, TargetSources, SignalKinds   string
	Thesis, Invalidation, Counter, AgentSession          string
}

// InsertSignalPlan records the plan.
func InsertSignalPlan(tx *gorm.DB, p SignalPlan) (model.Plan, error) {
	row, err := one[model.Plan](tx,
		"INSERT INTO v3_plans (session, ticker, origin, entry_type, entry_low, entry_high, stop, target1, initial_stop, "+
			"atr, levels_source, max_hold_sessions, valid_from, valid_until, shares, sizing, warnings, thesis, invalidation, "+
			`counter, refs, agent_session, status, kind, "trailing", outcome, target2, target3, target_sources, stage, `+
			"signal_kinds) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'host', ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?, ?, ?::jsonb, ?, "+
			"'pending', 'planned', false, '{}'::jsonb, ?, ?, ?::jsonb, 0, ?::jsonb) RETURNING "+planColumns,
		p.Session, p.Ticker, p.Origin, p.EntryType, p.EntryLow, p.EntryHigh, p.Stop, p.Target1, p.Stop, p.Atr,
		p.MaxHoldSessions, p.ValidFrom, p.ValidUntil, p.Shares, p.Sizing, p.Warnings, p.Thesis, p.Invalidation, p.Counter,
		p.Refs, p.AgentSession, p.Target2, p.Target3, p.TargetSources, p.SignalKinds)
	if err != nil {
		return model.Plan{}, err
	}
	if row == nil {
		return model.Plan{}, gorm.ErrRecordNotFound
	}
	return *row, nil
}
