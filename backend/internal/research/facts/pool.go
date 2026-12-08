package facts

// The tiered watch pool parsed from the watchlist (analysis/pool.py): the active rows with a valid US identity; the
// core tag marks the core pool, sector:<ETF> maps a ticker to its industry ETF.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/research/model"
)

const (
	maxPool      = 100
	maxCore      = 15
	coreTag      = "core"
	sectorPrefix = "sector:"
)

// Pool is the watched stocks in two tiers.
type Pool struct {
	Core     []string
	Extended []string
	Sectors  map[string]string
}

// Tickers are the core stocks, then the extended ones.
func (p Pool) Tickers() []string { return append(append([]string{}, p.Core...), p.Extended...) }

// parseTags returns (is core, sector ETF); comparisons ignore case.
func parseTags(tags []string) (bool, string, error) {
	core, sector := false, ""
	for _, tag := range tags {
		text := strings.TrimSpace(tag)
		switch lower := strings.ToLower(text); {
		case lower == coreTag:
			core = true
		case strings.HasPrefix(lower, sectorPrefix):
			if sector != "" {
				return false, "", fmt.Errorf("最多一个 sector: 标签：%s", tag)
			}
			etf := strings.ToUpper(strings.TrimSpace(text[len(sectorPrefix):]))
			if !slices.Contains(SectorETFs, etf) {
				return false, "", fmt.Errorf("未知行业 ETF：%s（可选 %s）", tag, strings.Join(SectorETFs, "、"))
			}
			sector = etf
		}
	}
	return core, sector, nil
}

// FromWatchlist builds the pool; paused, archived and invalid-identity rows are ignored.
func FromWatchlist(items []model.WatchlistItem) (Pool, error) {
	pool := Pool{Core: []string{}, Extended: []string{}, Sectors: map[string]string{}}
	seen := map[string]bool{}
	for _, item := range items {
		if item.Status != "active" {
			continue
		}
		ticker := strings.ToUpper(item.Ticker)
		if _, err := identity.StockID(ticker); err != nil || seen[ticker] {
			continue
		}
		seen[ticker] = true
		core, sector, err := parseTags(item.Tags)
		if err != nil {
			return Pool{}, err
		}
		if core {
			pool.Core = append(pool.Core, ticker)
		} else {
			pool.Extended = append(pool.Extended, ticker)
		}
		if sector != "" {
			pool.Sectors[ticker] = sector
		}
	}
	switch {
	case len(seen) == 0:
		return Pool{}, errors.New("股票池为空：观察名单中没有 active 的美股")
	case len(seen) > maxPool:
		return Pool{}, fmt.Errorf("观察池超出上限：%d > %d", len(seen), maxPool)
	case len(pool.Core) > maxCore:
		return Pool{}, fmt.Errorf("核心池超出上限：%d > %d", len(pool.Core), maxCore)
	}
	slices.Sort(pool.Core)
	slices.Sort(pool.Extended)
	return pool, nil
}
