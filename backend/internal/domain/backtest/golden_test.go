package backtest

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func day(t *testing.T, text string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestTradesGolden(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "backtest"), "backtest.replay.") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Ticker string           `json:"ticker"`
				Bars   []indicators.Bar `json:"bars"`
				Params Params           `json:"params"`
				Start  *string          `json:"start"`
			}
			c.Decode(t, &in)
			var start *time.Time
			if in.Start != nil {
				d := day(t, *in.Start)
				start = &d
			}
			trades, err := TickerTrades(in.Bars, in.Ticker, signals.Default(), in.Params, start)
			if err != nil {
				t.Fatal(err)
			}
			signalled := map[time.Time]bool{}
			for _, row := range trades {
				signalled[row.Session.T()] = true
			}
			controls, err := ControlTrades(in.Bars, in.Ticker, signalled, signals.Default(), in.Params, start)
			if err != nil {
				t.Fatal(err)
			}
			c.Check(t, map[string]any{"signal_trades": trades, "controls": controls})
		})
	}
}

func TestSampleGolden(t *testing.T) {
	c := golden.Named(t, golden.Load(t, "backtest"), "backtest.sample.draws")
	var asked []struct {
		Seed string `json:"seed"`
		N    int    `json:"n"`
		K    int    `json:"k"`
	}
	c.Decode(t, &asked)
	var got [][]int
	for _, a := range asked {
		got = append(got, sample(a.Seed, a.N, a.K))
	}
	c.Check(t, got)
}

func TestMarketGolden(t *testing.T) {
	c := golden.Named(t, golden.Load(t, "backtest"), "backtest.market.regime_and_tiers")
	var in struct {
		Dates    []string                     `json:"dates"`
		Pool     map[string][]decimal.Decimal `json:"pool"`
		Spy      []decimal.Decimal            `json:"spy"`
		Groups   map[string]*string           `json:"groups"`
		Days     []string                     `json:"days"`
		MinGroup int                          `json:"min_group"`
	}
	c.Decode(t, &in)
	bars := func(closes []decimal.Decimal) []indicators.Bar {
		out := make([]indicators.Bar, len(closes))
		for i, close := range closes { // a shorter series ends with the others
			out[i] = indicators.Bar{Date: day(t, in.Dates[len(in.Dates)-len(closes)+i]), AdjClose: close}
		}
		return out
	}
	pool := map[string][]indicators.Bar{}
	for ticker, closes := range in.Pool {
		pool[ticker] = bars(closes)
	}
	var days []time.Time
	for _, d := range in.Days {
		days = append(days, day(t, d))
	}
	regimes, tiers := map[string]string{}, map[string]map[string]string{}
	for d, label := range RegimeByDay(pool, days) {
		regimes[d.Format(time.DateOnly)] = label
	}
	for d, found := range IndustryTiersByDay(pool, bars(in.Spy), in.Groups, days, in.MinGroup) {
		tiers[d.Format(time.DateOnly)] = found
	}
	c.Check(t, map[string]any{"regime": regimes, "tiers": tiers})
}

func TestSummaryGolden(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "backtest"), "backtest.summary.") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Trades    []TradeRow `json:"signal_trades"`
				Controls  []TradeRow `json:"controls"`
				MinSample int        `json:"min_sample"`
				Picks     []struct {
					Kind     string  `json:"kind"`
					Regime   *string `json:"regime"`
					Industry *string `json:"industry"`
				} `json:"picks"`
			}
			c.Decode(t, &in)
			summary := Summarize(in.Trades, in.Controls, in.MinSample)
			picks := []*Reference{}
			for _, q := range in.Picks {
				picks = append(picks, Pick(summary, q.Kind, q.Regime, q.Industry))
			}
			c.Check(t, map[string]any{"summary": summary, "picks": picks})
		})
	}
}
