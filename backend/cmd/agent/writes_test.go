package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// writtenTables are the tables a write tool may change, as scripts/contracts/export_mcp_cases.py dumps them.
var writtenTables = []string{
	"v3_verdicts", "v3_signals", "v3_plans", "v3_plan_events", "v3_holding_reviews", "v3_briefs", "v3_trades",
	"v3_cash_flows", "v3_equity", "v3_voids", "watchlist_items",
}

type step struct {
	Name     string          `json:"name"`
	Mode     string          `json:"mode"`
	Tool     string          `json:"tool"`
	Kind     string          `json:"kind"`
	Args     json.RawMessage `json:"args"`
	SetupSQL []string        `json:"setup_sql"`
}

type expectedStep struct {
	Name     string              `json:"name"`
	Envelope json.RawMessage     `json:"envelope"`
	Changed  map[string][]string `json:"changed"`
}

type sequence struct {
	SetupSQL []string `json:"setup_sql"`
	Steps    []step   `json:"steps"`
	expected []expectedStep
}

func writeSequence(t *testing.T) sequence {
	t.Helper()
	var out sequence
	var expected struct {
		Steps []expectedStep `json:"steps"`
	}
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "writes", "sequence.json"), &out); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "writes", "expected.json"), &expected); err != nil {
		t.Fatal(err)
	}
	if len(expected.Steps) != len(out.Steps) {
		t.Fatalf("%d steps, %d expected", len(out.Steps), len(expected.Steps))
	}
	out.expected = expected.Steps
	return out
}

func (s *stack) exec(statements []string) {
	s.t.Helper()
	for _, statement := range statements {
		if err := s.conn.Exec(statement).Error; err != nil {
			s.t.Fatal(err)
		}
	}
}

// dump is each table's rows in id order, as the text of their JSON without the id and the clock columns.
func (s *stack) dump() map[string]string {
	s.t.Helper()
	out := map[string]string{}
	for _, table := range writtenTables {
		var rows []string
		if err := s.conn.Raw("SELECT (to_jsonb(t) - 'id' - 'created_at' - 'updated_at')::text FROM " + table + " t ORDER BY t.id").
			Scan(&rows).Error; err != nil {
			s.t.Fatal(err)
		}
		out[table] = strings.Join(rows, "\n")
	}
	return out
}

func (s *stack) step(next step) envelope {
	s.t.Helper()
	return s.call(surfaceEnv(next.Mode, "parity-"+next.Mode, config.DefaultAssistant()), next.Tool, string(next.Args))
}

func same(t *testing.T, what string, before, after map[string]string) {
	t.Helper()
	for _, table := range writtenTables {
		if before[table] != after[table] {
			t.Errorf("%s changed %s:\n%s", what, table, after[table])
		}
	}
}

