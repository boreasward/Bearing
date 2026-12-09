package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

func configured(t *testing.T) RunInput {
	t.Helper()
	in := input(t)
	if _, _, err := WriteMCPConfig(in.Workdir, MCPInput{Session: basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)),
		Mode: "chat", AgentSession: "chat-x-3", DatabaseURL: "postgresql://u@h/db"}); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestFakeRuntime(t *testing.T) {
	script, err := LoadScript(filepath.Join(repoRoot(t), "backend", "testdata", "agent", "fake_scripts", "chat_tools.json"))
	if err != nil {
		t.Fatal(err)
	}
	var called []string
	caller := func(_ context.Context, env ToolEnv, tool string, args json.RawMessage) map[string]any {
		called = append(called, env.Session.String()+" "+env.Mode+" "+env.AgentSession+" "+tool+" "+string(args))
		if len(called) == 2 {
			return map[string]any{"ref": "call:2", "error": "unknown_ticker: NOPE"}
		}
		return map[string]any{"ref": "call:1", "data": map[string]any{}}
	}
	events, err := collect(t, context.Background(), NewFake(script, caller), configured(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(called) == 0 || called[0][:22] != "2026-11-04 chat chat-x" {
		t.Fatalf("called %q", called)
	}
	var failed []Event
	for i, e := range events {
		if e.Kind == "tool_end" && e.Ref == "call:2" {
			failed = events[i-1 : i+2]
		}
	}
	if len(failed) != 3 || failed[0].Kind != "tool_start" || failed[2].Kind != "text" ||
		failed[2].Text != "["+failed[1].Tool+" 失败] unknown_ticker: NOPE" {
		t.Errorf("around the failed call: %+v", failed)
	}
	if last := events[len(events)-1].Kind; last != "done" {
		t.Errorf("last event %s", last)
	}

	text := ScriptItem{Kind: "text", Text: "a"}
	t.Run("done is added", func(t *testing.T) {
		events, err := collect(t, context.Background(), NewFake(Script{Items: []ScriptItem{text}}, nil), input(t), nil)
		if err != nil || !slices.Equal(kinds(events), []string{"text", "done"}) {
			t.Fatalf("%v %v", events, err)
		}
	})
	t.Run("an error item ends the turn", func(t *testing.T) {
		script := Script{Items: []ScriptItem{{Kind: "error", Text: "boom"}}}
		events, err := collect(t, context.Background(), NewFake(script, nil), input(t), nil)
		if err != nil || !slices.Equal(kinds(events), []string{"error"}) || events[0].Text != "boom" {
			t.Fatalf("%v %v", events, err)
		}
	})
	t.Run("cancel is seen before the next item", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		events, err := collect(t, ctx, NewFake(Script{Items: []ScriptItem{text, text, text}}, nil), input(t),
			func(Event) { cancel() })
		if err != nil || events[len(events)-1].Kind != "cancelled" || len(events) > 3 {
			t.Fatalf("%v %v", events, err)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		in := input(t)
		in.Timeout = 30 * time.Millisecond
		script := Script{Delay: 50 * time.Millisecond, Items: []ScriptItem{text, text, text}}
		events, err := collect(t, context.Background(), NewFake(script, nil), in, nil)
		if err != nil || !slices.Equal(kinds(events), []string{"text", "error"}) || events[1].Text != "timeout" {
			t.Fatalf("%v %v", events, err)
		}
	})
	t.Run("a call without a caller fails the run", func(t *testing.T) {
		_, err := collect(t, context.Background(), NewFake(Script{Items: []ScriptItem{{Call: "get_market"}}}, nil),
			configured(t), nil)
		if err == nil {
			t.Fatal("no error")
		}
	})
}

// The script of the fake runtime can only be injected into a binary built with the tag fakescript (AC-47).
func TestFakeScriptInjection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script.json")
	if err := os.WriteFile(path, []byte(`{"items": [{"kind": "text", "text": "injected"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IA_AGENT_FAKE_SCRIPT", path)
	built, err := Build(Spec{Runtime: "fake"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	events, err := collect(t, context.Background(), built, input(t), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"done"}
	if ScriptInjection {
		want = []string{"text", "done"}
	}
	if !slices.Equal(kinds(events), want) {
		t.Fatalf("ScriptInjection = %v: %v", ScriptInjection, events)
	}
	if ScriptInjection != taggedFakeScript {
		t.Fatalf("ScriptInjection = %v in this build", ScriptInjection)
	}
}

// A script marked "once" is replayed by one run; the next one fails as a runtime that cannot run does, so a shadow run
// makes the same number of attempts whatever the agenda still lists.
func TestFakeScriptOnce(t *testing.T) {
	file := filepath.Join(t.TempDir(), "script.json")
	if err := os.WriteFile(file, []byte(`{"once": true, "items": [{"kind": "done"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	script, err := LoadScript(file)
	if err != nil {
		t.Fatal(err)
	}
	fake := NewFake(script, nil)
	for run, want := range []string{"", "影子脚本已放完"} {
		out := make(chan Event, 8)
		err := fake.Run(context.Background(), RunInput{Timeout: time.Minute}, out)
		if (err == nil) != (want == "") || err != nil && err.Error() != want {
			t.Errorf("run %d: %v", run+1, err)
		}
		if got := len(out); got != 1-run {
			t.Errorf("run %d: %d events", run+1, got)
		}
	}
}
