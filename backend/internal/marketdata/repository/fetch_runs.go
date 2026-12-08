package repository

import (
	"database/sql"
	"encoding/json"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// InsertFetchRun appends one fetch-run row and returns it with the id and created_at the database set.
func InsertFetchRun(conn *gorm.DB, row model.FetchRun) (model.FetchRun, error) {
	if row.Failures == nil {
		row.Failures = []model.Failure{}
	}
	if row.Detail == nil {
		row.Detail = map[string]any{}
	}
	failures, err := json.Marshal(row.Failures)
	if err != nil {
		return row, err
	}
	detail, err := json.Marshal(row.Detail)
	if err != nil {
		return row, err
	}
	err = each(conn, func(r *sql.Rows) error { return r.Scan(&row.ID, &row.CreatedAt) },
		"INSERT INTO data_fetch_runs (family, job, trigger, run_id, scope, ticker, session, status, target_count, "+
			"ok_count, failures, detail, started_at, finished_at) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?) RETURNING id, created_at",
		row.Family, row.Job, row.Trigger, row.RunID, row.Scope, row.Ticker, row.Session, row.Status, row.TargetCount,
		row.OKCount, string(failures), string(detail), row.StartedAt, row.FinishedAt)
	return row, err
}
