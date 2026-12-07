package repository

import (
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/research/model"
)

const runColumns = "id, run_id, session, trigger, status, error, market, factors, coverage, holdings, dropped, " +
	"draft_md, started_at, finished_at, created_at"

// RunBodies are the jsonb columns of a run to insert; nil is stored as an empty object or list.
type RunBodies struct {
	Market, Factors, Coverage any // objects
	Holdings, Dropped         any // lists
}

func readRun(rows scanner) (model.Run, error) {
	var r model.Run
	var market, factors, coverage, holdings, dropped []byte
	err := rows.Scan(&r.ID, &r.RunID, &r.Session, &r.Trigger, &r.Status, &r.Error, &market, &factors, &coverage,
		&holdings, &dropped, &r.DraftMD, &r.StartedAt, &r.FinishedAt, &r.CreatedAt)
	r.Market, r.Factors, r.Coverage = raw(market), raw(factors), raw(coverage)
	r.Holdings, r.Dropped = raw(holdings), raw(dropped)
	return r, err
}

// InsertRun appends a run (row's own jsonb fields are not read; bodies carries them).
func InsertRun(conn *gorm.DB, row model.Run, bodies RunBodies) (model.Run, error) {
	args := []any{row.RunID, row.Session, row.Trigger, row.Status, row.Error}
	for i, value := range []any{bodies.Market, bodies.Factors, bodies.Coverage, bodies.Holdings, bodies.Dropped} {
		encode := objectJSON
		if i >= 3 {
			encode = listJSON
		}
		text, err := encode(value)
		if err != nil {
			return model.Run{}, fmt.Errorf("v3_runs: %w", err)
		}
		args = append(args, text)
	}
	args = append(args, row.DraftMD, row.StartedAt, row.FinishedAt)
	saved, err := one(conn, readRun, "INSERT INTO v3_runs (run_id, session, trigger, status, error, market, factors, "+
		"coverage, holdings, dropped, draft_md, started_at, finished_at) VALUES (?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, "+
		"?::jsonb, ?::jsonb, ?::jsonb, ?, ?, ?) RETURNING "+runColumns, args...)
	if err != nil {
		return model.Run{}, err
	}
	return *saved, nil
}

// LatestRun is the latest run of that trading session; without one, the latest run overall.
func LatestRun(conn *gorm.DB, session *time.Time) (*model.Run, error) {
	where, args := "", []any{}
	if session != nil {
		where, args = " WHERE session = ?", []any{*session}
	}
	return one(conn, readRun, "SELECT "+runColumns+" FROM v3_runs"+where+" ORDER BY created_at DESC, id DESC LIMIT 1",
		args...)
}

// PreviousOKRun is the latest ok run of a trading session strictly before `before`.
func PreviousOKRun(conn *gorm.DB, before time.Time) (*model.Run, error) {
	return one(conn, readRun, "SELECT "+runColumns+" FROM v3_runs WHERE status = 'ok' AND session < ? "+
		"ORDER BY session DESC, created_at DESC, id DESC LIMIT 1", before)
}

// MigrationRecorded reports whether filename is in the migration ledger; a database without the ledger is not
// migrated. Read only.
func MigrationRecorded(conn *gorm.DB, filename string) (bool, error) {
	var found bool
	if err := conn.Raw("SELECT to_regclass('schema_migrations') IS NOT NULL").Row().Scan(&found); err != nil || !found {
		return false, err
	}
	err := conn.Raw("SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE filename = ?)", filename).Row().Scan(&found)
	return found, err
}
