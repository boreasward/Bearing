package facts_test

// The database scenarios of contracts/scenarios (scripts/contracts/export_scenario_cases.py): the rows Python seeded
// are loaded into a throwaway schema, and the Go step must return what the Python step returned on them.

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
)

func emptySchema(t *testing.T) *gorm.DB {
	t.Helper()
	conn, _ := dbtest.Schema(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, cfg.MigrationsDir, true); err != nil {
		t.Fatal(err)
	}
	return conn
}

type scenario struct {
	golden.Case
	conn *gorm.DB
	asOf facts.AsOf
	args json.RawMessage
	want map[string]json.RawMessage
}

// loadTables inserts the dumped rows as they were.
func loadTables(t *testing.T, conn *gorm.DB, rows map[string][]string) {
	t.Helper()
	// parents before the rows that point at them
	order := []string{"v3_runs", "v3_plans", "v3_trades", "v3_cash_flows", "v3_backtest_runs"}
	var tables []string
	for _, table := range order {
		if rows[table] != nil {
			tables = append(tables, table)
		}
	}
	for table := range rows {
		if !slices.Contains(order, table) {
			tables = append(tables, table)
		}
	}
	for _, table := range tables {
		for _, row := range rows[table] {
			insert := fmt.Sprintf("INSERT INTO %s SELECT * FROM json_populate_record(NULL::%s, $1::json)", table, table)
			if err := conn.Exec(insert, row).Error; err != nil {
				t.Fatalf("%s: %v\n%s", table, err, row)
			}
		}
		// the ids were given, so the sequence has to follow them
		var sequence *string
		err := conn.Raw("SELECT CASE WHEN EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = "+
			"current_schema() AND table_name = ? AND column_name = 'id' AND data_type IN ('bigint', 'integer')) "+
			"THEN pg_get_serial_sequence(?, 'id') END", table, table).Row().Scan(&sequence)
		if err != nil {
			t.Fatal(err)
		}
		if sequence != nil {
			if err := conn.Exec(fmt.Sprintf("SELECT setval('%s', (SELECT max(id) FROM %s))", *sequence, table)).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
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
	loadTables(t, s.conn, in.Tables)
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
