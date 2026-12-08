package collect

// News metadata from the yfinance search and SEC 8-K listings (data/adapters/news.py). Links are stored, bodies never
// fetched.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
)

const newsCount = 20

// NewsSource gives the headlines of a ticker, already filtered to the ones about it.
type NewsSource interface {
	News(ctx context.Context, ticker string, count int) ([]yahoo.NewsItem, error)
}

func fetchNews(ds Datasources) func(context.Context, Request) (Output, error) {
	return func(ctx context.Context, r Request) (Output, error) {
		found, err := withDeadline(ctx, func() ([]yahoo.NewsItem, error) { return ds.News.News(ctx, r.Target, newsCount) })
		if err != nil {
			return Output{}, yahooError(err)
		}
		rows := make([]model.NewsItem, 0, len(found))
		for _, item := range found {
			row := model.NewsItem{Source: "yfinance", Title: item.Title, URL: item.URL, Tickers: []string{r.Target}}
			if item.Publisher != "" {
				row.Publisher = &item.Publisher
			}
			if !item.PublishedAt.IsZero() {
				row.PublishedAt = &item.PublishedAt
			}
			rows = append(rows, row)
		}
		return Output{Rows: rows}, nil
	}
}

// storeNews drops what was published after the cutoff.
func storeNews(tx *gorm.DB, _, _ string, rows any, now time.Time) (Receipt, error) {
	items, ok := rows.([]model.NewsItem)
	if !ok {
		return Receipt{}, fmt.Errorf("news: unexpected rows %T", rows)
	}
	var kept []model.NewsItem
	var published []time.Time
	for _, item := range items {
		if item.PublishedAt != nil {
			if item.PublishedAt.After(now) {
				continue
			}
			published = append(published, *item.PublishedAt)
		}
		kept = append(kept, item)
	}
	counts, err := repository.StoreNews(tx, kept, now)
	if err != nil {
		return Receipt{}, err
	}
	return Receipt{Inserted: counts.Inserted, Existing: counts.Existing, Latest: latestMoment(published)}, nil
}

// FilingListing is one line of an SEC submissions listing.
type FilingListing struct {
	Ticker, Form, EdgarURL string
	Items                  []string
	AcceptedAt             *time.Time
}

// FilingNews turns the 8-K listings into news items.
func FilingNews(listings []FilingListing) []model.NewsItem {
	var out []model.NewsItem
	for _, f := range listings {
		if f.Form != "8-K" || !strings.HasPrefix(f.EdgarURL, "http://") && !strings.HasPrefix(f.EdgarURL, "https://") {
			continue
		}
		title := f.Ticker + " 8-K"
		if len(f.Items) > 0 {
			title += " (Items " + strings.Join(f.Items, ", ") + ")"
		}
		publisher := "SEC EDGAR"
		out = append(out, model.NewsItem{Source: "sec_8k", Title: title, URL: f.EdgarURL, Publisher: &publisher,
			PublishedAt: f.AcceptedAt, Tickers: []string{f.Ticker}})
	}
	return out
}
