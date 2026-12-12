package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// The Antigravity CLI (agy) runtime: one guarded agy process per turn, speaking --output-format stream-json.
// Success is judged from the stream's result event, never from the exit status.

const (
	agyStateDir        = ".agy"
	conversationIDFile = "conversation_id"
)

type agy struct{ binary string }

// NewAgy runs the launcher at binary; empty means AgyBinary at the time of the turn.
func NewAgy(binary string) Runtime { return &agy{binary: binary} }

func (a *agy) Name() string { return "agy" }

// buildAgyEnv is the allow list: HOME (from AgyHome), a fixed PATH, inherited proxy variables, headless SSH session
// hint when agy stored file-backed OAuth credentials under AgyHome, and extra last.
func buildAgyEnv(extra map[string]string) []string {
	home := AgyHome()
	env := []string{
		"HOME=" + home,
		"PATH=" + home + "/.local/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin",
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token-unified-session")); err == nil {
		// On headless Linux hosts without org.freedesktop.secrets, agy login --no-browser over SSH writes a
		// file-backed OAuth token that agy only loads when SSH_CONNECTION is set.
		env = append(env, "SSH_CONNECTION=1")
	}
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.Contains(strings.ToLower(name), "proxy") {
			env = append(env, entry)
		}
	}
	for name, value := range extra {
		env = append(env, name+"="+value) // the last entry of a name wins
	}
	return env
}

// agySettingsJSON builds the inline --settings JSON confining agy to ia MCP tools and read-only web access.
func agySettingsJSON(workdir, agyHome string) (string, error) {
	absWorkdir, err := filepath.Abs(workdir)
	if err != nil {
		return "", err
	}
	absEnvFile := filepath.Join(absWorkdir, ".pi", envFileName)
	mcpSchemaDir := filepath.Join(agyHome, ".gemini", "antigravity-cli", "mcp", "ia")
	settings := struct {
		ToolPermission        string   `json:"toolPermission"`
		EnableTerminalSandbox bool     `json:"enableTerminalSandbox"`
		TrustedWorkspaces     []string `json:"trustedWorkspaces"`
		Permissions           struct {
			Allow []string `json:"allow"`
			Deny  []string `json:"deny"`
		} `json:"permissions"`
	}{
		ToolPermission:        "request-review",
		EnableTerminalSandbox: false,
		TrustedWorkspaces:     []string{absWorkdir},
	}
	settings.Permissions.Allow = []string{
		"mcp(ia/*)",
		"read_url(*)",
		"read_file(" + mcpSchemaDir + ")",
	}
	settings.Permissions.Deny = []string{
		"command(*)",
		"write_file(*)",
		"execute_url(*)",
		"download_url(*)",
		"read_file(" + absEnvFile + ")",
	}
	if resolved, err := filepath.EvalSymlinks(absWorkdir); err == nil {
		if resolvedEnv := filepath.Join(resolved, ".pi", envFileName); resolvedEnv != absEnvFile {
			settings.Permissions.Deny = append(settings.Permissions.Deny, "read_file("+resolvedEnv+")")
		}
	}
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(settings); err != nil {
		return "", err
	}
	return strings.TrimRight(buf.String(), "\n"), nil
}

func readConversationID(workdir string) string {
	data, err := os.ReadFile(filepath.Join(workdir, agyStateDir, conversationIDFile))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func writeConversationID(workdir, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	dir := filepath.Join(workdir, agyStateDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, conversationIDFile), []byte(id), 0o600)
}

func (a *agy) Run(ctx context.Context, in RunInput, out chan<- Event) error {
	binary := a.binary
	if binary == "" {
		binary = AgyBinary()
	}
	settingsJSON, err := agySettingsJSON(in.Workdir, AgyHome())
	if err != nil {
		return err
	}
	args := []string{
		"--prompt=" + in.Prompt,
		"--model", in.Spec.Model,
		"--output-format", "stream-json",
		"--disable-slash-commands",
		"--settings", settingsJSON,
	}
	if in.SessionID != "" {
		if convID := readConversationID(in.Workdir); convID != "" {
			args = append(args, "--conversation", convID)
		}
	}

	proc, err := start(binary, args, in.Workdir, buildAgyEnv(in.EnvExtra))
	if err != nil {
		return err
	}
	defer proc.reap()

	total := map[string]int{"input": 0, "output": 0, "total": 0}
	var (
		gotText     bool
		gotResult   bool
		resultRec   agyRecord
		savedConvID string
	)
	saveConv := func(id string) {
		if in.SessionID == "" || id == "" || id == savedConvID {
			return
		}
		if writeConversationID(in.Workdir, id) == nil {
			savedConvID = id
		}
	}

	finished := runLoop(ctx, proc, in.Timeout, out, func(line []byte) {
		rec, ok := parseAgyLine(line)
		if !ok {
			return
		}
		saveConv(rec.conversationID)
		for _, ev := range rec.events {
			if ev.Kind == "text" {
				gotText = true
			}
			if ev.Kind == "usage" {
				for key := range total {
					total[key] += ev.Usage[key]
				}
			}
			out <- ev
		}
		if rec.isResult {
			gotResult = true
			resultRec = rec
		}
	})
	if !finished {
		return nil
	}
	if !gotResult {
		out <- Event{Kind: "error", Text: "agy_ended_without_result"}
		return nil
	}
	switch resultRec.status {
	case "SUCCESS":
		if !gotText && resultRec.response != "" {
			out <- Event{Kind: "text", Text: resultRec.response}
		}
		out <- Event{Kind: "done", Usage: total}
	case "CANCELED", "INTERRUPTED":
		out <- Event{Kind: "cancelled"}
	default:
		msg := resultRec.errText
		if msg == "" {
			msg = "error"
		}
		out <- Event{Kind: "error", Text: msg}
	}
	return nil
}

