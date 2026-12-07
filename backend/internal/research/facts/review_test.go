package facts_test

// The plan review against the database tests of the Python one (tests/test_v3_review.py): every call they make is
// replayed from the rows it started with, and must give the same changes, plans and events.

import (
	"encoding/json"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/model"
)

func eventRows(events []model.PlanEvent) []map[string]any {
	out := []map[string]any{}
	for _, e := range events {
		out = append(out, map[string]any{"id": e.ID, "plan_id": e.PlanID, "session": indicators.Date(e.Session),
			"event": e.Event, "reason": e.Reason, "before": e.Before, "after": e.After, "source": e.Source, "refs": e.Refs})
	}
	return out
}

// tableRows is what a table holds, in the shape the exporter dumps it.
func tableRows(t *testing.T, conn *gorm.DB, table, minus string) []string {
	t.Helper()
	out := []string{}
	err := conn.Raw("SELECT (to_jsonb(t)" + minus + ")::text FROM " + table + " t ORDER BY id").Scan(&out).Error
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameRows(t *testing.T, label string, want, got []string) {
	t.Helper()
	if len(want) != len(got) {
		t.Errorf("%s: want %d rows, got %d\n%v", label, len(want), len(got), got)
		return
	}
	for i := range want {
		diffs, err := golden.Compare(json.RawMessage(want[i]), json.RawMessage(got[i]))
		if err != nil {
			t.Fatal(err)
		}
		for _, diff := range diffs {
			t.Errorf("%s[%d]: %s", label, i, diff)
		}
	}
}

func defaultConfig(t *testing.T) config.Assistant {
	t.Helper()
	cfg, err := config.LoadAssistant(t.TempDir() + "/absent.json")
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestReviewMatchesPython(t *testing.T) {
	cases := golden.Prefixed(t, golden.LoadContract(t, "scenarios"), "review.")
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Calls []struct {
					Session indicators.Date     `json:"session"`
					Cutoff  time.Time           `json:"cutoff"`
					Tables  map[string][]string `json:"tables"`
				} `json:"calls"`
			}
			c.Decode(t, &in)
			var out struct {
				Calls []struct {
					Result json.RawMessage `json:"result"`
					Plans  []string        `json:"plans"`
					Events []string        `json:"events"`
				} `json:"calls"`
			}
			if err := json.Unmarshal(c.Output, &out); err != nil {
				t.Fatal(err)
			}
			for i, call := range in.Calls {
				conn := emptySchema(t)
				dbtest.LoadRows(t, conn, call.Tables)
				var result facts.Review
				err := conn.Transaction(func(tx *gorm.DB) (err error) {
					result, err = facts.ReviewPlans(tx, facts.AsOf{Session: call.Session.T(), Cutoff: call.Cutoff,
						Config: defaultConfig(t)})
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(map[string]any{"changes": eventRows(result.Changes),
					"unchecked": result.Unchecked, "errors": result.Errors})
				if err != nil {
					t.Fatal(err)
				}
				diffs, err := golden.Compare(out.Calls[i].Result, data)
				if err != nil {
					t.Fatal(err)
				}
				for _, diff := range diffs {
					t.Errorf("call %d result: %s", i, diff)
				}
				sameRows(t, "plans", out.Calls[i].Plans, tableRows(t, conn, "v3_plans", " - 'created_at' - 'updated_at'"))
				sameRows(t, "events", out.Calls[i].Events, tableRows(t, conn, "v3_plan_events", " - 'created_at'"))
			}
		})
	}
}

// One plan whose writes fail rolls back only itself: the others are reviewed and the transaction stays usable
// (test_one_plans_failure_does_not_crash_the_run).
func TestReviewOnePlanFailureDoesNotStopTheRest(t *testing.T) {
	c := golden.Named(t, golden.LoadContract(t, "scenarios"), "review.missing_bar_marks_holding_unchecked")
	var in struct {
		Calls []struct {
			Session indicators.Date     `json:"session"`
			Cutoff  time.Time           `json:"cutoff"`
			Tables  map[string][]string `json:"tables"`
		} `json:"calls"`
	}
	c.Decode(t, &in)
	conn := emptySchema(t)
	dbtest.LoadRows(t, conn, in.Calls[0].Tables)
	if err := conn.Exec("ALTER TABLE v3_plans ADD CONSTRAINT poison CHECK (ticker <> 'AAA' OR reviewed_through IS NULL)").Error; err != nil {
		t.Fatal(err)
	}
	asOf := facts.AsOf{Session: in.Calls[0].Session.T(), Cutoff: in.Calls[0].Cutoff, Config: defaultConfig(t)}
	err := conn.Transaction(func(tx *gorm.DB) error {
		result, err := facts.ReviewPlans(tx, asOf)
		if err != nil {
			return err
		}
		if len(result.Errors) != 1 || result.Errors[0].Ticker != "AAA" || result.Errors[0].PlanID == 0 ||
			result.Errors[0].Error == "" || len(result.Changes) != 0 {
			t.Errorf("%+v", result)
		}
		var reviewed int
		return tx.Raw("SELECT count(*) FROM v3_plans WHERE reviewed_through IS NOT NULL").Row().Scan(&reviewed)
	})
	if err != nil {
		t.Fatal(err)
	}
	var untouched, others int
	if err := conn.Raw("SELECT count(*) FILTER (WHERE ticker = 'AAA' AND reviewed_through IS NULL), "+
		"count(*) FILTER (WHERE reviewed_through IS NOT NULL) FROM v3_plans").Row().Scan(&untouched, &others); err != nil {
		t.Fatal(err)
	}
	if untouched != 1 || others != 2 {
		t.Errorf("the failing plan: %d untouched, %d others reviewed", untouched, others)
	}
}
