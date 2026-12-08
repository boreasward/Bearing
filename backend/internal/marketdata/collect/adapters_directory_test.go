package collect_test

// Who keeps SEC's ticker directory for whom when one source serves several targets and families, as in one collection
// call: what each fetch asks and how many attempts it records, compared with Python.

import (
	"context"
	"net/http"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
)

func TestSECTickerDirectoryIsKeptLikePython(t *testing.T) {
	for _, c := range golden.Cases(t, "adapters/sec_directory", "") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				textInput
				Steps []struct {
					Family string `json:"family"`
					Ticker string `json:"ticker"`
				} `json:"steps"`
			}
			c.Decode(t, &in)
			r := newTextRun(t, in.textInput)
			var asked []string
			r.asked = func(request *http.Request) { asked = append(asked, request.URL.String()) }
			sources := r.sources(t, in.textInput) // one SEC source for every step
			end := date(in.Session)
			steps := []map[string]any{}
			for _, step := range in.Steps {
				asked = []string{}
				out, err := find(t, sources, step.Family).Sources[0].Fetch(context.Background(), collect.Request{
					Target: step.Ticker, Session: end, Start: end.AddDate(0, 0, -420), End: end, Now: in.Now})
				outcome := map[string]any{}
				if err != nil {
					outcome = secFailure(err)
				} else {
					outcome["attempts"] = attemptsOf(out)
				}
				outcome["requested"] = asked
				steps = append(steps, outcome)
			}
			c.Check(t, map[string]any{"steps": steps})
		})
	}
}
