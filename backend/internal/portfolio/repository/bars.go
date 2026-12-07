package repository

import (
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
)

// BarLimit is the default number of dates ReadBars returns.
const BarLimit = 260

var newYork = func() *time.Location {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		panic(err)
	}
	return loc
}()

// ReadBars is data.repo.read_bars: the latest revision per date known by cutoff, oldest first, at most limit dates up to
// end.
func ReadBars(tx *gorm.DB, ticker string, end basis.Date, cutoff time.Time, limit int) ([]model.Bar, error) {
	rows, err := all[model.Bar](tx,
		"SELECT DISTINCT ON (price_date) id, price_date, open, high, low, close, volume FROM price_bars "+
			"WHERE ticker = ? AND price_date <= ? AND fetched_at <= ? ORDER BY price_date DESC, revision DESC LIMIT ?",
		strings.ToUpper(ticker), end, cutoff, limit)
	if err != nil {
		return nil, err
	}
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows, nil
}

// SplitEvents is data.repo.split_events: the splits already folded into the bars read at cutoff.
func SplitEvents(tx *gorm.DB, ticker string, cutoff time.Time) ([]basis.Split, error) {
	rows, err := all[struct {
		PriceDate   basis.Date
		SplitFactor decimal.Decimal
	}](tx,
		"SELECT price_date, split_factor FROM (SELECT DISTINCT ON (price_date) price_date, split_factor "+
			"FROM price_bars WHERE ticker = ? AND fetched_at <= ? AND price_date <= ? ORDER BY price_date, revision DESC) latest "+
			"WHERE split_factor <> 1 ORDER BY price_date",
		strings.ToUpper(ticker), cutoff, basis.DateOf(cutoff.In(newYork)))
	if err != nil {
		return nil, err
	}
	splits := make([]basis.Split, len(rows))
	for i, row := range rows {
		splits[i] = basis.Split{Day: row.PriceDate.Time(), Factor: row.SplitFactor}
	}
	return splits, nil
}
