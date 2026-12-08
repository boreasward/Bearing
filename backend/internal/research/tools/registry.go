package tools

import (
	"context"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Func runs one tool. It opens its own transaction: a read-only one for a read, one writing one for a write
// (env.read / env.write).
type Func func(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error)

// Registry are the tools this service answers.
var Registry = map[string]Func{
	"get_market":             getMarket,
	"get_watchlist":          getWatchlist,
	"get_checkup":            getCheckup,
	"get_signal_stats":       getSignalStats,
	"get_backtest_reference": getBacktestReference,
	"get_coverage":           getCoverage,
	"get_price_bars":         getPriceBars,
	"get_indicators":         getIndicators,
	"get_news":               getNews,
	"get_filings":            getFilings,
	"get_earnings":           getEarnings,
	"get_fundamentals":       getFundamentals,
	"get_positions":          getPositions,
	"get_agenda":             getAgenda,
	"ensure_data":            ensureData,

	"save_verdict":     saveVerdict,
	"watchlist_add":    watchlistAdd,
	"watchlist_remove": watchlistRemove,
}
