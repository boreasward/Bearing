package collect_test

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type attempt struct {
	N         int        `json:"n"`
	Kind      httpx.Kind `json:"kind"`
	Status    int        `json:"status"`
	ElapsedMS int        `json:"elapsed_ms"`
}

func attempts(in []attempt) []httpx.Attempt {
	var out []httpx.Attempt
	for _, a := range in {
		out = append(out, httpx.Attempt{N: a.N, Kind: a.Kind, Status: a.Status, ElapsedMS: a.ElapsedMS})
	}
	return out
}

func TestTallyRowMatchesPython(t *testing.T) {
	for _, c := range golden.Cases(t, "collect", "") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Family  string         `json:"family"`
				Targets []string       `json:"targets"`
				Detail  map[string]any `json:"detail"`
				Scope   string         `json:"scope"`
				RunID   *string        `json:"run_id"`
				Steps   []struct {
					Op         string            `json:"op"`
					Target     string            `json:"target"`
					Attempts   []attempt         `json:"attempts"`
					ElapsedMS  int               `json:"elapsed_ms"`
					Message    string            `json:"message"`
					Kind       httpx.Kind        `json:"kind"`
					Status     int               `json:"status"`
					Rows       *int              `json:"rows"`
					Latest     *string           `json:"latest"`
					SourceUsed *string           `json:"source_used"`
					Fallback   *collect.Fallback `json:"fallback"`
					Reason     string            `json:"reason"`
				} `json:"steps"`
			}
			c.Decode(t, &in)
			tally := collect.NewTally(in.Family, "v3", in.Targets...)
			for key, value := range in.Detail {
				tally.Detail[key] = value
			}
			for _, s := range in.Steps {
				booking := collect.Booking{Rows: s.Rows, Latest: s.Latest, Fallback: s.Fallback}
				if s.SourceUsed != nil {
					booking.Source = *s.SourceUsed
				}
				switch s.Op {
				case "skip":
					tally.Skip(s.Reason)
				case "ok":
					tally.OK(s.Target, attempts(s.Attempts), s.ElapsedMS, booking)
				case "error":
					total := s.ElapsedMS
					tally.Fail(s.Target, &httpx.Error{Message: s.Message, Kind: s.Kind, Status: s.Status,
						Attempts: attempts(s.Attempts), TotalMS: &total}, booking)
				default:
					tally.Fail(s.Target, fmt.Errorf("%s", s.Message), booking)
				}
			}
			row := tally.Row(collect.RowParams{Trigger: "scheduled", RunID: in.RunID, Scope: in.Scope,
				Session:    time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC),
				StartedAt:  time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC),
				FinishedAt: time.Date(2026, 12, 5, 1, 2, 3, 450_000_000, time.UTC)})
			got := collect.RowJSON(row)
			delete(got, "id") // not part of tally.row
			c.Check(t, got)
		})
	}
}

func TestTallyKeepsSixHundredTargets(t *testing.T) {
	tally := collect.NewTally("bars", "v3")
	for i := 0; i < 603; i++ {
		tally.OK("T"+strconv.Itoa(1000+i), nil, 0, collect.Booking{Source: "yfinance"})
	}
	row := tally.Row(collect.RowParams{Trigger: "scheduled", Scope: "daily"})
	if got := len(row.Detail["targets"].([]collect.Record)); got != 600 {
		t.Errorf("targets kept: %d", got)
	}
	if row.Detail["targets_truncated"] != 3 {
		t.Errorf("truncated: %v", row.Detail["targets_truncated"])
	}
	// the totals are taken before clipping
	if row.OKCount != 603 || row.Detail["source_counts"].(map[string]int)["yfinance"] != 603 {
		t.Errorf("counts: %d %v", row.OKCount, row.Detail["source_counts"])
	}
	// a success without fetch data books no attempts, status or time
	first := tally.RecordFor("T1000")
	if first.Attempts != nil || first.HTTPStatus != nil || first.ElapsedMS != nil {
		t.Errorf("record: %+v", first)
	}
}
