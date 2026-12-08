package regime_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

const module = "regime"

func TestGoldenLabel(t *testing.T) {
	c := golden.Named(t, golden.Load(t, module), "regime.label")
	var in []struct {
		Eligible200 int     `json:"eligible_200"`
		Pct200      float64 `json:"pct_200"`
		Pct50       float64 `json:"pct_50"`
	}
	c.Decode(t, &in)
	var got []string
	for _, b := range in {
		got = append(got, regime.Label(indicators.BreadthView{Eligible200: b.Eligible200, Pct200: &b.Pct200, Pct50: &b.Pct50}))
	}
	c.Check(t, got)
}

// pair reads the exporter's [name, value] lists.
type pair[T any] struct {
	Name  string
	Value T
}

func (p *pair[T]) UnmarshalJSON(data []byte) error {
	var raw [2]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if err := json.Unmarshal(raw[0], &p.Name); err != nil {
		return err
	}
	return json.Unmarshal(raw[1], &p.Value)
}

func TestGoldenSnapshot(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, module), "regime.snapshot.") {
		var in struct {
			Session string
			Shapes  [][]indicators.Bar
			Pool    []pair[int]
			ETFs    []pair[[]indicators.Bar]
			SPY     []indicators.Bar
			Macro   []pair[[]indicators.MacroObservation]
			Status  map[string]string
		}
		c.Decode(t, &in)
		session, err := time.Parse(time.DateOnly, in.Session)
		if err != nil {
			t.Fatal(err)
		}
		pool := map[string][]indicators.Bar{}
		for _, p := range in.Pool {
			pool[p.Name] = in.Shapes[p.Value]
		}
		var etfs []regime.ETF
		for _, p := range in.ETFs {
			etfs = append(etfs, regime.ETF{Symbol: p.Name, Bars: p.Value})
		}
		var macro []regime.MacroSeries
		for _, p := range in.Macro {
			macro = append(macro, regime.MacroSeries{ID: p.Name, Rows: p.Value})
		}
		c.Check(t, regime.Take(regime.Inputs{Session: session, PoolBars: pool, ETFs: etfs, SPY: in.SPY, Macro: macro,
			MacroStatus: in.Status}))
	}
}
