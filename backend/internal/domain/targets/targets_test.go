package targets_test

import (
	"testing"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/targets"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

type levelArg struct{ Price, Kind string }

func levels(args []levelArg) []targets.Level {
	out := make([]targets.Level, len(args))
	for i, a := range args {
		out[i] = targets.Level{Price: basis.MustParse(a.Price), Kind: a.Kind}
	}
	return out
}

func TestGoldenTrancheShares(t *testing.T) {
	for _, c := range contracttest.Cases(t, "targets", "tranche_shares") {
		var args struct{ Quantity int64 }
		c.Decode(t, &args)
		c.Check(t, targets.TrancheShares(args.Quantity))
	}
}

func TestGoldenSignalLevels(t *testing.T) {
	for _, c := range contracttest.Cases(t, "targets", "signal_levels") {
		var args struct {
			Close, Atr string
			SignalStop string `json:"signal_stop"`
			Levels     []levelArg
			LevelText  map[string]string `json:"level_text"`
		}
		c.Decode(t, &args)
		got, err := targets.SignalLevels(basis.MustParse(args.Close), basis.MustParse(args.Atr), basis.MustParse(args.SignalStop),
			levels(args.Levels), args.LevelText)
		if err != nil {
			if c.Error == nil || *c.Error != err.Error() {
				t.Errorf("%s: error %v", c.Name, err)
			}
			continue
		}
		var near *basis.Dec
		if got.NearResistance != nil {
			v := basis.D(*got.NearResistance)
			near = &v
		}
		c.Check(t, map[string]any{
			"entry_low": basis.D(got.EntryLow), "entry_high": basis.D(got.EntryHigh), "stop": basis.D(got.Stop),
			"target1": basis.D(got.Target1), "target2": basis.D(got.Target2), "target3": basis.D(got.Target3),
			"target_sources": got.TargetSources, "risk": basis.D(got.Risk), "near_resistance": near, "warnings": got.Warnings,
		})
	}
}

func TestGoldenAdoptedTargets(t *testing.T) {
	d := func(s string) decimal.Decimal { return basis.MustParse(s) }
	for _, c := range contracttest.Cases(t, "targets", "adopted_targets") {
		var args struct {
			Cost, Close, Stop, Atr string
			Levels                 []levelArg
			LevelText              map[string]string `json:"level_text"`
		}
		c.Decode(t, &args)
		got := targets.AdoptedTargets(d(args.Cost), d(args.Close), d(args.Stop), d(args.Atr), levels(args.Levels), args.LevelText)
		c.Check(t, map[string]any{
			"target1": basis.D(got.Target1), "target2": basis.D(got.Target2), "target3": basis.D(got.Target3),
			"target_sources": got.TargetSources,
		})
	}
}
