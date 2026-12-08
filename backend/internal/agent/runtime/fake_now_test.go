//go:build fakescript

package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The comparison with Python pins "now": the scripted tool calls read the data as of it.
func TestFakeCutoffFollowsTheShadowMoment(t *testing.T) {
	work := t.TempDir()
	if err := os.MkdirAll(filepath.Join(work, ".pi"), 0o700); err != nil {
		t.Fatal(err)
	}
	config := `{"mcpServers": {"ia": {"args": ["mcp", "--session", "2026-11-06", "--mode", "brief", "--agent-session", "brief-2026-11-06-1"]}}}`
	if err := os.WriteFile(filepath.Join(work, ".pi", "mcp.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IA_DAILY_NOW", "2026-11-09T14:00:00Z")
	var got time.Time
	fake := NewFake(Script{Items: []ScriptItem{{Call: "get_agenda"}}},
		func(_ context.Context, env ToolEnv, _ string, _ json.RawMessage) map[string]any {
			got = env.CutoffAt
			return map[string]any{"ref": "call:1"}
		})
	out := make(chan Event, 8)
	if err := fake.Run(context.Background(), RunInput{Workdir: work, Timeout: time.Minute}, out); err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("%s", got)
	}
}
