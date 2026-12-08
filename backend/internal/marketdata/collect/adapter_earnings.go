package collect

// The next earnings date: the yfinance calendar, Nasdaq as the backup (data/adapters/earnings.py). A failed fetch is
// a failure; a missing or all-past answer is "unknown", never a made-up date.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// CalendarSource gives the earliest announced date on or after today, nil when there is none.
type CalendarSource interface {
	NextEarnings(ctx context.Context, ticker string, today time.Time) (*time.Time, error)
}

// NasdaqSource is the same question asked to Nasdaq.
type NasdaqSource interface {
	EarningsDate(ctx context.Context, ticker string, today time.Time) (*time.Time, error)
}

func earningsRow(date *time.Time) model.Earnings {
	if date == nil {
		return model.Earnings{Status: "unknown"}
	}
	return model.Earnings{Status: "known", Date: date}
}

// fetchCalendar makes its own requests under fetch-1 so that the record keeps the real attempts.
func fetchCalendar(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		fetched, err := httpx.Fetch(ctx, "earnings:"+strings.ToUpper(r.Target), func() (*time.Time, error) {
			date, err := withDeadline(ctx, func() (*time.Time, error) {
				return ds.Calendar.NextEarnings(ctx, r.Target, r.Session)
			})
			return date, yahooError(err)
		}, httpx.Default(), ds.Sleep)
		if err != nil {
			return Output{}, err
		}
		return Output{Rows: earningsRow(fetched.Value),
			Inner: &Inner{Attempts: fetched.Attempts, ElapsedMS: fetched.ElapsedMS}}, nil
	}
}

// fetchNasdaq only counts when it knows a date: "unknown" says nothing about the primary's failure and must not
// overwrite a known date already stored.
func fetchNasdaq(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		date, err := ds.Nasdaq.EarningsDate(ctx, r.Target, r.Session)
		if err != nil {
			return Output{}, err
		}
		if date == nil {
			return Output{}, &httpx.Error{Message: "Nasdaq 没有可解析的财报日", Kind: httpx.Empty,
				Target: "earnings:" + strings.ToUpper(r.Target)}
		}
		return Output{Rows: earningsRow(date)}, nil
	}
}

func storeEarnings(tx *gorm.DB, target, source string, rows any, now time.Time) (Receipt, error) {
	row, ok := rows.(model.Earnings)
	if !ok {
		return Receipt{}, fmt.Errorf("earnings: unexpected rows %T", rows)
	}
	stored, err := repository.StoreEarnings(tx, target, row, now, source)
	if err != nil {
		return Receipt{}, err
	}
	if stored.Status == "inserted" {
		return Receipt{Inserted: 1, Latest: latestMoment([]time.Time{now})}, nil
	}
	prior, err := repository.LatestEarnings(tx, target, now)
	if err != nil || prior == nil {
		return Receipt{}, fmt.Errorf("earnings of %s: the unchanged row cannot be read: %w", target, err)
	}
	return Receipt{Existing: 1, Latest: latestMoment([]time.Time{prior.FetchedAt})}, nil
}
