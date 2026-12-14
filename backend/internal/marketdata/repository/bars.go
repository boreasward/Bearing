package repository

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

// adjCloseTolerance is data/repo.py's ADJ_CLOSE_TOLERANCE: yfinance re-derives adj_close with ~1e-7 relative float
// noise between fetches; a real dividend adjustment is around 1e-3 or larger. Raw prices and volume compare exactly.
var adjCloseTolerance = decimal.New(1, -6)

const barColumns = "open, high, low, close, adj_close, volume, split_factor"

// RawBarDiffers reports whether the two bars differ in anything but adj_close (prices, volume, split factor; six
// places). A dividend rewrites only adj_close; a split rewrites the prices and volume of every earlier date.
func RawBarDiffers(stored, fetched model.Bar) bool {
	same := func(a, b decimal.Decimal) bool { return a.RoundBank(6).Equal(b.RoundBank(6)) }
	return !same(stored.Open, fetched.Open) || !same(stored.High, fetched.High) || !same(stored.Low, fetched.Low) ||
		!same(stored.Close, fetched.Close) || stored.Volume != fetched.Volume ||
		!same(stored.SplitFactor, fetched.SplitFactor)
}

func sameBar(stored, fetched model.Bar) bool {
	return !RawBarDiffers(stored, fetched) &&
		fetched.AdjClose.Sub(stored.AdjClose).Abs().LessThanOrEqual(stored.AdjClose.Abs().Mul(adjCloseTolerance))
}

// StoreBars appends a revision only when values differ from the latest one. Dividends rewrite historical adj_close, so
// a re-fetch after one appends new revisions for older dates; earlier revisions stay readable by cutoff.
func StoreBars(conn *gorm.DB, ticker string, rows []model.Bar, now time.Time, source string) (model.BarCounts, error) {
	ticker = strings.ToUpper(ticker)
	var counts model.BarCounts
	for _, row := range rows {
		var latest *model.Bar
		revision := 0
		err := each(conn, func(r *sql.Rows) error {
			var b model.Bar
			latest = &b
			return r.Scan(&revision, &b.Open, &b.High, &b.Low, &b.Close, &b.AdjClose, &b.Volume, &b.SplitFactor)
		}, "SELECT revision, "+barColumns+" FROM price_bars WHERE ticker = ? AND price_date = ? "+
			"ORDER BY revision DESC LIMIT 1", ticker, row.Date)
		if err != nil {
			return counts, err
		}
		if latest != nil && sameBar(*latest, row) {
			counts.Unchanged++
			continue
		}
		err = conn.Exec("INSERT INTO price_bars (ticker, price_date, "+barColumns+", revision, fetched_at, source) "+
			"VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
			ticker, row.Date, row.Open, row.High, row.Low, row.Close, row.AdjClose, row.Volume, row.SplitFactor,
			revision+1, now, source).Error
		if err != nil {
			return counts, err
		}
		counts.Inserted++
	}
	return counts, nil
}

