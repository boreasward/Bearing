package analysis_test

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/portfolio/analysis"
)

// testdata/levels.json holds random daily bars with what analysis.checkup.key_levels gives for them.
func TestKeyLevelsMatchPython(t *testing.T) {
	data, err := os.ReadFile("testdata/levels.json")
	if err != nil {
		t.Fatal(err)
	}
	var golden struct {
		Text   map[string]string `json:"text"`
		Series []struct {
			Overrides map[string]any `json:"overrides"`
			Bars      [][]any        `json:"bars"`
			Levels    [][]string     `json:"levels"`
		} `json:"series"`
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(analysis.LevelText) != fmt.Sprint(golden.Text) {
		t.Errorf("LevelText = %v", analysis.LevelText)
	}
	for i, s := range golden.Series {
		bars := make([]retrospect.Bar, len(s.Bars))
		for j, row := range s.Bars {
			date, err := time.Parse("2006-01-02", row[0].(string))
			if err != nil {
				t.Fatal(err)
			}
			price := func(k int) string { return basis.PyFloatRepr(row[k].(float64)) }
			bars[j] = retrospect.Bar{Date: date, Volume: int64(row[5].(float64)), Bar: plan.Bar{
				Open: basis.MustParse(price(1)), High: basis.MustParse(price(2)), Low: basis.MustParse(price(3)),
				Close: basis.MustParse(price(4)),
			}}
		}
		params, err := analysis.ParamsFrom(s.Overrides)
		if err != nil {
			t.Fatal(err)
		}
		got, err := analysis.KeyLevels(bars, params)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != len(s.Levels) {
			t.Errorf("series %d: %d levels, want %d", i, len(got), len(s.Levels))
			continue
		}
		for j, level := range got {
			if have := []string{basis.PyString(level.Price), level.Kind}; fmt.Sprint(have) != fmt.Sprint(s.Levels[j]) {
				t.Errorf("series %d level %s: %v, want %v", i, strconv.Itoa(j), have, s.Levels[j])
				break
			}
		}
	}
}
