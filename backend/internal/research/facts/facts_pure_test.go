package facts_test

// The market view, industry strength, coverage, watch pool and exposure against facts/market.py, factors.py,
// coverage.py, analysis/pool.py and facts/exposure.py (contracts/golden/facts and contracts/brief's brief.exposure).

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/model"
)

type shaped struct {
	Ticker string
	Shape  int
}

func (s *shaped) UnmarshalJSON(data []byte) error {
	return json.Unmarshal(data, &[]any{&s.Ticker, &s.Shape})
}

// stored is the value as it reaches the database, to compare with Python's _plan_json of the same.
func stored(t *testing.T, value any) json.RawMessage {
	t.Helper()
	text, err := pyjson.Dumps(value)
	if err != nil {
		t.Fatal(err)
	}
	return json.RawMessage(text)
}

func TestMarketViewMatchesPython(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "facts"), "facts.market.") {
		var in struct {
			Session  indicators.Date     `json:"session"`
			Universe []shaped            `json:"universe"`
			ETFs     []shaped            `json:"etfs"`
			SPY      []indicators.Bar    `json:"spy"`
			Shapes   [][]indicators.Bar  `json:"shapes"`
			Macro    [][]json.RawMessage `json:"macro"`
			Status   map[string]string   `json:"status"`
		}
		c.Decode(t, &in)
		inputs := regime.Inputs{Session: in.Session.T(), PoolBars: map[string][]indicators.Bar{}, SPY: in.SPY,
			MacroStatus: in.Status}
		for _, u := range in.Universe {
			inputs.PoolBars[u.Ticker] = in.Shapes[u.Shape]
		}
		for _, e := range in.ETFs {
			inputs.ETFs = append(inputs.ETFs, regime.ETF{Symbol: e.Ticker, Bars: in.Shapes[e.Shape]})
		}
		for _, pair := range in.Macro {
			var series regime.MacroSeries
			if err := json.Unmarshal(pair[0], &series.ID); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(pair[1], &series.Rows); err != nil {
				t.Fatal(err)
			}
			inputs.Macro = append(inputs.Macro, series)
		}
		c.Check(t, stored(t, facts.MarketView(inputs)))
	}
}

func TestIndustryStrengthMatchesPython(t *testing.T) {
	all := golden.Load(t, "facts")
	for _, c := range golden.Prefixed(t, all, "facts.factors.") {
		if c.Name == "facts.factors.regime_tier" {
			continue
		}
		var in struct {
			Session  indicators.Date    `json:"session"`
			Bars     []shaped           `json:"bars"`
			SPY      []indicators.Bar   `json:"spy"`
			Shapes   [][]indicators.Bar `json:"shapes"`
			Groups   map[string]*string `json:"groups"`
			MinGroup int                `json:"min_group"`
		}
		c.Decode(t, &in)
		bars := map[string][]indicators.Bar{}
		for _, b := range in.Bars {
			bars[b.Ticker] = in.Shapes[b.Shape]
		}
		c.Check(t, stored(t, facts.IndustryStrength(bars, in.SPY, in.Groups, in.Session.T(), in.MinGroup)))
	}
	c := golden.Named(t, all, "facts.factors.regime_tier")
	var labels, tiers []string
	c.Decode(t, &labels)
	for _, label := range labels {
		tiers = append(tiers, facts.RegimeTier(label))
	}
	c.Check(t, tiers)
}

func TestCoverageMatchesPython(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "facts"), "facts.coverage.") {
		var in struct {
			Rows    []marketdata.FetchRun `json:"rows"`
			Session *indicators.Date      `json:"session"`
		}
		c.Decode(t, &in)
		var session *time.Time
		if in.Session != nil {
			day := in.Session.T()
			session = &day
		}
		cov, err := facts.Coverage(in.Rows, session)
		if err != nil {
			t.Fatal(err)
		}
		lines := append([]string{}, brief.CoverageLines(cov)...)
		c.Check(t, map[string]any{"coverage": cov, "lines": lines})
	}
}

func TestPoolMatchesPython(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "facts"), "facts.pool.") {
		var rows []struct {
			Ticker string   `json:"ticker"`
			Status string   `json:"status"`
			Tags   []string `json:"tags"`
		}
		c.Decode(t, &rows)
		var items []model.WatchlistItem
		for _, r := range rows {
			items = append(items, model.WatchlistItem{Ticker: r.Ticker, Status: r.Status, Tags: r.Tags})
		}
		pool, err := facts.FromWatchlist(items)
		if err != nil {
			c.Check(t, map[string]any{"error": err.Error()})
			continue
		}
		c.Check(t, map[string]any{"tickers": pool.Tickers(), "core": append([]string{}, pool.Core...),
			"sectors": pool.Sectors})
	}
}

func TestExposureMatchesPython(t *testing.T) {
	c := golden.Named(t, golden.LoadContract(t, "brief"), "brief.exposure")
	var in []struct {
		Equity       *decimal.Decimal `json:"equity"`
		MarketValue  decimal.Decimal  `json:"market_value"`
		Cap          string           `json:"cap"`
		MissingClose bool             `json:"missing_close"`
	}
	c.Decode(t, &in)
	var got []map[string]any
	for _, row := range in {
		exposure := facts.Exposure(row.Equity, row.MarketValue, decimal.RequireFromString(row.Cap), row.MissingClose)
		got = append(got, map[string]any{"row": exposure, "text": brief.ExposureText(exposure)})
	}
	c.Check(t, got)
}
