package repository

import (
	"database/sql"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// StoreMacro appends observations; the same date with a different value appends a revision.
func StoreMacro(conn *gorm.DB, series string, rows []model.Macro, now time.Time) (model.BarCounts, error) {
	var counts model.BarCounts
	for _, row := range rows {
		var latest *decimal.Decimal
		err := each(conn, func(r *sql.Rows) error {
			latest = &decimal.Decimal{}
			return r.Scan(latest)
		}, "SELECT value FROM macro_observations WHERE series_id = ? AND obs_date = ? ORDER BY fetched_at DESC LIMIT 1",
			series, row.Date)
		if err != nil {
			return counts, err
		}
		if latest != nil && latest.Equal(row.Value) {
			counts.Unchanged++
			continue
		}
		err = conn.Exec("INSERT INTO macro_observations (series_id, obs_date, value, fetched_at) VALUES (?, ?, ?, ?)",
			series, row.Date, row.Value, now).Error
		if err != nil {
			return counts, err
		}
		counts.Inserted++
	}
	return counts, nil
}

// LatestMacroDates is, per series, the newest observation date known by cutoff.
func LatestMacroDates(conn *gorm.DB, series []string, cutoff time.Time) (map[string]time.Time, error) {
	return latestTimes(conn, "SELECT series_id, max(obs_date) FROM macro_observations "+
		"WHERE series_id = ANY(?::text[]) AND fetched_at <= ? GROUP BY series_id", textArray(series), cutoff)
}
