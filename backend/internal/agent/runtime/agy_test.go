package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func agyInput(t *testing.T) RunInput {
	return RunInput{
		Prompt:  "做今天的简报",
		Workdir: t.TempDir(),
		Timeout: 20 * time.Second,
		Spec:    Spec{Runtime: "agy", Provider: AgyProvider, Model: "gemini-4-neon-high"},
	}
}

func configureFakeAgy(t *testing.T, binary string, cfg map[string]any) {
	t.Helper()
	writeJSON(t, filepath.Join(filepath.Dir(binary), "fake.json"), cfg)
}

func TestAgyStreamMapping(t *testing.T) {
	t.Run("full stream with tools, text_delta, usage, and result", func(t *testing.T) {
		binary := fakeAgy(t)
		configureFakeAgy(t, binary, map[string]any{
			"lines": []string{
				`not json diagnostic line`,
				`{"event":"init","conversation_id":"conv-001","init":{"model":"gemini-4-neon-high","permission_mode":"request-review"}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":0,"state":"DONE","step_type":"user_input"}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":1,"state":"ACTIVE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","parameters":{"Path":"/home/u/.gemini/antigravity-cli/mcp/ia/get_positions.json"}}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":1,"state":"DONE","step_type":"tool","tool_name":"read_file","tool_info":{"name":"read_file","output":"{}"}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":2,"state":"ACTIVE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"other","ToolName":"ignored"}}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":2,"state":"DONE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"other","ToolName":"ignored"},"output":"{\"ref\":\"call:99\"}"}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":3,"state":"ACTIVE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"ia","ToolName":"get_positions"}}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":3,"state":"DONE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"ia","ToolName":"get_positions"},"output":"{\"ref\":\"call:12\",\"rows\":[]}"}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":4,"state":"ACTIVE","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"ia","ToolName":"get_news"}}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":4,"state":"ERROR","step_type":"tool","tool_name":"call_mcp_tool","tool_info":{"name":"call_mcp_tool","parameters":{"ServerName":"ia","ToolName":"get_news"},"output":"{\"ref\":\"call:13\",\"error\":\"upstream\"}"}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":5,"state":"ACTIVE","step_type":"tool","tool_name":"mcp__ia__get_quote","tool_info":{}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":5,"state":"DONE","step_type":"tool","tool_name":"mcp__ia__get_quote","tool_info":{"output":"{\"content\":[{\"type\":\"text\",\"text\":\"{\\\"ref\\\":\\\"call:14\\\"}\"}]}"}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":6,"state":"ACTIVE","step_type":"tool","tool_name":"search_web","tool_info":{"name":"search_web","parameters":{"query":"NVDA"}}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":6,"state":"DONE","step_type":"tool","tool_name":"search_web","tool_info":{"name":"search_web","output":"{\"ref\":\"call:999\"}"}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":7,"state":"ACTIVE","step_type":"tool","tool_name":"read_url_content","tool_info":{"name":"read_url_content","parameters":{"url":"https://example.com"}}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":7,"state":"DONE","step_type":"tool","tool_name":"read_url_content","tool_info":{"name":"read_url_content","output":"ok"}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":8,"state":"ACTIVE","step_type":"agent_response","text_delta":"第一段"}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":8,"state":"DONE","step_type":"agent_response","text_delta":"第二段","usage":{"input_tokens":100,"output_tokens":40,"total_tokens":140}}}`,
				`{"event":"step_update","step_update":{"conversation_id":"conv-001","step_index":9,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":50,"output_tokens":10,"total_tokens":60}}}`,
				`{"event":"result","result":{"conversation_id":"conv-001","status":"SUCCESS","response":"第一段第二段"}}`,
			},
		})
		events, err := collect(t, context.Background(), NewAgy(binary), agyInput(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []wireEvent{
			{Kind: "tool_start", Tool: "get_positions", Usage: map[string]int{}},
			{Kind: "tool_end", Tool: "get_positions", Ref: "call:12", Usage: map[string]int{}},
			{Kind: "tool_start", Tool: "get_news", Usage: map[string]int{}},
			{Kind: "tool_end", Tool: "get_news", Ref: "call:13", Usage: map[string]int{}},
			{Kind: "tool_start", Tool: "get_quote", Usage: map[string]int{}},
			{Kind: "tool_end", Tool: "get_quote", Ref: "call:14", Usage: map[string]int{}},
			{Kind: "tool_start", Tool: "search_web", Usage: map[string]int{}},
			{Kind: "tool_end", Tool: "search_web", Usage: map[string]int{}},
			{Kind: "tool_start", Tool: "read_url_content", Usage: map[string]int{}},
			{Kind: "tool_end", Tool: "read_url_content", Usage: map[string]int{}},
			{Kind: "text", Text: "第一段", Usage: map[string]int{}},
			{Kind: "text", Text: "第二段", Usage: map[string]int{}},
			{Kind: "usage", Usage: map[string]int{"input": 100, "output": 40, "total": 140}},
			{Kind: "usage", Usage: map[string]int{"input": 50, "output": 10, "total": 60}},
			{Kind: "done", Usage: map[string]int{"input": 150, "output": 50, "total": 200}},
		}
		if got := wire(events); !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
	})

	t.Run("result response fallback when no text_delta", func(t *testing.T) {
		binary := fakeAgy(t)
		configureFakeAgy(t, binary, map[string]any{
			"lines": []string{
				`{"event":"init","conversation_id":"conv-fallback","init":{}}`,
				`{"event":"step_update","step_update":{"step_type":"agent_response","state":"DONE","usage":{"input_tokens":12,"output_tokens":8,"total_tokens":20}}}`,
				`{"event":"result","result":{"conversation_id":"conv-fallback","status":"SUCCESS","response":"合并回答"}}`,
			},
		})
		events, err := collect(t, context.Background(), NewAgy(binary), agyInput(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		want := []wireEvent{
			{Kind: "usage", Usage: map[string]int{"input": 12, "output": 8, "total": 20}},
			{Kind: "text", Text: "合并回答", Usage: map[string]int{}},
			{Kind: "done", Usage: map[string]int{"input": 12, "output": 8, "total": 20}},
		}
		if got := wire(events); !reflect.DeepEqual(got, want) {
			t.Errorf("got  %+v\nwant %+v", got, want)
		}
	})

	for _, status := range []string{"CANCELED", "INTERRUPTED"} {
		t.Run("result "+status, func(t *testing.T) {
			binary := fakeAgy(t)
			configureFakeAgy(t, binary, map[string]any{
				"lines": []string{
					`{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"部分"}}`,
					`{"event":"result","result":{"status":"` + status + `"}}`,
				},
			})
			events, err := collect(t, context.Background(), NewAgy(binary), agyInput(t), nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(kinds(events), []string{"text", "cancelled"}) {
				t.Fatalf("%+v", events)
			}
		})
	}

	t.Run("result error with message", func(t *testing.T) {
		binary := fakeAgy(t)
		configureFakeAgy(t, binary, map[string]any{
			"lines": []string{
				`{"event":"result","result":{"status":"ERROR","error":"quota exceeded"}}`,
			},
		})
		events, err := collect(t, context.Background(), NewAgy(binary), agyInput(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 1 || events[0].Kind != "error" || events[0].Text != "quota exceeded" {
			t.Fatalf("%+v", events)
		}
	})

	t.Run("result error fallback text", func(t *testing.T) {
		binary := fakeAgy(t)
		configureFakeAgy(t, binary, map[string]any{
			"lines": []string{
				`{"event":"result","result":{"status":"ERROR"}}`,
			},
		})
		events, err := collect(t, context.Background(), NewAgy(binary), agyInput(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(events) != 1 || events[0].Kind != "error" || events[0].Text != "error" {
			t.Fatalf("%+v", events)
		}
	})

	t.Run("early EOF without result", func(t *testing.T) {
		binary := fakeAgy(t)
		configureFakeAgy(t, binary, map[string]any{
			"lines": []string{
				`{"event":"init","conversation_id":"conv-eof","init":{}}`,
				`{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"半截"}}`,
			},
		})
		events, err := collect(t, context.Background(), NewAgy(binary), agyInput(t), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kinds(events), []string{"text", "error"}) || events[1].Text != "agy_ended_without_result" {
			t.Fatalf("%+v", events)
		}
	})
}

func TestAgyArgvEnvAndSettings(t *testing.T) {
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://secret")
	t.Setenv("FRED_API_KEY", "secret-key")
	t.Setenv("https_proxy", "http://127.0.0.1:7890")
	t.Setenv("NO_PROXY", "localhost")
	hostHome := t.TempDir()
	agyHome := t.TempDir()
	t.Setenv("HOME", hostHome)
	t.Setenv("INVESTMENT_ASSISTANT_AGY_HOME", agyHome)

	binary := fakeAgy(t)
	log := filepath.Join(t.TempDir(), "record.json")
	configureFakeAgy(t, binary, map[string]any{
		"record": log,
		"lines":  []string{`{"event":"result","result":{"status":"SUCCESS","response":"ok"}}`},
	})

	in := agyInput(t)
	in.Prompt = "-3% 跌幅"
	if _, err := collect(t, context.Background(), NewAgy(binary), in, nil); err != nil {
		t.Fatal(err)
	}
	rec := readRecord(t, log)

	if want, _ := filepath.EvalSymlinks(in.Workdir); rec.Cwd != want && rec.Cwd != in.Workdir {
		t.Errorf("cwd %q, want %q", rec.Cwd, in.Workdir)
	}

	if !slices.Contains(rec.Argv, "--prompt=-3% 跌幅") {
		t.Errorf("missing --prompt= flag in argv %q", rec.Argv)
	}
	for _, pair := range [][2]string{
		{"--model", "gemini-4-neon-high"},
		{"--output-format", "stream-json"},
	} {
		idx := slices.Index(rec.Argv, pair[0])
		if idx < 0 || idx+1 >= len(rec.Argv) || rec.Argv[idx+1] != pair[1] {
			t.Errorf("missing %q %q in argv %q", pair[0], pair[1], rec.Argv)
		}
	}
	if !slices.Contains(rec.Argv, "--disable-slash-commands") {
		t.Errorf("missing --disable-slash-commands in argv %q", rec.Argv)
	}

	settingsIdx := slices.Index(rec.Argv, "--settings")
	if settingsIdx < 0 || settingsIdx+1 >= len(rec.Argv) {
		t.Fatalf("missing --settings in argv %q", rec.Argv)
	}
	var settings struct {
		ToolPermission        string   `json:"toolPermission"`
		EnableTerminalSandbox bool     `json:"enableTerminalSandbox"`
		TrustedWorkspaces     []string `json:"trustedWorkspaces"`
		Permissions           struct {
			Allow []string `json:"allow"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
	}
	if err := json.Unmarshal([]byte(rec.Argv[settingsIdx+1]), &settings); err != nil {
		t.Fatalf("invalid --settings json: %v (%s)", err, rec.Argv[settingsIdx+1])
	}
	absWorkdir, err := filepath.Abs(in.Workdir)
	if err != nil {
		t.Fatal(err)
	}
	if settings.ToolPermission != "request-review" {
		t.Errorf("toolPermission = %q", settings.ToolPermission)
	}
	if settings.EnableTerminalSandbox {
		t.Errorf("enableTerminalSandbox = true, want false")
	}
	if !slices.Equal(settings.TrustedWorkspaces, []string{absWorkdir}) {
		t.Errorf("trustedWorkspaces = %q, want [%q]", settings.TrustedWorkspaces, absWorkdir)
	}
	wantAllow := []string{
		"mcp(ia/*)",
		"read_url(*)",
		"read_file(" + filepath.Join(agyHome, ".gemini", "antigravity-cli", "mcp", "ia") + ")",
	}
	if !slices.Equal(settings.Permissions.Allow, wantAllow) {
		t.Errorf("allow = %q\nwant  %q", settings.Permissions.Allow, wantAllow)
	}
	wantDeny := []string{
		"command(*)",
		"write_file(*)",
		"execute_url(*)",
		"download_url(*)",
		"read_file(" + filepath.Join(absWorkdir, ".pi", "ia.env") + ")",
	}
	if resolved, err := filepath.EvalSymlinks(absWorkdir); err == nil {
		if resolvedEnv := filepath.Join(resolved, ".pi", "ia.env"); resolvedEnv != filepath.Join(absWorkdir, ".pi", "ia.env") {
			wantDeny = append(wantDeny, "read_file("+resolvedEnv+")")
		}
	}
	if !slices.Equal(settings.Permissions.Deny, wantDeny) {
		t.Errorf("deny = %q\nwant %q", settings.Permissions.Deny, wantDeny)
	}
	if slices.Contains(rec.Argv, "--dangerously-skip-permissions") {
		t.Errorf("agy argv must not pass --dangerously-skip-permissions: %q", rec.Argv)
	}

	env := map[string]string{}
	for _, entry := range rec.Env {
		name, value, _ := strings.Cut(entry, "=")
		env[name] = value
	}
	if _, leaked := env["INVESTMENT_ASSISTANT_DATABASE_URL"]; leaked {
		t.Error("INVESTMENT_ASSISTANT_DATABASE_URL leaked to agy env")
	}
	if _, leaked := env["FRED_API_KEY"]; leaked {
		t.Error("FRED_API_KEY leaked to agy env")
	}
	wantEnv := map[string]string{
		"HOME": agyHome,
		"PATH": agyHome + "/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
	}
	for _, entry := range os.Environ() {
		if name, value, _ := strings.Cut(entry, "="); strings.Contains(strings.ToLower(name), "proxy") {
			wantEnv[name] = value
		}
	}
	if !reflect.DeepEqual(env, wantEnv) {
		t.Errorf("env  %v\nwant %v", env, wantEnv)
	}

	// Prompt starting with --help and EnvExtra override
	in.Prompt = "--help"
	in.EnvExtra = map[string]string{"EXTRA": "1", "PATH": "/custom"}
	if _, err := collect(t, context.Background(), NewAgy(binary), in, nil); err != nil {
		t.Fatal(err)
	}
	rec2 := readRecord(t, log)
	if !slices.Contains(rec2.Argv, "--prompt=--help") {
		t.Errorf("missing --prompt=--help in argv %q", rec2.Argv)
	}
	if !slices.Contains(rec2.Env, "EXTRA=1") || !slices.Contains(rec2.Env, "PATH=/custom") {
		t.Errorf("env_extra not applied: %q", rec2.Env)
	}

	// Headless Linux SSH OAuth session marker injects SSH_CONNECTION=1 so agy loads file-backed credentials
	markerDir := filepath.Join(agyHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(markerDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(markerDir, "antigravity-oauth-token-unified-session"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(buildAgyEnv(nil), "SSH_CONNECTION=1") {
		t.Errorf("expected SSH_CONNECTION=1 when headless oauth session marker exists, got %q", buildAgyEnv(nil))
	}
}

func TestAgyConversationPersistence(t *testing.T) {
	t.Run("chat persists and reuses conversation_id", func(t *testing.T) {
		binary := fakeAgy(t)
		log := filepath.Join(t.TempDir(), "record.json")
		workdir := t.TempDir()

		// Turn 1: no existing conversation_id -> no --conversation flag; init writes conversation_id
		configureFakeAgy(t, binary, map[string]any{
			"record": log,
			"lines": []string{
				`{"event":"init","conversation_id":"conv-turn-1","init":{}}`,
				`{"event":"result","result":{"conversation_id":"conv-turn-1","status":"SUCCESS","response":"第一轮"}}`,
			},
		})
		in := agyInput(t)
		in.Workdir = workdir
		in.SessionID = "chat-1"
		if _, err := collect(t, context.Background(), NewAgy(binary), in, nil); err != nil {
			t.Fatal(err)
		}
		turn1 := readRecord(t, log)
		if slices.Contains(turn1.Argv, "--conversation") {
			t.Errorf("turn 1 should not pass --conversation: %q", turn1.Argv)
		}
		convPath := filepath.Join(workdir, ".agy", "conversation_id")
		info, err := os.Stat(convPath)
		if err != nil {
			t.Fatalf("conversation_id not written: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("conversation_id mode = %v, want 0600", info.Mode().Perm())
		}
		data, err := os.ReadFile(convPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(data)) != "conv-turn-1" {
			t.Errorf("saved conversation_id = %q", string(data))
		}

		// Turn 2: passes --conversation conv-turn-1, and result updates it if changed
		configureFakeAgy(t, binary, map[string]any{
			"record": log,
			"lines": []string{
				`{"event":"result","result":{"conversation_id":"conv-turn-2","status":"SUCCESS","response":"第二轮"}}`,
			},
		})
		if _, err := collect(t, context.Background(), NewAgy(binary), in, nil); err != nil {
			t.Fatal(err)
		}
		turn2 := readRecord(t, log)
		idx := slices.Index(turn2.Argv, "--conversation")
		if idx < 0 || idx+1 >= len(turn2.Argv) || turn2.Argv[idx+1] != "conv-turn-1" {
			t.Errorf("turn 2 missing --conversation conv-turn-1: %q", turn2.Argv)
		}
		data2, err := os.ReadFile(convPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(data2)) != "conv-turn-2" {
			t.Errorf("updated conversation_id = %q", string(data2))
		}
	})

	t.Run("brief without SessionID neither reads nor writes conversation_id", func(t *testing.T) {
		binary := fakeAgy(t)
		log := filepath.Join(t.TempDir(), "record.json")
		configureFakeAgy(t, binary, map[string]any{
			"record": log,
			"lines": []string{
				`{"event":"init","conversation_id":"conv-brief","init":{}}`,
				`{"event":"result","result":{"conversation_id":"conv-brief","status":"SUCCESS","response":"简报"}}`,
			},
		})

		// Fresh workdir: must not write .agy/conversation_id
		in := agyInput(t)
		in.SessionID = ""
		if _, err := collect(t, context.Background(), NewAgy(binary), in, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(in.Workdir, ".agy", "conversation_id")); !os.IsNotExist(err) {
			t.Errorf("brief wrote conversation_id: %v", err)
		}

		// Existing conversation_id on disk: must not read/pass --conversation or overwrite it
		convDir := filepath.Join(in.Workdir, ".agy")
		if err := os.MkdirAll(convDir, 0o755); err != nil {
			t.Fatal(err)
		}
		convPath := filepath.Join(convDir, "conversation_id")
		if err := os.WriteFile(convPath, []byte("preexisting"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := collect(t, context.Background(), NewAgy(binary), in, nil); err != nil {
			t.Fatal(err)
		}
		rec := readRecord(t, log)
		if slices.Contains(rec.Argv, "--conversation") {
			t.Errorf("brief should not pass --conversation: %q", rec.Argv)
		}
		data, err := os.ReadFile(convPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(data) != "preexisting" {
			t.Errorf("brief overwrote conversation_id: %q", string(data))
		}
	})
}

func TestAgyCancelTimeoutAndKillAll(t *testing.T) {
	binary := fakeAgy(t)
	files := func(t *testing.T) (string, string) {
		dir := t.TempDir()
		return filepath.Join(dir, "record.json"), filepath.Join(dir, "drained")
	}

	t.Run("timeout", func(t *testing.T) {
		log, marker := files(t)
		configureFakeAgy(t, binary, map[string]any{
			"record": log,
			"lines":  []string{`{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"慢"}}`},
			"hang":   true,
			"drain":  marker,
		})
		in := agyInput(t)
		in.Timeout = time.Second
		events, err := collect(t, context.Background(), NewAgy(binary), in, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kinds(events), []string{"text", "error"}) || events[1].Text != "timeout" {
			t.Fatalf("%+v", events)
		}
		gone(t, readRecord(t, log).Pid)
		helper(t, marker)
	})

	t.Run("cancel", func(t *testing.T) {
		log, marker := files(t)
		configureFakeAgy(t, binary, map[string]any{
			"record": log,
			"lines":  []string{`{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"先说一句"}}`},
			"hang":   true,
			"drain":  marker,
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started := time.Now()
		events, err := collect(t, ctx, NewAgy(binary), agyInput(t), func(e Event) {
			if e.Kind == "text" {
				cancel()
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kinds(events), []string{"text", "cancelled"}) || time.Since(started) > 10*time.Second {
			t.Fatalf("%+v after %s", events, time.Since(started))
		}
		gone(t, readRecord(t, log).Pid)
		helper(t, marker)
	})

	t.Run("grandchild holding stdout is left alone", func(t *testing.T) {
		log, _ := files(t)
		configureFakeAgy(t, binary, map[string]any{
			"record": log,
			"fork":   true,
		})
		in := agyInput(t)
		in.Timeout = time.Second
		events, err := collect(t, context.Background(), NewAgy(binary), in, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(kinds(events), []string{"error"}) || events[0].Text != "timeout" {
			t.Fatalf("%+v", events)
		}
		grandchild := readRecord(t, log).Grandchild
		if err := syscall.Kill(grandchild, 0); err != nil {
			t.Errorf("grandchild was killed: %v", err)
		}
		_ = syscall.Kill(grandchild, syscall.SIGKILL)
	})

	t.Run("kill all kills agy alone and leaves helper to finish", func(t *testing.T) {
		log, marker := files(t)
		configureFakeAgy(t, binary, map[string]any{
			"record": log,
			"hang":   true,
			"drain":  marker,
		})
		go func() {
			for range 500 {
				if _, err := os.Stat(log); err == nil {
					KillAll()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
		started := time.Now()
		if _, err := collect(t, context.Background(), NewAgy(binary), agyInput(t), nil); err != nil {
			t.Fatal(err)
		}
		if time.Since(started) > 10*time.Second {
			t.Error("KillAll did not end the turn")
		}
		gone(t, readRecord(t, log).Pid)
		helper(t, marker)
	})
}

func TestAgyThatCannotStart(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent-agy")
	events, err := collect(t, context.Background(), NewAgy(absent), agyInput(t), nil)
	if err == nil || err.Error() != "[Errno 2] No such file or directory: '"+absent+"'" || len(events) != 0 {
		t.Fatalf("events %v, err %v", events, err)
	}
}
