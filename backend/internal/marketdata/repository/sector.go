package repository

import (
	"database/sql"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// InsertSector appends an answer; the adapter decides whether it differs from the prior one.
func InsertSector(conn *gorm.DB, row model.Sector) (int64, error) {
	var id int64
	err := each(conn, func(r *sql.Rows) error { return r.Scan(&id) },
		`INSERT INTO sector_classifications (ticker, sic, sic_description, "group", source, fetched_at) `+
			"VALUES (?, ?, ?, ?, ?, ?) RETURNING id",
		strings.ToUpper(row.Ticker), row.SIC, row.SICDescription, row.Group, row.Source, row.FetchedAt)
	return id, err
}

// LatestSectors is, per ticker, the newest answer known by cutoff.
func LatestSectors(conn *gorm.DB, tickers []string, cutoff time.Time) (map[string]model.Sector, error) {
	out := map[string]model.Sector{}
	err := each(conn, func(r *sql.Rows) error {
		var s model.Sector
		if err := r.Scan(&s.Ticker, &s.SIC, &s.SICDescription, &s.Group, &s.Source, &s.FetchedAt); err != nil {
			return err
		}
		out[s.Ticker] = s
		return nil
	}, `SELECT DISTINCT ON (ticker) ticker, sic, sic_description, "group", source, fetched_at `+
		"FROM sector_classifications WHERE ticker = ANY(?::text[]) AND fetched_at <= ? "+
		"ORDER BY ticker, fetched_at DESC, id DESC", upper(tickers), cutoff)
	return out, err
}
