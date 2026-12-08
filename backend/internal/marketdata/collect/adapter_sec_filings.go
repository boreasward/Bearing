package collect

// SEC submissions listings: 8-K news items and the acceptance time of indexed filings (data/adapters/sec_listing.py).

import (
	"context"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
)

func fetchSECFilings(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		var trace sec.Trace
		filings, err := ds.SEC.Discover(ctx, &trace, r.Target, r.Start.Format(time.DateOnly), r.End.Format(time.DateOnly), false)
		return secOutcome(&trace, filings, err)
	}
}

// storeSECFilings leaves out what was accepted after the cutoff: a resumed run must not see later filings.
func storeSECFilings(tx *gorm.DB, _, _ string, rows any, now time.Time) (Receipt, error) {
	filings, ok := rows.([]sec.Filing)
	if !ok {
		return Receipt{}, fmt.Errorf("sec_filings: unexpected rows %T", rows)
	}
	var listings []FilingListing
	var metas []model.FilingMeta
	newest := ""
	for _, f := range filings {
		if f.AcceptedAt != nil && f.AcceptedAt.After(now) {
			continue
		}
		newest = max(newest, f.FilingDate)
		listings = append(listings, FilingListing{Ticker: f.Ticker, Form: f.Form, EdgarURL: f.EdgarURL, Items: f.Items,
			AcceptedAt: f.AcceptedAt})
		metas = append(metas, model.FilingMeta{AccessionNumber: f.AccessionNumber, AcceptedAt: f.AcceptedAt,
			Items: f.Items})
	}
	counts, err := repository.StoreNews(tx, FilingNews(listings), now)
	if err != nil {
		return Receipt{}, err
	}
	filled, err := repository.FillFilingAcceptance(tx, metas)
	if err != nil {
		return Receipt{}, err
	}
	out := Receipt{Inserted: counts.Inserted + int(filled), Existing: counts.Existing}
	if newest != "" {
		out.Latest = &newest
	}
	return out, nil
}
