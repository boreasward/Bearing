package repository

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// LatestSession is the trading session of the latest successful daily run (v3_runs, written by the research domain; read
// directly, see OWNERSHIP.md), or nil when there is no run.
func LatestSession(tx *gorm.DB) (*basis.Date, error) {
	row, err := one[struct{ Session basis.Date }](tx,
		"SELECT session FROM v3_runs WHERE status = 'ok' ORDER BY created_at DESC, id DESC LIMIT 1")
	if err != nil || row == nil {
		return nil, err
	}
	return &row.Session, nil
}
