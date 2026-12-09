package portfolio_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
)

var writeTables = []string{"v3_trades", "v3_cash_flows", "v3_equity", "v3_voids", "v3_plans", "v3_plan_events"}

// rows are a database's write tables as scripts/contracts/write_parity.py dumps them: each row as PostgreSQL's JSON
// text, without the id and the clock columns, in id order.
func rows(t *testing.T, conn *gorm.DB) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	err := conn.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SET LOCAL TIME ZONE 'UTC'").Error; err != nil {
			return err
		}
		for _, table := range writeTables {
			found := []string{}
			query := "SELECT (to_jsonb(t) - ARRAY['id', 'created_at', 'updated_at'])::text FROM " + table + " t ORDER BY t.id"
			if err := tx.Raw(query).Scan(&found).Error; err != nil {
				return err
			}
			out[table] = found
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func read(t *testing.T, name string, into any) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contracttest.Root(t), "backend", "testdata", "writes", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// TestWriteSequenceMatchesPython replays testdata/writes/sequence.json on the seed database: every status, answer and
// table change is the one Python's page service produced (expected.json).
func TestWriteSequenceMatchesPython(t *testing.T) {
	var sequence struct {
		SetupSQL []string `json:"setup_sql"`
		Steps    []struct {
			Name string          `json:"name"`
			Path string          `json:"path"`
			Body json.RawMessage `json:"body"`
			Kind string          `json:"kind"`
		} `json:"steps"`
	}
	var expected struct {
		Steps []struct {
			Name    string              `json:"name"`
			Status  int                 `json:"status"`
			Body    json.RawMessage     `json:"body"`
			Changed map[string][]string `json:"changed"`
		} `json:"steps"`
	}
	read(t, "sequence.json", &sequence)
	read(t, "expected.json", &expected)
	if len(sequence.Steps) == 0 || len(sequence.Steps) != len(expected.Steps) {
		t.Fatalf("%d steps, %d expectations: export again", len(sequence.Steps), len(expected.Steps))
	}

	conn := contracttest.SeededDB(t)
	for _, statement := range sequence.SetupSQL {
		if err := conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	engine := portfolio.New(portfolio.Deps{
		DB: conn, Now: func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
	})
	before := rows(t, conn)
	for i, step := range sequence.Steps {
		want := expected.Steps[i]
		if want.Name != step.Name {
			t.Fatalf("step %d is %s, the expectation is of %s: export again", i, step.Name, want.Name)
		}
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, step.Path, bytes.NewReader(step.Body))
		request.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(recorder, request)
		if recorder.Code != want.Status {
			t.Fatalf("%s: status %d, want %d: %s", step.Name, recorder.Code, want.Status, recorder.Body)
		}
		if err := contracttest.Equivalent(want.Body, recorder.Body.Bytes()); err != nil {
			t.Errorf("%s: %v", step.Name, err)
		}
		after := rows(t, conn)
		for _, table := range writeTables {
			changed := !slices.Equal(after[table], before[table])
			expectedRows, expectedChange := want.Changed[table]
			switch {
			case changed != expectedChange:
				t.Errorf("%s: %s changed = %v, Python's changed = %v", step.Name, table, changed, expectedChange)
			case changed && !slices.Equal(after[table], expectedRows):
				for j, row := range after[table] {
					if j >= len(expectedRows) || row != expectedRows[j] {
						t.Errorf("%s: %s row %d\n go     %s\n python %s", step.Name, table, j, row, at(expectedRows, j))
						break
					}
				}
				if len(after[table]) != len(expectedRows) {
					t.Errorf("%s: %s has %d rows, Python's %d", step.Name, table, len(after[table]), len(expectedRows))
				}
			}
			if changed && (recorder.Code != http.StatusOK || step.Kind != "") {
				t.Errorf("%s: %s changed by a step that must not write", step.Name, table)
			}
		}
		if t.Failed() {
			t.FailNow()
		}
		before = after
	}
}

func at(values []string, i int) string {
	if i < len(values) {
		return values[i]
	}
	return "<no row>"
}
