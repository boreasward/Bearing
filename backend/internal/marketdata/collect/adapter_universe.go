package collect

// The screening range from its file (data/adapters/universe.py). Reading it creates no database data.

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"
)

func fetchUniverse(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(context.Context, Request) (Output, error) {
		loaded, err := ds.Universe()
		if err != nil {
			return Output{}, err
		}
		return Output{Rows: loaded}, nil
	}
}

func storeUniverse(_ *gorm.DB, _, _ string, rows any, _ time.Time) (Receipt, error) {
	loaded, ok := rows.(UniverseRange)
	if !ok {
		return Receipt{}, fmt.Errorf("universe: unexpected rows %T", rows)
	}
	return Receipt{Existing: len(loaded.Tickers), Latest: latestDay([]time.Time{loaded.AsOf})}, nil
}
