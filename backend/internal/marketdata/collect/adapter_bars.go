package collect

// Daily bars from yfinance without auto-adjustment (data/adapters/bars.py).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// BarSource gives the daily bars of [start, end] and the days answered with an incomplete row.
type BarSource interface {
	DailyBars(ctx context.Context, ticker string, start, end time.Time) ([]yahoo.Bar, []time.Time, error)
}

// BarRows is the bars adapter's rows.
type BarRows struct {
	Rows                   []model.Bar
	Skipped                []time.Time
	Foundation             *model.Batch
	Source                 string
	IdentityPending        bool
	ActionsSkippedOnBackup bool
	Attempts               []httpx.Attempt
	ElapsedMS              int
	Fallback               Fallback
}

type storedBarsReader = func(context.Context, string, time.Time, []time.Time) (StoredBars, error)
type historyFetcher = func(context.Context, time.Time, time.Time) (BarRows, error)

// StoredBars is what the database already holds of a ticker: the dates before the fetched window, the split events and
// the bar of the oldest fetched date that is stored at all.
type StoredBars struct {
	Before []time.Time
	Splits []model.Split
	Anchor *model.Bar
}

// ReadStoredBars reads StoredBars in one transaction.
func ReadStoredBars(transaction func(context.Context, func(*gorm.DB) error) error) func(
	context.Context, string, time.Time, []time.Time) (StoredBars, error) {
	return func(ctx context.Context, ticker string, start time.Time, fetched []time.Time) (out StoredBars, err error) {
		err = transaction(ctx, func(tx *gorm.DB) error {
			if out.Before, err = repository.BarDatesBefore(tx, ticker, start); err != nil || len(out.Before) == 0 {
				return err
			}
			if out.Splits, err = repository.SplitEvents(tx, ticker); err != nil {
				return err
			}
			out.Anchor, err = repository.OldestStoredBar(tx, ticker, fetched)
			return err
		})
		return out, err
	}
}

// history is fetch_history + normalize_history: no bars at all is the final "empty".
func history(ctx context.Context, source BarSource, ticker string, start, end time.Time) (BarRows, error) {
	rows, err := withDeadline(ctx, func() (BarRows, error) {
		found, skipped, err := source.DailyBars(ctx, ticker, start, end)
		out := BarRows{Skipped: skipped}
		for _, bar := range found {
			out.Rows = append(out.Rows, model.Bar(bar))
		}
		return out, err
	})
	if errors.Is(err, yahoo.ErrEmpty) {
		return BarRows{}, httpx.NewError(fmt.Sprintf("no bars returned for %s %s..%s", strings.ToUpper(ticker),
			start.Format(time.DateOnly), end.Format(time.DateOnly)), httpx.Empty)
	}
	return rows, yahooError(err)
}

func isEmpty(err error) bool {
	var failure *httpx.Error
	return errors.As(err, &failure) && failure.Kind == httpx.Empty
}

func hasDay(rows []model.Bar, day time.Time) bool {
	return slices.ContainsFunc(rows, func(b model.Bar) bool { return b.Date.Equal(day) })
}

func fetchBars(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		if ds.LegacyBars != nil {
			rows, err := ds.LegacyBars.Fetch(ctx, r, false)
			return Output{Rows: rows}, err
		}
		fetch := func(ctx context.Context, start, end time.Time) (BarRows, error) {
			return history(ctx, ds.Bars, r.Target, start, end)
		}
		got, err := fetch(ctx, r.Start, r.End)
		if err != nil {
			return Output{}, err
		}
		if r.Start.Before(r.Session) && !r.Session.After(r.End) && !hasDay(got.Rows, r.Session) {
			// The last day of a multi-day window now and then comes without a close while the day alone is
			// complete. It is asked once more; still incomplete stays missing, never filled from a neighbour.
			alone, err := history(ctx, ds.Bars, r.Target, r.Session, r.Session)
			if err != nil && !isEmpty(err) {
				return Output{}, err
			}
			for _, bar := range alone.Rows {
				if bar.Date.Equal(r.Session) {
					got.Rows = append(got.Rows, bar)
					got.Skipped = slices.DeleteFunc(got.Skipped, r.Session.Equal)
					break
				}
			}
		}
		if len(got.Rows) == 0 {
			return Output{}, httpx.NewError("no valid bars", httpx.Empty)
		}
		older, err := olderBarsInTheNewBasis(ctx, ds.StoredBars, fetch, r.Target, got.Rows, nil, r.Start)
		if err != nil {
			return Output{}, err
		}
		return Output{Rows: BarRows{Rows: append(older.Rows, got.Rows...),
			Skipped: append(older.Skipped, got.Skipped...)}}, nil
	}
}