// StoreConfirmedLegacyBars follows StoreFoundation in its transaction while the same security lock is held.
// A checkpoint for the actual legacy ticker records observations, including those which need no new revision.
func StoreConfirmedLegacyBars(tx *gorm.DB, id security.ID, ticker string, rows []model.Bar, now time.Time,
	source string, rebaseBefore time.Time,
) (model.BarCounts, error) {
	var counts model.BarCounts
	if !inTransaction(tx) {
		return counts, ErrTransactionRequired
	}
	profile, err := LoadProfile(tx, id)
	if err != nil {
		return counts, err
	}
	if profile == nil {
		return counts, errors.New("legacy bars checkpoint has no security profile")
	}
	key := "legacy_bars:" + strings.ToUpper(ticker)
	byDate := make(map[time.Time]model.Bar, len(rows))
	var dates textArray
	for _, b := range rows {
		d := dayUTC(b.Date)
		byDate[d] = b
		dates = append(dates, d.Format(time.DateOnly))
	}
	protected := make(map[time.Time]bool)
	err = each(tx, func(r *sql.Rows) error {
		var b model.Bar
		var fetched time.Time
		if err := r.Scan(&b.Date, &fetched, &b.Open, &b.High, &b.Low, &b.Close, &b.AdjClose, &b.Volume, &b.SplitFactor); err != nil {
			return err
		}
		d := dayUTC(b.Date)
		next, present := byDate[d]
		if !present {
			return errors.New("legacy history changed during split rebase; retry the whole window")
		}
		confirmed := maxTime(fetched, watermarkAt(profile.CoverageWatermarks, key, d))
		if confirmed.After(now) {
			if !rebaseBefore.IsZero() && RawBarDiffers(b, next) {
				return errors.New("newer legacy history conflicts with split rebase; retry the whole window")
			}
			protected[d] = true
		}
		return nil
	}, `SELECT DISTINCT ON (price_date) price_date, fetched_at, `+barColumns+`
	    FROM price_bars WHERE ticker = ? AND (price_date = ANY(?::date[]) OR price_date < ?)
	    ORDER BY price_date, revision DESC`, strings.ToUpper(ticker), dates, rebaseBefore)
	if err != nil {
		return counts, err
	}
	var writable []model.Bar
	var spans []security.Span
	for _, b := range rows {
		d := dayUTC(b.Date)
		if protected[d] {
			continue
		}
		writable = append(writable, b)
		spans = append(spans, security.Span{Start: d, End: d})
	}
	counts, err = StoreBars(tx, ticker, writable, now, source)
	if err != nil {
		return counts, err
	}
	counts.Unchanged += len(protected)
	watermarks := mergeCoverageWatermarks(profile.CoverageWatermarks, key, spans, now.UTC())
	if !watermarksEqual(profile.CoverageWatermarks, watermarks) {
		profile.CoverageWatermarks = watermarks
		err = updateProfileCheckpoint(tx, *profile)
	}
	return counts, err
}

// SplitEvents are the split rows of the latest revisions, oldest first.
func SplitEvents(conn *gorm.DB, ticker string) ([]model.Split, error) {
	var out []model.Split
	err := each(conn, func(r *sql.Rows) error {
		var s model.Split
		out = append(out, s)
		return r.Scan(&out[len(out)-1].Date, &out[len(out)-1].Factor)
	}, "SELECT price_date, split_factor FROM (SELECT DISTINCT ON (price_date) price_date, split_factor "+
		"FROM price_bars WHERE ticker = ? ORDER BY price_date, revision DESC) latest "+
		"WHERE split_factor <> 1 ORDER BY price_date", strings.ToUpper(ticker))
	return out, err
}

// BarDatesBefore is every stored bar date earlier than day (any revision), oldest first.
func BarDatesBefore(conn *gorm.DB, ticker string, day time.Time) ([]time.Time, error) {
	var out []time.Time
	err := each(conn, func(r *sql.Rows) error {
		var d time.Time
		err := r.Scan(&d)
		out = append(out, d)
		return err
	}, "SELECT DISTINCT price_date FROM price_bars WHERE ticker = ? AND price_date < ? ORDER BY price_date",
		strings.ToUpper(ticker), day)
	return out, err
}

// OldestStoredBar is the latest revision of the oldest of dates that is stored; nil when none is.
func OldestStoredBar(conn *gorm.DB, ticker string, dates []time.Time) (*model.Bar, error) {
	wanted := textArray{}
	for _, d := range dates {
		wanted = append(wanted, d.Format(time.DateOnly))
	}
	var out *model.Bar
	err := each(conn, func(r *sql.Rows) error {
		var b model.Bar
		out = &b
		return r.Scan(&b.Date, &b.Open, &b.High, &b.Low, &b.Close, &b.AdjClose, &b.Volume, &b.SplitFactor)
	}, "SELECT price_date, "+barColumns+" FROM price_bars WHERE ticker = ? AND price_date = ANY(?::date[]) "+
		"ORDER BY price_date, revision DESC LIMIT 1", strings.ToUpper(ticker), wanted)
	return out, err
}

// LatestBarDates is, per ticker, the newest bar date known by cutoff.
func LatestBarDates(conn *gorm.DB, tickers []string, cutoff time.Time) (map[string]time.Time, error) {
	return latestTimes(conn, "SELECT ticker, max(price_date) FROM price_bars "+
		"WHERE ticker = ANY(?::text[]) AND fetched_at <= ? GROUP BY ticker", textArray(tickers), cutoff)
}
