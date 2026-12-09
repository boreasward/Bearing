package mcp_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

type rawArgs = json.RawMessage

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestGetConceptMatchesExport(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	catalog := s.call(env("brief", "concept"), "get_concept", `{}`)
	if err := contracttest.Exact(repoFile(t, "backend", "testdata", "mcp", "results", "get_concept.json"), catalog.Data); err != nil {
		t.Errorf("the catalog (%s):\n%v", catalog.Error, err)
	}
	if blank := s.call(env("brief", "concept"), "get_concept", `{"concept_id":""}`); string(blank.Data) != string(catalog.Data) {
		t.Errorf("an empty id is the catalog: %s", blank.Error)
	}
	cards := decode[map[string]json.RawMessage](t, repoFile(t, "backend", "testdata", "mcp", "results", "concept_cards.json"))
	if len(cards) < 40 {
		t.Fatalf("%d cards", len(cards))
	}
	for ref, want := range cards {
		out := s.call(env("brief", "concept"), "get_concept", string(mustJSON(t, map[string]string{"concept_id": ref})))
		if out.Error != "" {
			t.Errorf("%s: %s", ref, out.Error)
		} else if err := contracttest.Exact(want, out.Data); err != nil {
			t.Errorf("%s:\n%v", ref, err)
		}
	}
	for _, ref := range []string{"indicator.nope", "Plan.stop", "concept:plan.stop@0"} {
		out := s.call(env("brief", "concept"), "get_concept", string(mustJSON(t, map[string]string{"concept_id": ref})))
		if out.Error != "invalid_argument: 未知概念 "+ref+"，不给 id 可取全部列表" {
			t.Errorf("%s: %q", ref, out.Error)
		}
	}
}

func TestSaveSummary(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	const refusal = "invalid_argument: text 需为 1–300 字"
	for _, args := range []string{`{"text":""}`, `{"text":"` + strings.Repeat("字", 301) + `"}`} {
		if out := s.call(env("brief", "summary"), "save_summary", args); out.Error != refusal {
			t.Errorf("%d bytes: %q", len(args), out.Error)
		}
	}
	briefs := func() (n int) {
		if err := s.conn.Raw("SELECT count(*) FROM v3_briefs WHERE session = '2026-11-04'").Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	if briefs() != 0 {
		t.Fatalf("the seed has a brief of the session")
	}
	out := s.call(env("brief", "summary"), "save_summary", `{"text":"一只新信号已出计划，持仓照旧。"}`)
	if out.Error != "" {
		t.Fatal(out.Error)
	}
	if err := contracttest.Equivalent(repoFile(t, "backend", "testdata", "fixtures", "tool_results", "save_summary.json"), out.Data); err != nil {
		t.Errorf("the row:\n%v", err)
	}
	// a second summary replaces the first and leaves the rest of the brief alone
	if err := s.conn.Exec("UPDATE v3_briefs SET status = 'final', draft_md = '草稿'").Error; err != nil {
		t.Fatal(err)
	}
	again := decode[struct {
		Status  string `json:"status"`
		DraftMD string `json:"draft_md"`
		Summary string `json:"summary"`
	}](t, s.call(env("brief", "summary"), "save_summary", `{"text":"`+strings.Repeat("字", 300)+`"}`).Data)
	if again.Status != "final" || again.DraftMD != "草稿" || again.Summary != strings.Repeat("字", 300) || briefs() != 1 {
		t.Errorf("again %+v, %d rows", again, briefs())
	}
}
