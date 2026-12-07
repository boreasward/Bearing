package checkup_test

import (
	"testing"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

const module = "checkup"

type barsInput struct {
	Bars        []indicators.Bar
	First, Step int
	ATR         *decimal.Decimal
	Close       decimal.Decimal
	Rows        []indicators.Observation
}

func TestGoldenRun(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, module), "checkup.run.") {
		var in barsInput
		c.Decode(t, &in)
		c.Check(t, checkup.Run(in.Bars, signals.Default()))
	}
}

func TestGoldenWalk(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, module), "checkup.walk.") {
		var in barsInput
		c.Decode(t, &in)
		out := []any{}
		for end := in.First; end <= len(in.Bars); end += in.Step {
			r := checkup.Run(in.Bars[:end], signals.Default())
			out = append(out, map[string]any{"end": end, "status": r.Status, "trend": r.Trend, "prev": r.PrevTrend,
				"reasons": r.Reasons, "nearest": checkup.Nearest(r.Levels, r.Close.D(), 4)})
		}
		c.Check(t, out)
	}
}

func TestGoldenLevels(t *testing.T) {
	sizes := map[string]int{"checkup.levels.gaps_and_big_bar": 4, "checkup.levels.no_atr": 2}
	cases := golden.Load(t, module)
	for name, n := range sizes {
		c := golden.Named(t, cases, name)
		var in barsInput
		c.Decode(t, &in)
		levels := checkup.KeyLevels(in.Bars, swings.Find(in.Bars, 3), in.ATR, signals.Default())
		c.Check(t, map[string]any{"levels": levels, "nearest": checkup.Nearest(levels, in.Close, n)})
	}
}

func TestGoldenBackground(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, module), "checkup.background.") {
		var in barsInput
		c.Decode(t, &in)
		quarters := indicators.FinancialSeries(in.Rows, 12)
		c.Check(t, map[string]any{"pe": checkup.TTMPE(quarters, in.Close),
			"range": checkup.PERange(quarters, in.Bars), "growth": checkup.YoYGrowth(quarters)})
	}
}

func TestGoldenConstants(t *testing.T) {
	golden.Named(t, golden.Load(t, module), "checkup.constants").
		Check(t, map[string]any{"trend": checkup.TrendText, "level": checkup.LevelText, "min_bars": checkup.MinBars})
}
