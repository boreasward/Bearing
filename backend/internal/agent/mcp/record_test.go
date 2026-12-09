package mcp_test

import (
	"crypto/sha256"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

type pythonRow struct {
	Seq          int     `json:"seq"`
	Tool         string  `json:"tool"`
	Result       any     `json:"result"`
	ResultSha256 *string `json:"result_sha256"`
	Error        *string `json:"error"`
	Truncated    bool    `json:"truncated"`
}

func text(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

// The rows are those Python recorded for the same calls on the same rows: the hash and the byte count are of the
// serialised result, so they hold only if every number and string is written as Python writes it.
func TestResultHashesMatchPython(t *testing.T) {
	contract := decode[struct {
		Calls []struct {
			Tool  string         `json:"tool"`
			Args  map[string]any `json:"args"`
			Limit *int           `json:"tool_result_max_bytes"`
		} `json:"calls"`
		Rows []pythonRow `json:"rows"`
	}](t, repoFile(t, "backend", "testdata", "mcp", "tool_calls.json"))
	s := newSurface(t, contracttest.MCPSeededDB(t))
	raw := decode[struct {
		Calls []struct {
			Args rawArgs `json:"args"`
		} `json:"calls"`
	}](t, repoFile(t, "backend", "testdata", "mcp", "tool_calls.json"))
	for i, call := range contract.Calls {
		e := env("chat", "tool-calls")
		if call.Limit != nil {
			e.Cfg.V3.ToolResultMaxBytes = *call.Limit
		}
		s.call(e, call.Tool, string(raw.Calls[i].Args))
	}
	got := s.records("tool-calls")
	if len(got) != len(contract.Rows) {
		t.Fatalf("%d rows, want %d", len(got), len(contract.Rows))
	}
	for i, want := range contract.Rows {
		row := got[i]
		if row.Seq != want.Seq || row.Tool != want.Tool || text(row.ResultSha256) != text(want.ResultSha256) ||
			text(row.Error) != text(want.Error) || row.Truncated != want.Truncated {
			t.Errorf("row %d %s: hash %s error %s truncated %t\n    want hash %s error %s truncated %t", want.Seq, want.Tool,
				text(row.ResultSha256), text(row.Error), row.Truncated, text(want.ResultSha256), text(want.Error), want.Truncated)
		}
		// the stored result, byte counts included; the clock columns of a plan differ
		stored := decode[any](t, []byte(row.Result))
		if err := contracttest.Equivalent(mustJSON(t, want.Result), mustJSON(t, stored)); err != nil {
			t.Errorf("row %d %s result:\n%v", want.Seq, want.Tool, err)
		}
	}
}

func TestRecordTruncatesByUTF8Bytes(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	// {"error": "unknown_argument: 中"} is 33 bytes and 31 characters
	const serialized = `{"error": "unknown_argument: 中"}`
	for limit, stored := range map[int]string{
		len(serialized):     `{"error": "unknown_argument: 中"}`,
		len(serialized) - 1: `{"bytes": ` + strconv.Itoa(len(serialized)) + `, "truncated": true}`,
	} {
		session := fmt.Sprintf("bytes-%d", limit)
		e := env("chat", session)
		e.Cfg.V3.ToolResultMaxBytes = limit
		out := s.call(e, "get_market", `{"中":1}`)
		if out.Error != "unknown_argument: 中" || out.Ref != "call:1" {
			t.Errorf("the answer is whole whatever is stored: %+v", out)
		}
		row := s.records(session)[0]
		if row.Result != stored || row.Truncated != strings.Contains(stored, "truncated") {
			t.Errorf("limit %d: %s truncated=%t", limit, row.Result, row.Truncated)
		}
	}
	// a result is hashed over everything, stored or not
	e := env("chat", "hash")
	e.Cfg.V3.ToolResultMaxBytes = 1
	out := s.call(e, "get_earnings", `{"ticker":"ZZZZ"}`)
	row := s.records("hash")[0]
	want := fmt.Sprintf("%x", sha256.Sum256([]byte("null")))
	if string(out.Data) != "null" || text(row.ResultSha256) != want || row.Result != `{"bytes": 4, "truncated": true}` {
		t.Errorf("data %s row %+v", out.Data, row)
	}
}

func TestRefFallsBackToCallZero(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	if err := s.conn.Exec("ALTER TABLE v3_tool_calls ADD CONSTRAINT refuse CHECK (agent_session <> 'full')").Error; err != nil {
		t.Fatal(err)
	}
	out := s.call(env("chat", "full"), "get_market", `{}`)
	if out.Ref != "call:0" || out.Error != "" || len(out.Data) == 0 || string(out.Data) == "null" {
		t.Errorf("answer %+v", out)
	}
	if rows := s.records("full"); len(rows) != 0 {
		t.Errorf("rows %+v", rows)
	}
}

func TestSeqPerAgentSession(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	var refs []string
	for _, session := range []string{"a", "a", "b", "a", "b"} {
		refs = append(refs, s.call(env("chat", session), "get_market", `{}`).Ref)
	}
	if got := strings.Join(refs, " "); got != "call:1 call:2 call:1 call:3 call:2" {
		t.Errorf("refs %s", got)
	}
}
