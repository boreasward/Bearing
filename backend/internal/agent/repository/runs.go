package repository

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
)

// v3_runs belongs to the research domain and is read directly here (see OWNERSHIP.md).
const runColumns = "run_id, session, status, market"

// RunByID is the daily run a brief was written from, or nil.
func RunByID(tx *gorm.DB, runID string) (*model.Run, error) {
	return one[model.Run](tx, "SELECT "+runColumns+" FROM v3_runs WHERE run_id = ?", runID)
}

// LatestOKRun is the latest successful daily run, the trading session the pages and the chats read; nil when none.
func LatestOKRun(tx *gorm.DB) (*model.Run, error) {
	return one[model.Run](tx, "SELECT "+runColumns+" FROM v3_runs WHERE status = 'ok' ORDER BY created_at DESC, id DESC LIMIT 1")
}
