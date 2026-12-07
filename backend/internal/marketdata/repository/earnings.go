package repository

import (
	"database/sql"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// LatestEarnings is the newest answer known by cutoff, nil when there is none.
func LatestEarnings(conn *gorm.DB, ticker string, cutoff time.Time) (*model.Earnings, error) {
	var out *model.Earnings
	err := each(conn, func(r *sql.Rows) error {
		out = &model.Earnings{}
		return r.Scan(&out.ID, &out.Date, &out.Status, &out.FetchedAt)
	}, "SELECT id::text, earnings_date, status, fetched_at FROM earnings_dates WHERE ticker = ? AND fetched_at <= ? "+
		"ORDER BY fetched_at DESC, created_at DESC LIMIT 1", strings.ToUpper(ticker), cutoff)
	return out, err
}

// StoreEarnings appends only when the answer changed.
func StoreEarnings(conn *gorm.DB, ticker string, row model.Earnings, now time.Time, source string) (
	model.EarningsStored, error) {
	latest, err := LatestEarnings(conn, ticker, now)
	if err != nil {
		return model.EarningsStored{}, err
	}
	if latest != nil && latest.Status == row.Status && sameDay(latest.Date, row.Date) {
		return model.EarningsStored{Status: "unchanged", ID: latest.ID}, nil
	}
	out := model.EarningsStored{Status: "inserted"}
	err = each(conn, func(r *sql.Rows) error { return r.Scan(&out.ID) },
		"INSERT INTO earnings_dates (ticker, earnings_date, status, fetched_at, source) VALUES (?, ?, ?, ?, ?) "+
			"RETURNING id::text", strings.ToUpper(ticker), row.Date, row.Status, now, source)
	return out, err
}

func sameDay(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Format(time.DateOnly) == b.Format(time.DateOnly)
}
