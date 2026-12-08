package repository

import (
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// NewsItem is one headline as get_news answers it.
type NewsItem struct {
	Source      string         `json:"source"`
	Title       string         `json:"title"`
	URL         string         `json:"url" gorm:"column:url"`
	PublishedAt *basis.Instant `json:"published_at"`
}

// News is data.repo.read_news for one stock: the items known by cutoff and not older than since, newest first; an
// undated item is kept and counts by when it was fetched.
func News(conn *gorm.DB, ticker string, cutoff, since time.Time, limit int) ([]NewsItem, error) {
	out := []NewsItem{}
	err := conn.Raw("SELECT n.source, n.title, n.url, n.published_at FROM news_items n "+
		"JOIN news_item_tickers t ON t.news_item_id = n.id "+
		"WHERE t.ticker = ? AND n.fetched_at <= ? AND (n.published_at IS NULL OR n.published_at <= ?) "+
		"AND COALESCE(n.published_at, n.fetched_at) >= ? "+
		"ORDER BY COALESCE(n.published_at, n.fetched_at) DESC, n.id DESC LIMIT ?",
		strings.ToUpper(ticker), cutoff, cutoff, since, limit).Scan(&out).Error
	return out, err
}