type agyRecord struct {
	events         []Event
	conversationID string
	isResult       bool
	status         string
	response       string
	errText        string
}

// parseAgyLine decodes one agy stream-json NDJSON line; non-JSON or unrelated events are skipped.
// Real agy 1.5.x wire format uses top-level "event" with nested payload keys ("step_update", "result").
func parseAgyLine(line []byte) (agyRecord, bool) {
	var envelope map[string]any
	if !utf8.Valid(line) || json.Unmarshal(line, &envelope) != nil {
		return agyRecord{}, false
	}
	switch kind, _ := envelope["event"].(string); kind {
	case "init":
		convID, _ := envelope["conversation_id"].(string)
		if convID == "" {
			if initBody, ok := envelope["init"].(map[string]any); ok {
				convID, _ = initBody["conversation_id"].(string)
			}
		}
		if convID == "" {
			return agyRecord{}, false
		}
		return agyRecord{conversationID: convID}, true
	case "step_update":
		payload, ok := envelope["step_update"].(map[string]any)
		if !ok {
			return agyRecord{}, false
		}
		rec, ok := parseAgyStepUpdate(payload)
		if ok && rec.conversationID == "" {
			rec.conversationID, _ = payload["conversation_id"].(string)
		}
		return rec, ok
	case "result":
		payload, ok := envelope["result"].(map[string]any)
		if !ok {
			return agyRecord{}, false
		}
		convID, _ := payload["conversation_id"].(string)
		if convID == "" {
			convID, _ = envelope["conversation_id"].(string)
		}
		status, _ := payload["status"].(string)
		response, _ := payload["response"].(string)
		return agyRecord{
			conversationID: convID,
			isResult:       true,
			status:         status,
			response:       response,
			errText:        agyErrorText(payload["error"]),
		}, true
	}
	return agyRecord{}, false
}

func parseAgyStepUpdate(event map[string]any) (agyRecord, bool) {
	stepType, _ := event["step_type"].(string)
	state, _ := event["state"].(string)
	switch stepType {
	case "agent_response":
		var events []Event
		if delta, _ := event["text_delta"].(string); delta != "" {
			events = append(events, Event{Kind: "text", Text: delta})
		}
		if state == "DONE" {
			if usage, ok := event["usage"].(map[string]any); ok {
				events = append(events, Event{Kind: "usage", Usage: map[string]int{
					"input":  intOf(usage["input_tokens"]),
					"output": intOf(usage["output_tokens"]),
					"total":  intOf(usage["total_tokens"]),
				}})
			}
		}
		if len(events) == 0 {
			return agyRecord{}, false
		}
		return agyRecord{events: events}, true
	case "tool":
		return parseAgyToolUpdate(event, state)
	}
	return agyRecord{}, false
}

func parseAgyToolUpdate(event map[string]any, state string) (agyRecord, bool) {
	if state != "ACTIVE" && state != "DONE" && state != "ERROR" {
		return agyRecord{}, false
	}
	toolInfo, _ := event["tool_info"].(map[string]any)
	rawName, _ := event["tool_name"].(string)
	if rawName == "" {
		if s, _ := toolInfo["tool_name"].(string); s != "" {
			rawName = s
		} else if s, _ := toolInfo["name"].(string); s != "" {
			rawName = s
		}
	}

	var (
		mappedName string
		extractRef bool
	)
	switch {
	case rawName == "call_mcp_tool":
		params := mapOf(toolInfo["parameters"])
		if server, _ := params["ServerName"].(string); server != "ia" {
			return agyRecord{}, false
		}
		name, _ := params["ToolName"].(string)
		if name == "" {
			return agyRecord{}, false
		}
		mappedName, extractRef = name, true
	case strings.HasPrefix(rawName, toolPrefix):
		mappedName, extractRef = strings.TrimPrefix(rawName, toolPrefix), true
	case rawName == "search_web" || rawName == "read_url_content":
		mappedName, extractRef = rawName, false
	default:
		return agyRecord{}, false
	}

	if state == "ACTIVE" {
		return agyRecord{events: []Event{{Kind: "tool_start", Tool: mappedName}}}, true
	}
	ev := Event{Kind: "tool_end", Tool: mappedName}
	if extractRef && toolInfo != nil {
		ev.Ref = refFromJSONText(toolInfo["output"])
	}
	return agyRecord{events: []Event{ev}}, true
}

func mapOf(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	if s, ok := v.(string); ok {
		var m map[string]any
		if json.Unmarshal([]byte(s), &m) == nil {
			return m
		}
	}
	return nil
}

func agyErrorText(v any) string {
	switch e := v.(type) {
	case string:
		return strings.TrimSpace(e)
	case map[string]any:
		if msg, ok := e["message"].(string); ok && strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
		if data, err := json.Marshal(e); err == nil {
			return string(data)
		}
	}
	return ""
}

// refFromJSONText extracts a call:N ref from an agy tool_info.output payload.
func refFromJSONText(raw any) string {
	switch v := raw.(type) {
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return ""
		}
		var decoded any
		if json.Unmarshal([]byte(s), &decoded) != nil {
			return ""
		}
		return refFromDecoded(decoded)
	default:
		return refFromDecoded(raw)
	}
}

func refFromDecoded(v any) string {
	switch obj := v.(type) {
	case map[string]any:
		if ref, ok := obj["ref"].(string); ok && strings.HasPrefix(ref, "call:") {
			return ref
		}
		if ref := refOf(obj); ref != "" {
			return ref
		}
	case []any:
		if ref := refOf(map[string]any{"content": obj}); ref != "" {
			return ref
		}
	}
	return ""
}
