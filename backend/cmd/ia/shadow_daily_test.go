package main

// `ia shadow-run --daily` end to end: the seed is restored twice, the whole daily job run by Python on the one and by
// Go on the other (scripted runtime, pushes into files), and what they left compared.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func shadowDaily(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	server := testServer(t)
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://nobody@db.invalid/real") // never read
	return runIA(t, append([]string{"shadow-run", "--daily", "--server", server.admin, "--python", python(t)}, args...)...)
}

func noDailyLeftovers(t *testing.T) {
	t.Helper()
	server := testServer(t)
	for _, name := range []string{"sd_seed", "sd_py", "sd_go"} {
		if databaseExists(t, server, server.Own(name)) {
			t.Errorf("%s left behind", server.Own(name))
		}
	}
}

var reportPath = regexp.MustCompile(`报告：(.+)`)

func report(t *testing.T, stdout string) (string, string) {
	t.Helper()
	found := reportPath.FindStringSubmatch(stdout)
	if found == nil {
		t.Fatalf("no report: %q", stdout)
	}
	return read(t, found[1]), filepath.Dir(found[1])
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// table is the summary of a report: the categories with their counts and differences, and the numbers of calls.
func table(content string) string {
	var out []string
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "- 工具调用") || strings.HasPrefix(line, "- 会话尝试") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// AC-55 – AC-60, AC-62 and AC-71: zero differences on the seed's Friday, twice, with a configuration that would push
// to a server and write outside if it were used as it is.
func TestDailyShadowSeed(t *testing.T) {
	var pushed atomic.Int32
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	webhook := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		pushed.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})}
	go func() { _ = webhook.Serve(listener) }()
	t.Cleanup(func() { _ = webhook.Close() })
	outside := t.TempDir()
	address := "http://" + listener.Addr().String() + "/hook"
	config := filepath.Join(t.TempDir(), "live.json")
	data, _ := json.Marshal(map[string]any{
		"notify":  map[string]any{"webhooks": map[string]string{"signals": address, "earnings": address}},
		"v3":      map[string]any{"briefs_dir": filepath.Join(outside, "run", "briefs")},
		"filings": map[string]any{"output_dir": filepath.Join(outside, "filings")},
	})
	if err := os.WriteFile(config, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DISCORD_WEBHOOK_SIGNALS", address)
	t.Setenv("DISCORD_WEBHOOK_EARNINGS", address)

	var tables []string
	for range 2 {
		code, stdout, stderr := shadowDaily(t, "--seed", "--config", config, "--out", filepath.Join(t.TempDir(), ".local", "shadow"))
		if code != 0 {
			if found := reportPath.FindStringSubmatch(stdout); found != nil {
				t.Log(read(t, found[1]))
			}
			t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
		}
		content, run := report(t, stdout)
		tables = append(tables, table(content))
		for _, want := range []string{"# 影子运行（每日任务） 2026-11-06", "- 差异合计：0", "- 工具调用：脚本 7 条，Python 执行 7 条，Go 执行 7 条",
			"- 会话尝试：Python 2，Go 2", "| 工具调用 | 7 | 7 | 0 |", "| 简报行 | 1 | 1 | 0 |", "回退"} {
			if !strings.Contains(content, want) {
				t.Errorf("the report has no %q:\n%s", want, content)
			}
		}
		pushes := regexp.MustCompile(`\| 推送消息 \| (\d+) \| (\d+) \| 0 \|`).FindStringSubmatch(content)
		if pushes == nil || pushes[1] == "0" || pushes[1] == "1" { // the brief and the weekly report
			t.Errorf("pushes: %v", pushes)
		}
		for _, side := range []string{"py", "go"} {
			copied := read(t, filepath.Join(run, side, "assistant.json"))
			if strings.Contains(copied, "notify") || strings.Contains(copied, outside) || strings.Contains(copied, address) {
				t.Errorf("%s: %s", side, copied)
			}
			sink := read(t, filepath.Join(run, side, "pushes.jsonl"))
			if !strings.Contains(sink, "周报") {
				t.Errorf("%s pushed no weekly report: %s", side, sink)
			}
		}
		if _, err := os.Stat(filepath.Join(run, "pi-started")); !os.IsNotExist(err) {
			t.Errorf("Pi was started: %v", err)
		}
	}
	if tables[0] != tables[1] {
		t.Errorf("two runs over the same input:\n%s\n---\n%s", tables[0], tables[1])
	}
	if pushed.Load() != 0 {
		t.Errorf("%d requests reached the webhook", pushed.Load())
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 { // so no briefs, and no pi.lock
		t.Errorf("written outside: %v %v", entries, err)
	}
	noDailyLeftovers(t)
}

// AC-61.
func TestDailyShadowSelfCheck(t *testing.T) {
	code, stdout, stderr := shadowDaily(t, "--seed", "--self-check", "--out", filepath.Join(t.TempDir(), "shadow"))
	if code != 1 || !strings.Contains(stdout, "差异 1 处") || !strings.Contains(stdout, "自检通过") {
		t.Errorf("%d\n%s\n%s", code, stdout, stderr)
	}
	for _, args := range [][]string{{"--dump", filepath.Join(t.TempDir(), "absent"), "--session", "2026-11-06"},
		{"--session", "2026-11-06"}, {"--seed", "--session", "2026-11-07"}, {"--seed", "--with-backtest"}} {
		code, stdout, stderr = shadowDaily(t, append(args, "--out", t.TempDir())...)
		if code != 2 || stdout != "" || stderr == "" {
			t.Errorf("%v: %d %q %q", args, code, stdout, stderr)
		}
	}
	noDailyLeftovers(t)
}

// AC-57: the script is the day's brief-mode calls in the order they were made, attempt by attempt.
func TestScriptFromDump(t *testing.T) {
	conn, _ := dailySchema(t)
	for _, call := range []struct {
		session string
		seq     int
		tool    string
	}{{"brief-2026-11-06-10", 1, "d"}, {"brief-2026-11-06-2", 1, "c"}, {"brief-2026-11-06-1", 2, "b"},
		{"brief-2026-11-06-1", 1, "a"}, {"chat-x-1", 1, "no"}, {"brief-2026-11-05-1", 1, "no"}} {
		if err := conn.Exec("INSERT INTO v3_tool_calls (agent_session, mode, session, seq, tool, args, called_at) VALUES "+
			"(?, CASE WHEN ? LIKE 'chat%' THEN 'chat' ELSE 'brief' END, '2026-11-06', ?, ?, ?, '2026-11-07T00:00:00Z'::timestamptz + ? * interval '1 second')",
			call.session, call.session, call.seq, call.tool, `{"price": 31.20}`, call.seq).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := conn.Exec("INSERT INTO v3_briefs (session, status, summary) VALUES ('2026-11-06', 'final', '一句话')").Error; err != nil {
		t.Fatal(err)
	}
	script, calls, err := dailyScript(context.Background(), conn, "2026-11-06")
	if err != nil || calls != 4 {
		t.Fatal(calls, err)
	}
	var got struct {
		Once  bool `json:"once"`
		Items []struct {
			Call, Kind, Text string
			Args             json.RawMessage
		} `json:"items"`
	}
	if err := json.Unmarshal(script, &got); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, item := range got.Items {
		order = append(order, item.Call+item.Kind+item.Text)
	}
	if !got.Once || strings.Join(order, ",") != "a,b,c,d,text一句话,done" || string(got.Items[0].Args) != `{"price": 31.20}` {
		t.Errorf("%s", script)
	}
}
