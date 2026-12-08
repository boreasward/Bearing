// Package facts is the daily facts job (investment_assistant/facts): the market and industry compute, the plan review,
// the check-ups and signals, the view of the brief and the run that ties them together.
package facts

import (
	"cmp"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
)

// The sector ETFs a watchlist tag may name and the macro series of the market view (data/market_constants.py).
var (
	SectorETFs  = []string{"SMH", "XLK", "QQQ"}
	MacroSeries = []string{"BAMLH0A0HYM2", "T10Y2Y"}
)

const retSamples = 21

// adjCloses are the adjusted closes up to the session, as floats, oldest first.
func adjCloses(bars []indicators.Bar, session time.Time) []float64 {
	history := indicators.UpTo(bars, session)
	out := make([]float64, len(history))
	for i, b := range history {
		out[i] = indicators.Float(b.AdjClose)
	}
	return out
}

func ret20(closes []float64) *float64 {
	if len(closes) < retSamples {
		return nil
	}
	r := closes[len(closes)-1]/closes[len(closes)-retSamples] - 1
	return &r
}

// MarketView is market_view(): the regime snapshot verbatim, then the tier, SPY's 20-day return and the ETF table. An
// ETF with fewer than 61 bars keeps its own 20-day return but carries no relative strength.
func MarketView(in regime.Inputs) brief.Market {
	snap := regime.Take(in)
	view := brief.Market{Session: snap.Session, CalcVersion: snap.CalcVersion, Label: snap.Label, Breadth: snap.Breadth,
		Sectors: snap.Sectors, Macro: map[string]*brief.Macro{}, Inputs: snap.Inputs, RegimeTier: RegimeTier(snap.Label),
		SPYRet20: ret20(adjCloses(in.SPY, in.Session)), ETFTable: []brief.ETFRow{}}
	for series, m := range snap.Macro {
		if m == nil {
			view.Macro[series] = nil
			continue
		}
		stored := &brief.Macro{Value: m.Value.D(), ObsDate: m.ObsDate, ChangeFrom: m.ChangeFrom}
		if m.Change != nil {
			change := m.Change.D()
			stored.Change = &change
		}
		view.Macro[series] = stored
	}
	for _, etf := range in.ETFs {
		row := brief.ETFRow{ETF: etf.Symbol, Ret20: ret20(adjCloses(etf.Bars, in.Session))}
		if strength := snap.Sectors[etf.Symbol]; strength != nil {
			row.RS20, row.RS60, row.State = &strength.RS20, &strength.RS60, &strength.State
		}
		view.ETFTable = append(view.ETFTable, row)
	}
	slices.SortStableFunc(view.ETFTable, func(a, b brief.ETFRow) int {
		switch { // those without a relative strength last, the others strongest first
		case (a.RS20 == nil) != (b.RS20 == nil):
			if a.RS20 == nil {
				return 1
			}
			return -1
		case a.RS20 != nil && *a.RS20 != *b.RS20:
			return cmp.Compare(*b.RS20, *a.RS20)
		}
		return cmp.Compare(a.ETF, b.ETF)
	})
	return view
}
