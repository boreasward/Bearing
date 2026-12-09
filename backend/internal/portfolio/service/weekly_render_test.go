package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

func TestRenderWeeklyGolden(t *testing.T) {
	cases := golden.Cases(t, "weekly", "render_weekly.")
	if len(cases) < 4 {
		t.Fatalf("%d cases", len(cases))
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Summary map[string]json.RawMessage `json:"summary"`
				AsOf    time.Time                  `json:"as_of"`
			}
			c.Decode(t, &in)
			var pairs [][]any
			if err := json.Unmarshal(in.Summary["tag_counts"], &pairs); err != nil {
				t.Fatal(err)
			}
			delete(in.Summary, "tag_counts")
			rest, err := json.Marshal(in.Summary)
			if err != nil {
				t.Fatal(err)
			}
			var summary retrospect.Summary
			if err := json.Unmarshal(rest, &summary); err != nil {
				t.Fatal(err)
			}
			for _, pair := range pairs {
				summary.TagCounts = append(summary.TagCounts,
					retrospect.TagCount{Text: pair[0].(string), Count: int(pair[1].(float64))})
			}
			var want string
			if err := json.Unmarshal(c.Output, &want); err != nil {
				t.Fatal(err)
			}
			if got := service.RenderWeekly(summary, in.AsOf); got != want {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}
