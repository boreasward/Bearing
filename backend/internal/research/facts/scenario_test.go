package facts_test

// The database scenarios of contracts/scenarios (scripts/contracts/export_scenario_cases.py): the rows Python seeded
// are loaded into a throwaway schema, and the Go step must return what the Python step returned on them.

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
)

func emptySchema(t *testing.T) *gorm.DB { return dbtest.Migrated(t) }

type scenario struct {
	golden.Case
	conn *gorm.DB
	asOf facts.AsOf
	args json.RawMessage
	want map[string]json.RawMessage
}

// loadScenario is a schema holding the case's rows, with the config the exporter used.
func loadScenario(t *testing.T, name string) scenario {
	t.Helper()
	s := scenario{Case: golden.Named(t, golden.LoadContract(t, "scenarios"), name), conn: emptySchema(t)}
	var in struct {
		Session indicators.Date     `json:"session"`
		Cutoff  time.Time           `json:"cutoff"`
		Args    json.RawMessage     `json:"args"`
		Tables  map[string][]string `json:"tables"`
	}
	s.Decode(t, &in)
	cfg, err := config.LoadAssistant(t.TempDir() + "/absent.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Workbench.TotalCap = 0.8
	s.asOf = facts.AsOf{Session: in.Session.T(), Cutoff: in.Cutoff, Config: cfg}
	s.args = in.Args
	if err := json.Unmarshal(s.Output, &s.want); err != nil {
		t.Fatal(err)
	}
	dbtest.LoadRows(t, s.conn, in.Tables)
	return s
}

// is compares one key of the case's output.
func (s scenario) is(t *testing.T, key string, got any) {
	t.Helper()
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	diffs, err := golden.Compare(s.want[key], data)
	if err != nil {
		t.Fatalf("%s %s: %v", s.Name, key, err)
	}
	for i, diff := range diffs {
		if i == 15 {
			t.Errorf("%s %s: %d differences in total", s.Name, key, len(diffs))
			break
		}
		t.Errorf("%s %s: %s", s.Name, key, diff)
	}
}
