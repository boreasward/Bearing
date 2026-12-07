package account

import (
	"sort"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// CashFlow is a row of the cash ledger: kind is opening, deposit, withdrawal or adjustment.
type CashFlow struct {
	ID          int64
	Kind        string
	Amount      decimal.Decimal
	Note        string
	EffectiveAt time.Time
	VoidedAt    *time.Time
}

// LedgerPosition is one open position valued at the last close.
type LedgerPosition struct {
	Ticker        string
	Quantity      decimal.Decimal
	AvgCost       decimal.Decimal
	LastClose     *decimal.Decimal
	MarketValue   *decimal.Decimal
	UnrealizedPnl *decimal.Decimal
	UnrealizedPct *decimal.Decimal
}

// LedgerView is the account view of spec §8.3.
type LedgerView struct {
	Opening      *CashFlow
	Cash         *decimal.Decimal // nil without an opening
	Positions    []LedgerPosition
	MarketValue  decimal.Decimal
	Equity       *decimal.Decimal // nil without an opening
	RealizedPnl  decimal.Decimal
	CashNegative bool
	Notes        []string
}

// Ledger is account.ledger. cash follows §8.2 and only counts trades executed at or after the opening's effective time;
// earlier trades still form positions. Without an opening cash and equity are nil. More than one live opening is rejected
// by the writers; here the latest effective time wins. A PositionError from Build is returned as it is.
func Ledger(cashFlows []CashFlow, trades []Trade, closes map[string]decimal.Decimal, splits map[string][]basis.Split) (LedgerView, error) {
	var flows []CashFlow
	for _, flow := range cashFlows {
		if flow.VoidedAt == nil {
			flows = append(flows, flow)
		}
	}
	var opening *CashFlow
	for i := range flows {
		if flows[i].Kind != "opening" {
			continue
		}
		if opening == nil || openingAfter(flows[i], *opening) {
			opening = &flows[i]
		}
	}
	var cash *decimal.Decimal
	if opening != nil {
		total := opening.Amount
		for i := range flows {
			flow := flows[i]
			if &flows[i] == opening || flow.EffectiveAt.Before(opening.EffectiveAt) {
				continue
			}
			switch flow.Kind {
			case "deposit", "adjustment":
				total = basis.Add(total, flow.Amount)
			case "withdrawal":
				total = basis.Sub(total, flow.Amount)
			}
		}
		for _, trade := range trades {
			if trade.VoidedAt != nil || trade.ExecutedAt.Before(opening.EffectiveAt) {
				continue
			}
			gross := basis.Mul(trade.Quantity, trade.Price)
			fee := zeroIfZero(trade.Fee)
			if trade.Side == "sell" {
				total = basis.Add(total, basis.Sub(gross, fee))
			} else {
				total = basis.Add(total, basis.Add(gross, fee).Neg())
			}
		}
		cash = &total
	}

	positions := []LedgerPosition{}
	marketValue := basis.Zero()
	realized := basis.Zero()
	byTicker := map[string][]Trade{}
	for _, trade := range trades {
		byTicker[trade.Ticker] = append(byTicker[trade.Ticker], trade)
	}
	tickers := make([]string, 0, len(byTicker))
	for ticker := range byTicker {
		tickers = append(tickers, ticker)
	}
	sort.Strings(tickers)
	one := basis.FromInt(1)
	for _, ticker := range tickers {
		book, err := Build(byTicker[ticker], splits[ticker])
		if err != nil {
			return LedgerView{}, err
		}
		sum := basis.Zero()
		for _, lot := range book.Closed {
			sum = basis.Add(sum, lot.RealizedPnl)
		}
		realized = basis.Add(realized, sum)
		if book.Position == nil {
			continue
		}
		position := LedgerPosition{Ticker: ticker, Quantity: book.Position.Quantity, AvgCost: book.Position.AvgCost}
		if last, ok := closes[ticker]; ok {
			lastClose := last
			market := basis.Mul(book.Position.Quantity, last)
			unrealized := basis.Mul(book.Position.Quantity, basis.Sub(last, book.Position.AvgCost))
			pct := basis.Sub(basis.MustQuo(last, book.Position.AvgCost), one)
			position.LastClose, position.MarketValue, position.UnrealizedPnl, position.UnrealizedPct = &lastClose, &market, &unrealized, &pct
			marketValue = basis.Add(marketValue, market)
		}
		positions = append(positions, position)
	}
	view := LedgerView{
		Opening: opening, Cash: cash, Positions: positions, MarketValue: marketValue, RealizedPnl: realized, Notes: []string{},
	}
	if cash != nil {
		equity := basis.Add(*cash, marketValue)
		view.Equity = &equity
		if cash.Sign() < 0 {
			view.CashNegative = true
			view.Notes = []string{"现金为负，可能漏记入金"}
		}
	}
	return view, nil
}

// openingAfter is max(openings, key=(effective_at, id or 0)): true when a sorts after b.
func openingAfter(a, b CashFlow) bool {
	if !a.EffectiveAt.Equal(b.EffectiveAt) {
		return a.EffectiveAt.After(b.EffectiveAt)
	}
	return a.ID > b.ID
}

// Equity is a reconciliation row: the equity the user reported for a date.
type Equity struct {
	ID     int64
	AsOf   time.Time
	Equity decimal.Decimal
}

// Sizing is the snapshot the sizing of a plan reads: the ledger's equity when an opening exists, else the latest
// reconciliation row.
type Sizing struct {
	ID     *int64
	AsOf   time.Time
	Equity decimal.Decimal
	Source string // "ledger" or "reconciliation"
}

// SizingSnapshot is account.sizing_snapshot (spec §8.3); nil when there is neither an opening nor a reconciliation row.
func SizingSnapshot(view LedgerView, latest *Equity, asOf time.Time) *Sizing {
	if view.Opening != nil {
		return &Sizing{AsOf: asOf, Equity: *view.Equity, Source: "ledger"}
	}
	if latest != nil {
		id := latest.ID
		return &Sizing{ID: &id, AsOf: latest.AsOf, Equity: latest.Equity, Source: "reconciliation"}
	}
	return nil
}

// Reconciliation is the difference between the broker-reported equity and our own (spec §8.5).
type Reconciliation struct {
	Reported   decimal.Decimal
	Computed   *decimal.Decimal
	Difference *decimal.Decimal
}

// Reconcile is account.reconcile.
func Reconcile(reported decimal.Decimal, computed *decimal.Decimal) Reconciliation {
	out := Reconciliation{Reported: reported, Computed: computed}
	if computed != nil {
		diff := basis.Sub(reported, *computed)
		out.Difference = &diff
	}
	return out
}
