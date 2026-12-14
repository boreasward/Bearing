package repository

import (
	"database/sql"
	"errors"
	"fmt"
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

// LegacyShareBasis is the source's split evidence through its actual adjustment date. It is used to
// compare prices under the security lock. Events outside the stored window are never written from it.
type LegacyShareBasis struct {
	Through time.Time
	Splits  map[time.Time]decimal.Decimal
}

// StoreFoundationWithLegacyBars writes both views under the foundation security lock. It compares
// effective split revisions on both sides of the foundation write before storing any compatibility prices.
func StoreFoundationWithLegacyBars(tx *gorm.DB, batch model.Batch, ticker string, rows []model.Bar, now time.Time,
	source string, rebaseBefore time.Time, basis LegacyShareBasis,
) (model.BarCounts, error) {
	id, err := lockFoundationSecurity(tx, batch.Profile.ID)
	if err != nil {
		return model.BarCounts{}, err
	}
	before, err := latestFoundationSplits(tx, id)
	if err != nil {
		return model.BarCounts{}, err
	}
	receipt, err := storeFoundationLocked(tx, id, batch)
	if err != nil {
		return model.BarCounts{}, err
	}
	after := before
	if receipt.Actions > 0 {
		after, err = latestFoundationSplits(tx, id)
		if err != nil {
			return model.BarCounts{}, err
		}
	}
	return storeConfirmedLegacyBars(tx, id, ticker, rows, now, source, rebaseBefore, basis, before, after)
}

type foundationSplitEvidence struct {
	factors   map[time.Time]decimal.Decimal
	confirmed map[time.Time]time.Time
}

// A previously split date with a retraction or a correction to one proves
// absence. An unrelated dividend says nothing about an unknown tail split.
func latestFoundationSplits(tx *gorm.DB, id security.ID) (foundationSplitEvidence, error) {
	splits := foundationSplitEvidence{make(map[time.Time]decimal.Decimal), make(map[time.Time]time.Time)}
	err := each(tx, func(r *sql.Rows) error {
		var d, confirmed time.Time
		var factor decimal.Decimal
		if err := r.Scan(&d, &factor, &confirmed); err != nil {
			return err
		}
		splits.factors[dayUTC(d)], splits.confirmed[dayUTC(d)] = factor, confirmed.UTC()
		return nil
	}, `SELECT ex_date, CASE WHEN active THEN split_factor ELSE 1 END, fetched_at FROM (
	    SELECT DISTINCT ON (ex_date) ex_date, split_factor, active, fetched_at,
	           bool_or(active AND split_factor <> 1) OVER (PARTITION BY ex_date) AS ever_split
	    FROM md_corporate_actions WHERE security_id = ? ORDER BY ex_date, revision DESC
	    ) latest WHERE ever_split`, id.String())
	return splits, err
}

// A checkpoint for the actual legacy ticker records observations, including those which need no new revision.
func storeConfirmedLegacyBars(tx *gorm.DB, id security.ID, ticker string, rows []model.Bar, now time.Time,
	source string, rebaseBefore time.Time, basis LegacyShareBasis, before, after foundationSplitEvidence,
) (model.BarCounts, error) {
	var counts model.BarCounts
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
	protectedChanges := make(map[time.Time]bool)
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
			if RawBarDiffers(b, next) {
				if !rebaseBefore.IsZero() {
					return errors.New("newer legacy history conflicts with split rebase; retry the whole window")
				}
				protectedChanges[d] = true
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
	if err := checkLegacyShareBasis(tx, ticker, byDate, protectedChanges, writable, basis, before, after); err != nil {
		return counts, err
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

// checkLegacyShareBasis closes the race between planning a disjoint request and committing a split.
// A change in share basis requires the full affected history to be available for the rebase.
func checkLegacyShareBasis(tx *gorm.DB, ticker string, byDate map[time.Time]model.Bar, protectedChanges map[time.Time]bool,
	writable []model.Bar, basis LegacyShareBasis, before, after foundationSplitEvidence,
) error {
	foundationChanges := changedFoundationSplits(before.factors, after.factors)
	if len(writable) == 0 && len(foundationChanges) == 0 {
		return nil
	}
	stored, err := SplitEvents(tx, ticker)
	if err != nil {
		return err
	}
	current := make(map[time.Time]decimal.Decimal, len(stored))
	for _, split := range stored {
		current[dayUTC(split.Date)] = split.Factor
	}
	legacyChanges := make(map[time.Time]decimal.Decimal)
	writableFactors := make(map[time.Time]decimal.Decimal, len(writable))
	var earliest, lastChange time.Time
	for _, b := range writable {
		d := dayUTC(b.Date)
		if earliest.IsZero() || d.Before(earliest) {
			earliest = d
		}
		writableFactors[d] = b.SplitFactor
		if !splitFactorAt(current, d).Equal(b.SplitFactor) {
			legacyChanges[d] = b.SplitFactor
			lastChange = maxTime(lastChange, d)
		}
	}
	for d, factor := range current {
		if !earliest.IsZero() && d.After(earliest) && legacyChanges[d].IsZero() && !basis.proves(d, factor, 6) {
			return errors.New("legacy prices do not prove the stored split basis; retry the whole window")
		}
	}
	if err := checkLatestFoundationBasis(after, writableFactors, earliest, basis); err != nil {
		return err
	}
	for d, factor := range foundationChanges {
		existing, present := current[d]
		// First backfill can adopt a split already applied to legacy history. Verify both
		// stored precisions against the source before excluding it from the rebase.
		if _, known := before.factors[d]; !known && present && basis.proves(d, factor, 8) && basis.proves(d, existing, 6) {
			continue
		}
		lastChange = maxTime(lastChange, d)
		legacyFactor := basis.legacyFactor(d, factor)
		if present && !existing.Equal(legacyFactor) && !writableFactors[d].Equal(legacyFactor) {
			return errors.New("latest foundation split changes the stored legacy split; retry the whole window")
		}
	}
	if lastChange.IsZero() {
		return nil
	}
	older, err := BarDatesBefore(tx, ticker, lastChange)
	if err != nil {
		return err
	}
	for _, day := range older {
		d := dayUTC(day)
		if _, present := byDate[d]; !present || protectedChanges[d] {
			return errors.New("legacy history changed during split rebase; retry the whole window")
		}
	}
	for _, evidence := range []struct {
		changes map[time.Time]decimal.Decimal
		places  int32
	}{{legacyChanges, 6}, {foundationChanges, 8}} {
		for d, factor := range evidence.changes {
			affectsPrices := !earliest.IsZero() && earliest.Before(d) || len(older) > 0 && older[0].Before(d)
			if affectsPrices && !basis.proves(d, factor, evidence.places) {
				return errors.New("legacy rebase does not prove the changed split; retry the whole window")
			}
		}
	}
	return nil
}

func checkLatestFoundationBasis(latest foundationSplitEvidence, writable map[time.Time]decimal.Decimal, earliest time.Time, basis LegacyShareBasis) error {
	for d, factor := range latest.factors {
		if !earliest.IsZero() && d.After(earliest) && !basis.proves(d, factor, 8) {
			return fmt.Errorf("legacy prices do not prove the latest foundation split basis for %s confirmed at %s; retry the whole window", d.Format(time.DateOnly), latest.confirmed[d].Format(time.RFC3339Nano))
		}
		if incoming, present := writable[d]; present && !incoming.Equal(basis.legacyFactor(d, factor)) {
			return errors.New("legacy split disagrees with the latest foundation split; retry the whole window")
		}
	}
	return nil
}

func changedFoundationSplits(before, after map[time.Time]decimal.Decimal) map[time.Time]decimal.Decimal {
	changes := make(map[time.Time]decimal.Decimal)
	for d, previous := range before {
		if current := splitFactorAt(after, d); !current.Equal(previous) {
			changes[d] = current
		}
	}
	for d, current := range after {
		if _, existed := before[d]; !existed {
			changes[d] = current
		}
	}
	return changes
}

func splitFactorAt(splits map[time.Time]decimal.Decimal, day time.Time) decimal.Decimal {
	if factor, present := splits[day]; present {
		return factor
	}
	return decimalOne
}

// When the full source factor agrees at foundation precision, round it directly to legacy precision.
func (b LegacyShareBasis) legacyFactor(day time.Time, foundationFactor decimal.Decimal) decimal.Decimal {
	if b.proves(day, foundationFactor, 8) {
		return splitFactorAt(b.Splits, day).RoundBank(6)
	}
	return foundationFactor.RoundBank(6)
}

func (b LegacyShareBasis) proves(day time.Time, factor decimal.Decimal, places int32) bool {
	if b.Through.Before(day) {
		return false
	}
	observed := splitFactorAt(b.Splits, day)
	if places == 6 {
		return observed.RoundBank(places).Equal(factor)
	}
	return observed.Round(places).Equal(factor)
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
