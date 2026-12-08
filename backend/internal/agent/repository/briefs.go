package repository

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

const briefColumns = "session, run_id, status, error, draft_md, final_md, runtime, provider, model, usage, " +
	"elapsed_seconds, pushed_error_at, pushed_final_at"

// Briefs lists recent briefs, newest session first.
func Briefs(tx *gorm.DB, limit int64) ([]model.Brief, error) {
	return all[model.Brief](tx, "SELECT "+briefColumns+" FROM v3_briefs ORDER BY session DESC LIMIT ?", limit)
}

// Brief is the brief of a session, or nil.
func Brief(tx *gorm.DB, session basis.Date) (*model.Brief, error) {
	return one[model.Brief](tx, "SELECT "+briefColumns+" FROM v3_briefs WHERE session = ?", session)
}
