package main

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// toolTables are the tables a write tool may change (export_mcp_cases.WRITE_TABLES).
var toolTables = []string{"v3_verdicts", "v3_signals", "v3_plans", "v3_plan_events", "v3_holding_reviews", "v3_briefs",
	"v3_trades", "v3_cash_flows", "v3_equity", "v3_voids", "watchlist_items"}

func (s *stack) tableTexts() map[string]string {
	s.t.Helper()
	out := map[string]string{}
	for _, table := range toolTables {
		var text string
		if err := s.conn.Raw("SELECT coalesce(string_agg(t::text, E'\\n' ORDER BY t.id), '') FROM " + table + " t").
			Scan(&text).Error; err != nil {
			s.t.Fatal(err)
		}
		out[table] = text
	}
	return out
}

// Half a surrogate pair has no UTF-8 form. A call that carries one is answered and fails exactly where Python's does,
// and nothing Python would have refused is written (AC-60).
func TestLoneSurrogatesMatchPython(t *testing.T) {
	var cases []struct {
		Mode     string
		Tool     json.RawMessage // encoding/json would replace the surrogate of a tool name
		Args     json.RawMessage
		Envelope envelope
		Changed  []string
	}
	if err := json.Unmarshal(repoFile(t, "backend", "testdata", "mcp", "surrogates.json"), &cases); err != nil {
		t.Fatal(err)
	}
	s := newStack(t)
	before := s.tableTexts()
	for i, tc := range cases {
		name, _ := pyapi.DecodeValue(tc.Tool).(string)
		out := s.call(surfaceEnv(tc.Mode, "surrogates-"+tc.Mode, config.DefaultAssistant()), name, string(tc.Args))
		if out.Ref != "call:0" || out.Error != tc.Envelope.Error || (out.Data == nil) != (tc.Envelope.Data == nil) {
			t.Errorf("case %d %q %s:\n  Go     %s %q %.120s\n  Python %q", i, name, tc.Args, out.Ref, out.Error, out.Data, tc.Envelope.Error)
		}
		after := s.tableTexts()
		changed := []string{}
		for _, table := range toolTables {
			if after[table] != before[table] {
				changed = append(changed, table)
			}
		}
		slices.Sort(changed)
		if !slices.Equal(changed, tc.Changed) {
			t.Errorf("case %d %s %s changed %v, Python %v", i, name, tc.Args, changed, tc.Changed)
		}
		before = after
	}
}
