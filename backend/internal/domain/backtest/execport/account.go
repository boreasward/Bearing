package execport

// execution/account.py: the account ledger, the sizing-equity source of truth and the reconciliation difference.

import (
	"maps"
	"slices"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// CashFlow is one recorded cash movement; VoidedAt is the time of its void record.
type CashFlow struct {
	ID          int64
	Kind        string // opening / deposit / withdrawal / adjustment
	Amount      decimal.Decimal
	Note        string
	EffectiveAt time.Time
	VoidedAt    *time.Time
}

// PositionRow is one holding of the account view.
type PositionRow struct {
	Ticker        string
	Quantity      decimal.Decimal
	AvgCost       decimal.Decimal
	LastClose     *decimal.Decimal
	MarketValue   *decimal.Decimal
	UnrealizedPnL *decimal.Decimal
	UnrealizedPct *decimal.Decimal
}

// Ledger is the account view; Cash and Equity are nil without an opening.
type Ledger struct {
	Opening      *CashFlow
	Cash         *decimal.Decimal
	Positions    []PositionRow
	MarketValue  decimal.Decimal
	Equity       *decimal.Decimal
	RealizedPnL  decimal.Decimal
	CashNegative bool
	Notes        []string
}

// BuildLedger is ledger(): cash counts only trades executed at or after the opening; earlier trades still form
// positions. Of several live openings the latest wins.
func BuildLedger(flows []CashFlow, trades []Trade, closes map[string]decimal.Decimal, splits map[string][]Split) (
	Ledger, error) {
	out := Ledger{Positions: []PositionRow{}, MarketValue: indicators.Zero, RealizedPnL: indicators.Zero, Notes: []string{}}
	opening := -1
	for i, f := range flows {
		if f.VoidedAt != nil || f.Kind != "opening" {
			continue
		}
		if opening < 0 || f.EffectiveAt.After(flows[opening].EffectiveAt) ||
			(f.EffectiveAt.Equal(flows[opening].EffectiveAt) && f.ID > flows[opening].ID) {
			opening = i
		}
	}
	if opening >= 0 {
		first := flows[opening]
		cash := first.Amount
		for i, f := range flows {
			if f.VoidedAt != nil || i == opening || f.EffectiveAt.Before(first.EffectiveAt) {
				continue
			}
			switch f.Kind {
			case "deposit", "adjustment":
				cash = indicators.Add(cash, f.Amount)
			case "withdrawal":
				cash = indicators.Sub(cash, f.Amount)
			}
		}
		for _, t := range trades {
			if t.VoidedAt != nil || t.ExecutedAt.Before(first.EffectiveAt) {
				continue
			}
			gross := indicators.Mul(t.Quantity, t.Price)
			if t.Side == "sell" {
				cash = indicators.Add(cash, indicators.Sub(gross, orZero(t.Fee)))
			} else {
				cash = indicators.Sub(cash, indicators.Add(gross, orZero(t.Fee)))
			}
		}
		out.Opening, out.Cash = &first, &cash
	}

	byTicker := map[string][]Trade{}
	for _, t := range trades {
		byTicker[t.Ticker] = append(byTicker[t.Ticker], t)
	}
	for _, ticker := range slices.Sorted(maps.Keys(byTicker)) {
		book, err := Build(byTicker[ticker], splits[ticker])
		if err != nil {
			return Ledger{}, err
		}
		realized := indicators.Zero
		for _, lot := range book.Closed {
			realized = indicators.Add(realized, lot.RealizedPnL)
		}
		out.RealizedPnL = indicators.Add(out.RealizedPnL, realized)
		p := book.Position
		if p == nil {
			continue
		}
		row := PositionRow{Ticker: ticker, Quantity: p.Quantity, AvgCost: p.AvgCost}
		if close, ok := closes[ticker]; ok {
			market := indicators.Mul(p.Quantity, close)
			unrealized := indicators.Mul(p.Quantity, indicators.Sub(close, p.AvgCost))
			pct := indicators.Sub(indicators.Div(close, p.AvgCost), indicators.Int(1))
			row.LastClose, row.MarketValue, row.UnrealizedPnL, row.UnrealizedPct = &close, &market, &unrealized, &pct
			out.MarketValue = indicators.Add(out.MarketValue, market)
		}
		out.Positions = append(out.Positions, row)
	}
	if out.Cash != nil {
		equity := indicators.Add(*out.Cash, out.MarketValue)
		out.Equity = &equity
		if out.Cash.Sign() < 0 {
			out.CashNegative, out.Notes = true, []string{"现金为负，可能漏记入金"}
		}
	}
	return out, nil
}

// EquityRecord is one reported equity snapshot.
type EquityRecord struct {
	ID     int64
	AsOf   time.Time
	Equity decimal.Decimal
}

// SizingSnapshot is the equity new plans are sized with: the ledger once an opening exists, else the latest report,
// else nil.
func SizingSnapshot(ledger Ledger, latest *EquityRecord, asOf time.Time) *Snapshot {
	switch {
	case ledger.Opening != nil && ledger.Equity != nil:
		return &Snapshot{AsOf: asOf, Equity: *ledger.Equity, Source: "ledger"}
	case latest != nil:
		return &Snapshot{ID: &latest.ID, AsOf: latest.AsOf, Equity: latest.Equity, Source: "reconciliation"}
	}
	return nil
}

// Reconciliation compares a reported equity with the computed one.
type Reconciliation struct {
	Reported   indicators.Dec  `json:"reported"`
	Computed   *indicators.Dec `json:"computed"`
	Difference *indicators.Dec `json:"difference"`
}

// Reconcile is reconcile().
func Reconcile(reported decimal.Decimal, computed *decimal.Decimal) Reconciliation {
	out := Reconciliation{Reported: indicators.Dec(reported), Computed: indicators.DecPtr(computed)}
	if computed != nil {
		difference := indicators.Sub(reported, *computed)
		out.Difference = indicators.DecPtr(&difference)
	}
	return out
}
