package mcp_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/agent/mcp"
)

func compact(t *testing.T, data []byte) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, data); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestDefsMatchContract(t *testing.T) {
	contract := decode[map[string][]struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		InputSchema json.RawMessage `json:"input_schema"`
	}](t, repoFile(t, "backend", "testdata", "mcp", "tool_defs.json"))
	for mode, count := range map[string]int{"brief": 21, "chat": 32} {
		defs, want := mcp.DefsFor(mode), contract[mode]
		if len(defs) != count || len(want) != count {
			t.Fatalf("%s: %d tools, the contract has %d", mode, len(defs), len(want))
		}
		for i, def := range defs {
			if def.Name != want[i].Name || def.Description != want[i].Description {
				t.Errorf("%s %d: %s %q, want %s", mode, i, def.Name, def.Description, want[i].Name)
			}
			// the keys of a schema keep Python's order
			if got, expected := compact(t, def.Schema), compact(t, want[i].InputSchema); got != expected {
				t.Errorf("%s %s schema:\n got %s\nwant %s", mode, def.Name, got, expected)
			}
		}
	}
}
