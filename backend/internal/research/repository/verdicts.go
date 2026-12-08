package repository

import (
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
)

// Verdict is a v3_verdicts row as save_verdict answers it.
type Verdict struct {
	ID           int64           `json:"id"`
	Session      basis.Date      `json:"session"`
	Ticker       string          `json:"ticker"`
	Verdict      string          `json:"verdict"`
	Reasons      string          `json:"reasons"`
	Counter      string          `json:"counter"`
	Refs         json.RawMessage `json:"refs"`
	Origin       string          `json:"origin"`
	AgentSession string          `json:"agent_session"`
	CreatedAt    basis.Instant   `json:"created_at"`
	UpdatedAt    basis.Instant   `json:"updated_at"`
}

// NewVerdict is the second look at one stock on one session.
type NewVerdict struct {
	Session      time.Time
	Ticker       string
	Verdict      string
	Reasons      string
	Counter      string
	Refs         []string
	Origin       string
	AgentSession string
}

// UpsertVerdict is facts.repo.upsert_verdict: one verdict a session and stock, the later one replaces the earlier.
func UpsertVerdict(conn *gorm.DB, row NewVerdict) (Verdict, error) {
	refs, err := listJSON(row.Refs)
	if err != nil {
		return Verdict{}, err
	}
	saved, err := one(conn, func(rows scanner) (Verdict, error) {
		var v Verdict
		var session, created, updated time.Time
		var stored []byte
		err := rows.Scan(&v.ID, &session, &v.Ticker, &v.Verdict, &v.Reasons, &v.Counter, &stored, &v.Origin,
			&v.AgentSession, &created, &updated)
		v.Session, v.CreatedAt, v.UpdatedAt = basis.DateOf(session), basis.InstantOf(created), basis.InstantOf(updated)
		v.Refs = raw(stored)
		return v, err
	}, "INSERT INTO v3_verdicts (session, ticker, verdict, reasons, counter, refs, origin, agent_session) "+
		"VALUES (?, ?, ?, ?, ?, ?::jsonb, ?, ?) "+
		"ON CONFLICT (session, ticker) DO UPDATE SET verdict = EXCLUDED.verdict, reasons = EXCLUDED.reasons, "+
		"counter = EXCLUDED.counter, refs = EXCLUDED.refs, origin = EXCLUDED.origin, "+
		"agent_session = EXCLUDED.agent_session, updated_at = clock_timestamp() "+
		"RETURNING id, session, ticker, verdict, reasons, counter, refs, origin, agent_session, created_at, updated_at",
		row.Session, row.Ticker, row.Verdict, row.Reasons, row.Counter, refs, row.Origin, row.AgentSession)
	if err != nil {
		return Verdict{}, err
	}
	if saved == nil {
		return Verdict{}, errors.New("the upsert of a verdict returned no row")
	}
	return *saved, nil
}

// SettleSignals is checkup_repo.set_outcome without a plan: it settles the day's buy signals of one stock that are
// still open (no outcome, or unprocessed).
func SettleSignals(conn *gorm.DB, ticker string, session time.Time, outcome, reason string) error {
	return conn.Exec("UPDATE v3_signals SET outcome = ?, outcome_reason = ?, plan_id = NULL "+
		"WHERE ticker = ? AND session = ? AND kind = ANY(?::text[]) AND (outcome IS NULL OR outcome = 'unprocessed')",
		outcome, reason, ticker, session, textArray(signals.BuyKinds)).Error
}
