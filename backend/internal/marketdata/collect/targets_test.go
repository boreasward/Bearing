package collect_test

import (
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
)

func TestTargets(t *testing.T) {
	facts := &collect.TargetFacts{Pool: []string{"MSFT", "AAPL"}, Holdings: []string{"NVDA", "AAPL"},
		PaperHoldings: []string{"TSM"}, ActiveChains: []string{"AMD"}, SectorETFs: []string{"SMH", "XLK"}}
	universe := []string{"ZM", "AAPL", "SMH"}
	for _, c := range []struct {
		family, scope string
		explicit      []string
		want          string
	}{
		{"bars", "daily", nil, "SPY SMH XLK AAPL AMD MSFT NVDA TSM ZM"},
		{"earnings", "daily", nil, "AAPL AMD MSFT NVDA TSM ZM"},
		{"sector", "daily", nil, "AAPL AMD MSFT NVDA TSM ZM"},
		{"news", "daily", nil, "AAPL AMD MSFT NVDA"},
		{"fundamentals", "daily", nil, "AAPL AMD MSFT NVDA"},
		{"fred", "daily", nil, "BAMLH0A0HYM2 T10Y2Y"},
		{"universe", "daily", nil, "nasdaq100"},
		{"news", "screen_new_members", []string{"msft", "AAPL", "MSFT"}, "MSFT AAPL"},
		{"fred", "manual", []string{"t10y2y"}, "t10y2y"},
		{"news", "screen_new_members", []string{}, ""},
	} {
		got, err := collect.Targets(c.family, c.scope, c.explicit, facts, universe)
		if err != nil || strings.Join(got, " ") != c.want {
			t.Errorf("%s %s: %v %v, want %s", c.family, c.scope, got, err, c.want)
		}
	}
	for _, c := range []struct {
		family, scope string
		facts         *collect.TargetFacts
		want          string
	}{
		{"news", "nonsense", facts, "unknown scope: nonsense"},
		{"news", "manual", facts, "explicit targets required outside daily scope"},
		{"news", "daily", nil, "daily requires frozen TargetFacts from host pool/position/chain algorithms"},
	} {
		if _, err := collect.Targets(c.family, c.scope, nil, c.facts, universe); err == nil || err.Error() != c.want {
			t.Errorf("%s %s: err = %v", c.family, c.scope, err)
		}
	}
}
