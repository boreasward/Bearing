package facts

// The account view assembled from the database (facts/account.py, facts/exposure.py): the ledger over cash flows,
// trades, latest closes and splits, and the sizing equity. Reads only.

import (
	"slices"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	ledgers "github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

// viewBars is read_bars' default window.
const viewBars = 260

// ledgerInputs are the trades and, per traded stock, the latest close (as the float read_bars gives) and the splits.
type ledgerInputs struct {
	trades  []model.Trade
	tickers []string // traded stocks, sorted
	closes  map[string]decimal.Decimal
	splits  map[string][]basis.Split
}

func readLedgerInputs(conn *gorm.DB, asOf AsOf) (ledgerInputs, error) {
	in := ledgerInputs{closes: map[string]decimal.Decimal{}, splits: map[string][]basis.Split{}}
	var err error
	if in.trades, err = repository.Trades(conn, ""); err != nil {
		return in, err
	}
	for _, trade := range in.trades {
		in.tickers = append(in.tickers, trade.Ticker)
	}
	slices.Sort(in.tickers)
	in.tickers = slices.Compact(in.tickers)
	for _, ticker := range in.tickers {
		bars, err := repository.Bars(conn, ticker, asOf.Session, asOf.Cutoff, viewBars)
		if err != nil {
			return in, err
		}
		if len(bars) > 0 {
			in.closes[ticker] = bars[len(bars)-1].Close
		}
		if in.splits[ticker], err = splitsOf(conn, ticker, asOf.Cutoff); err != nil {
			return in, err
		}
	}
	return in, nil
}

type accountView struct {
	ledger   ledgers.LedgerView
	snapshot *ledgers.Sizing
}

// account is account_view as far as the brief uses it. A ledger that sells more than it holds is an error.
func account(conn *gorm.DB, asOf AsOf, in ledgerInputs) (accountView, error) {
	var out accountView
	rows, err := repository.CashFlows(conn)
	if err != nil {
		return out, err
	}
	var flows []ledgers.CashFlow
	for _, f := range rows {
		flows = append(flows, ledgers.CashFlow{ID: f.ID, Kind: f.Kind, Amount: f.Amount, Note: f.Note,
			EffectiveAt: f.EffectiveAt, VoidedAt: f.VoidedAt})
	}
	if out.ledger, err = ledgers.Ledger(flows, execTrades(in.trades), in.closes, in.splits); err != nil {
		return out, err
	}
	latest, err := repository.LatestEquity(conn)
	if err != nil {
		return out, err
	}
	var record *ledgers.Equity
	if latest != nil {
		record = &ledgers.Equity{ID: latest.ID, AsOf: latest.AsOf, Equity: latest.Equity}
	}
	out.snapshot = ledgers.SizingSnapshot(out.ledger, record, asOf.Session)
	return out, nil
}

// exposureOf is exposure_row: the equity of the sizing snapshot against the ledger's market value.
func exposureOf(view accountView, asOf AsOf) (equity *decimal.Decimal, limit decimal.Decimal, missing bool) {
	if view.snapshot != nil {
		equity = &view.snapshot.Equity
	}
	missing = slices.ContainsFunc(view.ledger.Positions, func(p ledgers.LedgerPosition) bool { return p.MarketValue == nil })
	return equity, indicators.FromFloat(asOf.Config.Workbench.TotalCap), missing
}
