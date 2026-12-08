// Package regime ports analysis/regime.py: the advisory regime-2 label and the frozen market snapshot of one session.
package regime

import (
	"maps"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

const (
	Version        = "regime-2"
	minEligible200 = 20
)

// Label follows the spec's order: insufficient, risk_on, risk_off, neutral.
func Label(b indicators.BreadthView) string {
	if b.Eligible200 < minEligible200 {
		return "insufficient"
	}
	// With 20 tickers eligible for the 200-day average, both percentages exist.
	pct200, pct50 := *b.Pct200, *b.Pct50
	switch {
	case pct200 >= 0.60 && pct50 >= 0.50:
		return "risk_on"
	case pct200 < 0.40 && pct50 < 0.30:
		return "risk_off"
	}
	return "neutral"
}

// ETF is one sector ETF's bars; the order of the list is kept in the snapshot.
type ETF struct {
	Symbol string
	Bars   []indicators.Bar
}

// MacroSeries is one macro series' observations.
type MacroSeries struct {
	ID   string
	Rows []indicators.MacroObservation
}

// Inputs of one snapshot. MacroStatus ("ok", "not_configured", "error" per series) lets readers tell a missing key
// from a failed fetch.
type Inputs struct {
	Session     time.Time
	PoolBars    map[string][]indicators.Bar
	ETFs        []ETF
	SPY         []indicators.Bar
	Macro       []MacroSeries
	MacroStatus map[string]string
}

// Record says what a snapshot was computed from.
type Record struct {
	Tickers     []string          `json:"tickers"`
	ETFs        []string          `json:"etfs"`
	Series      []string          `json:"series"`
	MacroStatus map[string]string `json:"macro_status"`
}

// Snapshot is the full market context of one session.
type Snapshot struct {
	Session     indicators.Date                   `json:"session"`
	CalcVersion string                            `json:"calc_version"`
	Label       string                            `json:"label"`
	Breadth     indicators.BreadthView            `json:"breadth"`
	Sectors     map[string]*indicators.SectorView `json:"sectors"`
	Macro       map[string]*indicators.MacroView  `json:"macro"`
	Inputs      Record                            `json:"inputs"`
}

// Take is snapshot().
func Take(in Inputs) Snapshot {
	breadth := indicators.Breadth(in.PoolBars, in.Session)
	record := Record{Tickers: append([]string{}, slices.Sorted(maps.Keys(in.PoolBars))...), ETFs: []string{},
		Series: []string{}, MacroStatus: map[string]string{}}
	maps.Copy(record.MacroStatus, in.MacroStatus)
	out := Snapshot{Session: indicators.Date(in.Session), CalcVersion: Version, Label: Label(breadth), Breadth: breadth,
		Sectors: map[string]*indicators.SectorView{}, Macro: map[string]*indicators.MacroView{}}
	for _, etf := range in.ETFs {
		record.ETFs = append(record.ETFs, etf.Symbol)
		out.Sectors[etf.Symbol] = indicators.SectorStrength(etf.Bars, in.SPY, in.Session)
	}
	for _, series := range in.Macro {
		record.Series = append(record.Series, series.ID)
		out.Macro[series.ID] = indicators.MacroSummary(series.Rows)
	}
	out.Inputs = record
	return out
}
