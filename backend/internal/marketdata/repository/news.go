package repository

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// newsHash is _news_hash.
func newsHash(item model.NewsItem) (string, error) {
	payload := map[string]any{"title": item.Title, "publisher": item.Publisher, "published_at": nil}
	if item.PublishedAt != nil {
		payload["published_at"] = pyjson.Isoformat(item.PublishedAt.UTC())
	}
	text, err := pyjson.Dumps(payload)
	return digest(text), err
}

// StoreNews keeps the first sighting: a re-fetched (source, url) keeps its row and fetched_at.
func StoreNews(conn *gorm.DB, items []model.NewsItem, now time.Time) (model.NewsCounts, error) {
	var counts model.NewsCounts
	for _, item := range items {
		hash, err := newsHash(item)
		if err != nil {
			return counts, err
		}
		var id int64
		scan := func(r *sql.Rows) error { return r.Scan(&id) }
		err = each(conn, scan, "INSERT INTO news_items (source, title, url, publisher, published_at, fetched_at, "+
			"content_hash) VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT (source, url) DO NOTHING RETURNING id",
			item.Source, item.Title, item.URL, item.Publisher, item.PublishedAt, now, hash)
		if err != nil {
			return counts, err
		}
		if id != 0 {
			counts.Inserted++
		} else {
			counts.Existing++
			if err := each(conn, scan, "SELECT id FROM news_items WHERE source = ? AND url = ?", item.Source, item.URL); err != nil {
				return counts, err
			}
		}
		for _, ticker := range item.Tickers {
			err := conn.Exec("INSERT INTO news_item_tickers (news_item_id, ticker) VALUES (?, ?) ON CONFLICT DO NOTHING",
				id, strings.ToUpper(ticker)).Error
			if err != nil {
				return counts, err
			}
		}
	}
	return counts, nil
}

// LatestNewsAt is, per ticker, the newest COALESCE(published_at, fetched_at) visible at cutoff.
func LatestNewsAt(conn *gorm.DB, tickers []string, cutoff time.Time) (map[string]time.Time, error) {
	return latestTimes(conn, "SELECT t.ticker, max(COALESCE(n.published_at, n.fetched_at)) "+
		"FROM news_items n JOIN news_item_tickers t ON t.news_item_id = n.id "+
		"WHERE t.ticker = ANY(?::text[]) AND n.fetched_at <= ? "+
		"AND (n.published_at IS NULL OR n.published_at <= ?) GROUP BY t.ticker", textArray(tickers), cutoff, cutoff)
}
