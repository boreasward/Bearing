package main

// `ia shadow-run --daily`: the argument checks, the script taken from a dump and the comparison helpers. The end to end
// run (the seed restored twice, the whole daily job run by Python on the one and by Go on the other) needs the Python
// of a legacy checkout and is no Go test since phase 6: it is the drill of docs/team/20261209-1357-go-react-6/
// shadow-legacy-root.md (`ia shadow-run --daily --seed --legacy-root …`, and again with --self-check).

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func shadowDaily(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	server := testServer(t)
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://nobody@db.invalid/real") // never read
	return runIA(t, append([]string{"shadow-run", "--daily", "--server", server.admin, "--python", "/usr/bin/false",
		"--legacy-root", fakeLegacy(t, "py_daily.py", "build_input.py")}, args...)...)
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

// AC-61 (the self-check itself runs in the drill): what is refused before anything starts.
func TestDailyShadowRefusals(t *testing.T) {
	var code int
	var stdout, stderr string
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
