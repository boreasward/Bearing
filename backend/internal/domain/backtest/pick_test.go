package backtest_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// testdata/pick.json holds what analysis.backtest_stats.pick gives for a stored summary: the page passes the stored
// cell through, extra and missing keys included.
func TestPickOnAStoredSummaryMatchesPython(t *testing.T) {
	data, err := os.ReadFile("testdata/pick.json")
	if err != nil {
		t.Fatal(err)
	}
	var in struct {
		Summary backtest.Summary `json:"summary"`
		Picks   []struct {
			Kind     string          `json:"kind"`
			Regime   *string         `json:"regime"`
			Industry *string         `json:"industry"`
			Want     json.RawMessage `json:"want"`
		} `json:"picks"`
	}
	if err := json.Unmarshal(data, &in); err != nil {
		t.Fatal(err)
	}
	for _, c := range in.Picks {
		got, err := json.Marshal(backtest.Pick(in.Summary, c.Kind, c.Regime, c.Industry))
		if err != nil {
			t.Fatal(err)
		}
		name := c.Kind
		for _, p := range []*string{c.Regime, c.Industry} {
			if p != nil {
				name += "|" + *p
			}
		}
		if err := contracttest.Exact(c.Want, got); err != nil {
			t.Errorf("%s: %v", strings.TrimSpace(name), err)
		}
	}
}
