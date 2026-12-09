package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/agent/mcp"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// unwrapped is a reply with the JSON text of a tool answer parsed, so that key order does not matter.
func unwrapped(t *testing.T, line []byte) any {
	t.Helper()
	reply := decode[map[string]any](t, line)
	result, _ := reply["result"].(map[string]any)
	content, _ := result["content"].([]any)
	for _, item := range content {
		block := item.(map[string]any)
		block["text"] = decode[any](t, []byte(block["text"].(string)))
	}
	return reply
}

func TestJSONRPCCases(t *testing.T) {
	cases := decode[[]struct {
		Name    string            `json:"name"`
		Mode    string            `json:"mode"`
		Lines   []string          `json:"lines"`
		Replies []json.RawMessage `json:"replies"`
	}](t, repoFile(t, "backend", "testdata", "mcp", "jsonrpc.json"))
	s := newSurface(t, contracttest.MCPSeededDB(t))
	for _, tc := range cases {
		var out bytes.Buffer
		in := strings.NewReader(strings.Join(tc.Lines, "\n") + "\n")
		if err := mcp.Serve(context.Background(), s.d, env(tc.Mode, "rpc-"+tc.Name), in, &out); err != nil {
			t.Fatalf("%s: %v", tc.Name, err)
		}
		var got, want []any
		for _, line := range bytes.Split(bytes.TrimRight(out.Bytes(), "\n"), []byte("\n")) {
			if len(line) > 0 {
				got = append(got, unwrapped(t, line))
			}
		}
		for _, reply := range tc.Replies {
			want = append(want, unwrapped(t, reply))
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %s", tc.Name, out.String())
		}
	}
}

// Python writes the envelope with "ref" first and keeps Chinese as it is; the last line needs no newline.
func TestServeWritesLikePython(t *testing.T) {
	s := newSurface(t, contracttest.MCPSeededDB(t))
	var out bytes.Buffer
	in := strings.NewReader(`{"jsonrpc":"2.0","id":1.5,"method":"tools/call","params":{"name":"没有","arguments":{}}}`)
	if err := mcp.Serve(context.Background(), s.d, env("chat", "wire"), in, &out); err != nil {
		t.Fatal(err)
	}
	const want = `{"jsonrpc": "2.0", "id": 1.5, "result": {"content": [{"type": "text", "text": "{\"ref\": \"call:1\", \"error\": \"unknown_tool\"}"}], "isError": true}}` + "\n"
	if out.String() != want {
		t.Errorf("got  %swant %s", out.String(), want)
	}
}