func encoded(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The steps run in order on one database, in both modes; each answers as Python did and leaves the tables as Python
// left them (AC-62).
func TestWriteSequenceMatchesPython(t *testing.T) {
	given := writeSequence(t)
	s := newStack(t)
	s.exec(given.SetupSQL)
	before := s.dump()
	for i, next := range given.Steps {
		if len(next.SetupSQL) > 0 {
			s.exec(next.SetupSQL)
			before = s.dump()
		}
		want := given.expected[i]
		out := s.step(next)
		got := map[string]any{"ref": out.Ref}
		if out.Error != "" {
			got["error"] = out.Error
			if out.Detail != nil {
				got["detail"] = out.Detail
			}
		} else {
			got["data"] = out.Data
		}
		if err := contracttest.Equivalent(want.Envelope, encoded(t, got)); err != nil {
			t.Errorf("%s answered:\n%v", next.Name, err)
		}
		after := s.dump()
		for _, table := range writtenTables {
			rows, changed := want.Changed[table]
			switch {
			case !changed && after[table] != before[table]:
				t.Errorf("%s changed %s, Python did not:\n%s", next.Name, table, after[table])
			case changed && after[table] != strings.Join(rows, "\n"):
				t.Errorf("%s %s:\n got %s\nwant %s", next.Name, table, after[table], strings.Join(rows, "\n"))
			}
		}
		before = after
		if t.Failed() {
			t.FailNow() // every later step builds on this one
		}
	}
}

// writeTools are the 13 tools that change business rows.
var writeTools = []string{
	"save_verdict", "save_plan", "save_holding_review", "save_summary", "record_trade", "record_cash_flow",
	"record_equity", "confirm_stop_order", "raise_stop", "cancel_plan", "void_record", "watchlist_add", "watchlist_remove",
}

// Every write tool has a call that must not write — unconfirmed, or a tool that takes no confirmation refusing the
// flag — and a repeat of a successful call that writes nothing more (AC-61).
func TestPreviewAndReplayAllWriteTools(t *testing.T) {
	given := writeSequence(t)
	s := newStack(t)
	s.exec(given.SetupSQL)
	seen := map[string]map[string]bool{}
	for i, next := range given.Steps {
		s.exec(next.SetupSQL)
		before := s.dump()
		out := s.step(next)
		if next.Kind != "preview" && next.Kind != "replay" {
			continue
		}
		if seen[next.Tool] == nil {
			seen[next.Tool] = map[string]bool{}
		}
		seen[next.Tool][next.Kind] = true
		same(t, next.Name+" ("+next.Kind+")", before, s.dump())
		if next.Kind == "replay" {
			// a repeat answers as the first time, or is refused as Python refuses it (save_plan: the plan is there)
			var want envelope
			if err := json.Unmarshal(given.expected[i].Envelope, &want); err != nil {
				t.Fatal(err)
			}
			if out.Error != want.Error {
				t.Errorf("%s: %q, want %q", next.Name, out.Error, want.Error)
			}
		}
		if next.Kind == "preview" {
			unconfirmed := strings.Contains(string(out.Data), `"write":false`) || strings.Contains(string(out.Data), `"write": false`)
			if !unconfirmed && out.Error != "unknown_argument: confirmed" {
				t.Errorf("%s: neither a preview nor a refusal of the flag: %s %s", next.Name, out.Error, out.Data)
			}
		}
	}
	for _, tool := range writeTools {
		if !seen[tool]["preview"] || !seen[tool]["replay"] {
			t.Errorf("%s: %v", tool, seen[tool])
		}
	}
}

// failAfter makes the owner's first statement that starts with prefix fail after it ran; the returned func removes the
// hook and says whether it fired.
func (s *stack) failAfter(prefix string) func() bool {
	s.t.Helper()
	fired := false
	if err := s.conn.Callback().Row().After("gorm:row").Register("test:fail", func(db *gorm.DB) {
		if strings.HasPrefix(db.Statement.SQL.String(), prefix) {
			fired = true
			if opened, ok := db.Statement.Dest.(*sql.Rows); ok {
				_ = opened.Close() // the statement is done; the connection must be free for the rollback
			}
			_ = db.AddError(errors.New("injected"))
		}
	}); err != nil {
		s.t.Fatal(err)
	}
	return func() bool {
		if err := s.conn.Callback().Row().Remove("test:fail"); err != nil {
			s.t.Fatal(err)
		}
		return fired
	}
}

// serials are the statements that put every serial of the written tables back where it is now.
func (s *stack) serials() []string {
	s.t.Helper()
	var out []string
	for _, table := range writtenTables {
		var name *string
		if err := s.conn.Raw("SELECT pg_get_serial_sequence(?, 'id')", table).Row().Scan(&name); err != nil {
			continue // a table without a serial id
		}
		if name == nil {
			continue
		}
		var last int64
		var called bool
		if err := s.conn.Raw("SELECT last_value, is_called FROM "+*name).Row().Scan(&last, &called); err != nil {
			s.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("SELECT setval('%s', %d, %t)", *name, last, called))
	}
	return out
}

// A tool that writes several tables, some of another service, writes all or none (AC-65): each fails after its next to
// last table, then runs again and leaves what Python left.
func TestCrossTableWritesAtomic(t *testing.T) {
	given := writeSequence(t)
	for name, failing := range map[string]string{
		"verdict_veto_pending_plan":           "UPDATE v3_plans",
		"plan_save":                           "INSERT INTO v3_plan_events",
		"watch_remove_voids_the_pending_plan": "INSERT INTO v3_plan_events",
	} {
		t.Run(name, func(t *testing.T) {
			s := newStack(t)
			s.exec(given.SetupSQL)
			i := 0
			for ; given.Steps[i].Name != name; i++ {
				s.exec(given.Steps[i].SetupSQL)
				s.step(given.Steps[i])
			}
			before, numbers := s.dump(), s.serials()
			fired := s.failAfter(failing)
			out := s.step(given.Steps[i])
			if !fired() || out.Error != "invalid_argument: injected" || out.Data != nil {
				t.Fatalf("answer %q %s", out.Error, out.Data)
			}
			same(t, "the failed call", before, s.dump())

			s.exec(numbers) // the failed attempt used up serial numbers that the expected rows count on
			again := s.step(given.Steps[i])
			var want struct {
				Data json.RawMessage `json:"data"`
			}
			if err := json.Unmarshal(given.expected[i].Envelope, &want); err != nil {
				t.Fatal(err)
			}
			if err := contracttest.Equivalent(want.Data, again.Data); err != nil {
				t.Errorf("again (%s):\n%v", again.Error, err)
			}
			after := s.dump()
			for table, rows := range given.expected[i].Changed {
				if after[table] != strings.Join(rows, "\n") {
					t.Errorf("%s:\n got %s\nwant %s", table, after[table], strings.Join(rows, "\n"))
				}
			}
		})
	}
}
