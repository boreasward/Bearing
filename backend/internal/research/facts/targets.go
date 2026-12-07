package facts

// Whose data the day's collection wants (facts/collect.target_facts).

import (
	"errors"
	"slices"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/domain/backtest/execport"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

// watchPool are the stocks of the watch pool; an empty or invalid watchlist is no pool, not an error.
func watchPool(conn *gorm.DB) ([]string, error) {
	items, err := repository.Watchlist(conn)
	if err != nil {
		return nil, err
	}
	pool, err := FromWatchlist(items)
	if err != nil {
		return []string{}, nil
	}
	return pool.Tickers(), nil
}

// CollectionTargets is the watch pool, the open positions and every stock with an active plan: a plan whose stock left
// the pool still needs the day's bar. A holding that cannot be computed is no collection target.
func CollectionTargets(conn *gorm.DB, cfg config.Assistant) (marketdata.TargetFacts, error) {
	out := marketdata.TargetFacts{Holdings: []string{}, PaperHoldings: []string{}, ActiveChains: []string{},
		SectorETFs: append([]string{}, cfg.V3.SectorETFs...)}
	var err error
	if out.Pool, err = watchPool(conn); err != nil {
		return out, err
	}
	trades, err := repository.Trades(conn, "")
	if err != nil {
		return out, err
	}
	for ticker, rows := range byTicker(trades) {
		book, err := execport.Build(execTrades(rows), nil)
		var broken *execport.PositionError
		if errors.As(err, &broken) {
			continue
		}
		if err != nil {
			return out, err
		}
		if book.Position != nil {
			out.Holdings = append(out.Holdings, ticker)
		}
	}
	plans, err := repository.PlansByStatus(conn, repository.ActiveStatuses, 0)
	if err != nil {
		return out, err
	}
	for _, plan := range plans {
		out.Holdings = append(out.Holdings, plan.Ticker)
	}
	slices.Sort(out.Holdings)
	out.Holdings = slices.Compact(out.Holdings)
	return out, nil
}