// basisChange says why the stored bars are in another share basis than the fetched rows; "" when they agree.
//
// Two signs, either is enough: a split row the store does not know, or the anchor's prices, volume or split factor
// changed (Yahoo adjusts history the evening before a split takes effect and gives the split row a day later;
// adj_close alone does not count, a dividend rewrites it). With no stored bar to compare with nothing shows that the
// two agree, which is reason enough.
func basisChange(rows []model.Bar, stored StoredBars) string {
	for _, row := range rows {
		if row.SplitFactor.Equal(decimal.New(1, 0)) {
			continue
		}
		if !slices.ContainsFunc(stored.Splits, func(s model.Split) bool {
			return s.Date.Equal(row.Date) && s.Factor.Equal(row.SplitFactor)
		}) {
			return fmt.Sprintf("%s 有库里还没有的拆股行（比例 %s）", row.Date.Format(time.DateOnly), row.SplitFactor.String())
		}
	}
	if stored.Anchor == nil {
		return "取回的日期里没有一天是库里已有的，无法核对口径"
	}
	for _, row := range rows {
		if row.Date.Equal(stored.Anchor.Date) && repository.RawBarDiffers(*stored.Anchor, row) {
			return stored.Anchor.Date.Format(time.DateOnly) + " 的已存日线与这次取回的不同（开高低收、成交量或拆股比例）"
		}
	}
	return ""
}

// olderBarsInTheNewBasis fetches again the bars stored before start when rows moved the share basis. A split rewrites
// every earlier date, so the stored dates the window no longer covers follow in the same store transaction. All or
// nothing: when a stored date does not come back the target stores nothing, and the next run tries again.
func olderBarsInTheNewBasis(ctx context.Context, readStored storedBarsReader, fetch historyFetcher, ticker string,
	rows, available []model.Bar, start time.Time,
) (BarRows, error) {
	fetched := make([]time.Time, len(rows))
	for i, row := range rows {
		fetched[i] = row.Date
	}
	stored, err := readStored(ctx, ticker, start, fetched)
	if err != nil || len(stored.Before) == 0 {
		return BarRows{}, err
	}
	reason := basisChange(rows, stored)
	if reason == "" {
		return BarRows{}, nil
	}
	first, last := stored.Before[0], start.AddDate(0, 0, -1)
	if available != nil && !slices.ContainsFunc(stored.Before, func(day time.Time) bool { return !hasDay(available, day) }) {
		return legacyWindow(BarRows{Rows: available}, first, last), nil
	}
	older, err := fetch(ctx, first, last)
	if err != nil && !isEmpty(err) {
		return BarRows{}, err
	}
	var missing []string
	for _, day := range stored.Before {
		if !hasDay(older.Rows, day) {
			missing = append(missing, day.Format(time.DateOnly))
		}
	}
	if len(missing) > 0 {
		days := strings.Join(missing[:min(5, len(missing))], "、")
		if len(missing) > 5 {
			days += " 等"
		}
		return BarRows{}, httpx.NewError(fmt.Sprintf("重取 %s..%s 缺 %d 天（%s），本次不入库：%s",
			first.Format(time.DateOnly), last.Format(time.DateOnly), len(missing), days, reason), httpx.Empty)
	}
	return older, nil
}

func storeBars(tx *gorm.DB, target, source string, rows any, now time.Time) (Receipt, error) {
	got, ok := rows.(BarRows)
	if !ok {
		return Receipt{}, fmt.Errorf("bars: unexpected rows %T", rows)
	}
	if got.Foundation != nil {
		// Acquire the per-security lock used by foundation collection before touching legacy bars.
		if _, err := repository.StoreFoundation(tx, *got.Foundation); err != nil {
			return Receipt{}, err
		}
	}
	if len(got.Rows) == 0 {
		return Receipt{}, nil
	}
	if got.Foundation != nil {
		// A late response must not restore an older share basis after a newer response committed.
		var newer bool
		err := tx.Raw(`SELECT EXISTS (SELECT 1 FROM price_bars WHERE ticker = ? AND fetched_at > ?)`,
			strings.ToUpper(target), now).Row().Scan(&newer)
		if err != nil || newer {
			return Receipt{}, err
		}
	}
	counts, err := repository.StoreBars(tx, target, got.Rows, now, source)
	if err != nil {
		return Receipt{}, err
	}
	var days []time.Time
	for _, row := range got.Rows {
		days = append(days, row.Date)
	}
	return Receipt{Inserted: counts.Inserted, Existing: counts.Unchanged, Latest: latestDay(days)}, nil
}
