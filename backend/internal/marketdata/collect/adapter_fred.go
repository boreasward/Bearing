package collect

// FRED credit and curve spreads (data/adapters/fred.py). Observations are append-only: a revision appends a row.

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
)

const macroLookbackDays = 120

func fetchFRED(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		found, attempts, err := ds.FRED.Series(ctx, r.Target, r.Session.AddDate(0, 0, -macroLookbackDays), r.End)
		if err != nil {
			return Output{}, err
		}
		rows := make([]model.Macro, len(found))
		for i, o := range found {
			rows[i] = model.Macro{Date: o.Date, Value: o.Value}
		}
		out := Output{Rows: rows}
		if len(attempts) > 0 {
			elapsed := 0
			for _, a := range attempts {
				elapsed += a.ElapsedMS
			}
			out.Inner = &Inner{Attempts: attempts, ElapsedMS: elapsed}
		}
		return out, nil
	}
}

func storeFRED(tx *gorm.DB, target, _ string, rows any, now time.Time) (Receipt, error) {
	observations, ok := rows.([]model.Macro)
	if !ok {
		return Receipt{}, fmt.Errorf("fred: unexpected rows %T", rows)
	}
	counts, err := repository.StoreMacro(tx, target, observations, now)
	if err != nil {
		return Receipt{}, err
	}
	days := make([]time.Time, len(observations))
	for i, o := range observations {
		days[i] = o.Date
	}
	return Receipt{Inserted: counts.Inserted, Existing: counts.Unchanged, Latest: latestDay(days)}, nil
}
