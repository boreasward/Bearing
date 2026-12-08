package repository

import (
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Earnings is an answer about a company's next earnings date (marketdata's table, read only).
type Earnings struct {
	Status       string
	EarningsDate *basis.Date
}

// LatestEarnings is data.repo.latest_earnings: the newest answer known by cutoff, or nil.
func LatestEarnings(tx *gorm.DB, ticker string, cutoff time.Time) (*Earnings, error) {
	return one[Earnings](tx,
		"SELECT status, earnings_date FROM earnings_dates WHERE ticker = ? AND fetched_at <= ? "+
			"ORDER BY fetched_at DESC, created_at DESC LIMIT 1", strings.ToUpper(ticker), cutoff)
}
