package repository

// Cross-domain reads (OWNERSHIP.md): marketdata's tables and the watchlist, with the SQL of data/repo.py and db.py.
// Bar prices come out as the floats Python reads (float(Decimal)), so both compute from the same numbers.

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/research/model"
)

// Split is one split event of a stock.
type Split struct {
	Day    time.Time
	Factor decimal.Decimal
}

// Bars are the latest revision per date known by cutoff, oldest first, at most limit dates.
func Bars(conn *gorm.DB, ticker string, end, cutoff time.Time, limit int) ([]indicators.Bar, error) {
	bars, err := all(conn, func(rows scanner) (indicators.Bar, error) {
		var b indicators.Bar
		var open, high, low, closing, adj, factor decimal.Decimal
		err := rows.Scan(&b.ID, &b.Date, &open, &high, &low, &closing, &adj, &b.Volume, &factor)
		float := func(d decimal.Decimal) decimal.Decimal { return indicators.FromFloat(indicators.Float(d)) }
		b.Open, b.High, b.Low, b.Close = float(open), float(high), float(low), float(closing)
		b.AdjClose, b.SplitFactor = float(adj), float(factor)
		return b, err
	}, "SELECT DISTINCT ON (price_date) id, price_date, open, high, low, close, adj_close, volume, split_factor "+
		"FROM price_bars WHERE ticker = ? AND price_date <= ? AND fetched_at <= ? "+
		"ORDER BY price_date DESC, revision DESC LIMIT ?", strings.ToUpper(ticker), end, cutoff, limit)
	for i, j := 0, len(bars)-1; i < j; i, j = i+1, j-1 {
		bars[i], bars[j] = bars[j], bars[i]
	}
	return bars, err
}

// Splits are the split events known by cutoff, up to the New York date of the cutoff.
func Splits(conn *gorm.DB, ticker string, cutoff time.Time) ([]Split, error) {
	return all(conn, func(rows scanner) (Split, error) {
		var s Split
		err := rows.Scan(&s.Day, &s.Factor)
		return s, err
	}, "SELECT price_date, split_factor FROM (SELECT DISTINCT ON (price_date) price_date, split_factor "+
		"FROM price_bars WHERE ticker = ? AND fetched_at <= ? AND price_date <= ? ORDER BY price_date, revision DESC) latest "+
		"WHERE split_factor <> 1 ORDER BY price_date",
		strings.ToUpper(ticker), cutoff, calendar.Day(cutoff.In(calendar.NewYork())))
}

// Sectors are, per ticker, the newest classification known by cutoff.
func Sectors(conn *gorm.DB, tickers []string, cutoff time.Time) (map[string]model.Sector, error) {
	upper := textArray{}
	for _, t := range tickers {
		upper = append(upper, strings.ToUpper(t))
	}
	rows, err := all(conn, func(rows scanner) (model.Sector, error) {
		var s model.Sector
		err := rows.Scan(&s.Ticker, &s.SIC, &s.SICDescription, &s.Group)
		return s, err
	}, `SELECT DISTINCT ON (ticker) ticker, sic, sic_description, "group" FROM sector_classifications `+
		"WHERE ticker = ANY(?::text[]) AND fetched_at <= ? ORDER BY ticker, fetched_at DESC, id DESC", upper, cutoff)
	out := map[string]model.Sector{}
	for _, row := range rows {
		out[row.Ticker] = row
	}
	return out, err
}

// Macro is, per observation date, the newest row fetched by cutoff, oldest first, at most limit dates.
func Macro(conn *gorm.DB, series string, end, cutoff time.Time, limit int) ([]model.Macro, error) {
	rows, err := all(conn, func(rows scanner) (model.Macro, error) {
		var m model.Macro
		err := rows.Scan(&m.Date, &m.Value)
		return m, err
	}, "SELECT DISTINCT ON (obs_date) obs_date, value FROM macro_observations WHERE series_id = ? AND obs_date <= ? "+
		"AND fetched_at <= ? ORDER BY obs_date DESC, fetched_at DESC LIMIT ?", series, end, cutoff, limit)
	for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
		rows[i], rows[j] = rows[j], rows[i]
	}
	return rows, err
}

func readEarnings(rows scanner) (model.Earnings, error) {
	var e model.Earnings
	err := rows.Scan(&e.ID, &e.Date, &e.Status, &e.Source, &e.FetchedAt)
	return e, err
}

// EarningsHistory are the earnings answers known by cutoff, newest first.
func EarningsHistory(conn *gorm.DB, ticker string, cutoff time.Time, limit int) ([]model.Earnings, error) {
	return all(conn, readEarnings, "SELECT id::text, earnings_date, status, source, fetched_at FROM earnings_dates "+
		"WHERE ticker = ? AND fetched_at <= ? ORDER BY fetched_at DESC, created_at DESC LIMIT ?",
		strings.ToUpper(ticker), cutoff, limit)
}

// LatestEarnings is the newest earnings answer known by cutoff, or nil.
func LatestEarnings(conn *gorm.DB, ticker string, cutoff time.Time) (*model.Earnings, error) {
	rows, err := EarningsHistory(conn, ticker, cutoff, 1)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// Observations are the payloads of the current revision per natural key of one dataset, as known and disclosed by asOf,
// in natural-key order.
func Observations(conn *gorm.DB, securityID, dataset string, asOf time.Time) ([]json.RawMessage, error) {
	return all(conn, func(rows scanner) (json.RawMessage, error) {
		var payload []byte
		err := rows.Scan(&payload)
		return raw(payload), err
	}, "SELECT DISTINCT ON (natural_key) payload FROM us_research_observations WHERE security_id = ? AND dataset = ? "+
		"AND first_seen_at <= ? AND (disclosed_at IS NULL OR disclosed_at <= ?) ORDER BY natural_key, id DESC",
		securityID, dataset, asOf, asOf)
}

// Filings are a stock's filings dated since `since` and indexed by cutoff (created_at is when this system first stored
// them).
func Filings(conn *gorm.DB, ticker string, since, cutoff time.Time) ([]model.Filing, error) {
	return all(conn, func(rows scanner) (model.Filing, error) {
		var f model.Filing
		var items []byte
		if err := rows.Scan(&f.ID, &f.Ticker, &f.Form, &f.FilingDate, &f.AccessionNumber, &f.PrimaryDocument,
			&f.AcceptedAt, &items); err != nil || items == nil {
			return f, err
		}
		return f, json.Unmarshal(items, &f.Items)
	}, "SELECT id, ticker, form, filing_date, accession_number, primary_document, accepted_at, array_to_json(items) "+
		"FROM filings WHERE ticker = ? AND filing_date >= ? AND created_at <= ? ORDER BY filing_date, id",
		strings.ToUpper(ticker), since, cutoff)
}
