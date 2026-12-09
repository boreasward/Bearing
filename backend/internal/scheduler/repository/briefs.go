// Package repository is the daily job's SQL: it writes v3_briefs and reads v3_settings (facts/plan_repo.py).
package repository

import (
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/scheduler/model"
)

const briefColumns = "id, session, status, pushed_error_at, pushed_final_at, pushed_weekly_at"

// BriefRow is a day's brief as a run writes it. What a run does not give is emptied again (final_md, summary,
// agenda, usage, elapsed_seconds), the pushed_* times never.
type BriefRow struct {
	Session                  basis.Date
	RunID, Status, DraftMD   string
	Error                    *string
	Runtime, Provider, Model *string
}

// UpsertBrief writes the session's one brief row.
func UpsertBrief(tx *gorm.DB, row BriefRow) (model.Brief, error) {
	return one(tx, "INSERT INTO v3_briefs (session, run_id, status, error, draft_md, final_md, summary, agenda, runtime, "+
		"provider, model, usage, elapsed_seconds) VALUES (?, ?, ?, ?, ?, NULL, NULL, '{}'::jsonb, ?, ?, ?, '{}'::jsonb, NULL) "+
		"ON CONFLICT (session) DO UPDATE SET run_id = EXCLUDED.run_id, status = EXCLUDED.status, error = EXCLUDED.error, "+
		"draft_md = EXCLUDED.draft_md, final_md = EXCLUDED.final_md, summary = EXCLUDED.summary, agenda = EXCLUDED.agenda, "+
		"runtime = EXCLUDED.runtime, provider = EXCLUDED.provider, model = EXCLUDED.model, usage = EXCLUDED.usage, "+
		"elapsed_seconds = EXCLUDED.elapsed_seconds, updated_at = clock_timestamp() RETURNING "+briefColumns,
		row.Session, row.RunID, row.Status, row.Error, row.DraftMD, row.Runtime, row.Provider, row.Model)
}

// BriefFields are columns to change, by name. agenda and usage are JSON text, elapsed_seconds seconds as a number.
type BriefFields map[string]any

// updatable are the columns a run changes after the upsert, with the cast of their parameter.
var updatable = map[string]string{
	"status": "", "error": "", "final_md": "", "agenda": "::jsonb", "usage": "::jsonb", "elapsed_seconds": "::float8",
	"weekly_md": "", "pushed_error_at": "", "pushed_final_at": "", "pushed_weekly_at": "",
}

// UpdateBrief changes only the columns given and returns the row.
func UpdateBrief(tx *gorm.DB, session basis.Date, fields BriefFields) (model.Brief, error) {
	names := make([]string, 0, len(fields))
	for name := range fields {
		if _, ok := updatable[name]; !ok {
			return model.Brief{}, fmt.Errorf("v3_briefs: %q is not a column the daily job changes", name)
		}
		names = append(names, name)
	}
	slices.Sort(names)
	set, args := []string{}, []any{}
	for _, name := range names {
		set = append(set, name+" = ?"+updatable[name])
		args = append(args, fields[name])
	}
	set = append(set, "updated_at = clock_timestamp()")
	return one(tx, "UPDATE v3_briefs SET "+strings.Join(set, ", ")+" WHERE session = ? RETURNING "+briefColumns,
		append(args, session)...)
}

func one(tx *gorm.DB, query string, args ...any) (model.Brief, error) {
	var rows []model.Brief
	if err := tx.Raw(query, args...).Scan(&rows).Error; err != nil {
		return model.Brief{}, fmt.Errorf("v3_briefs: %w", err)
	}
	if len(rows) != 1 {
		return model.Brief{}, fmt.Errorf("v3_briefs: %d rows", len(rows))
	}
	return rows[0], nil
}
