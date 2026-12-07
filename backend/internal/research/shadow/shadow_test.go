package shadow

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func rows(t *testing.T, documents ...string) []Row {
	t.Helper()
	out := make([]Row, len(documents))
	for i, document := range documents {
		decoder := json.NewDecoder(strings.NewReader(document))
		decoder.UseNumber()
		if err := decoder.Decode(&out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func category(t *testing.T, categories []Category, name string) Category {
	t.Helper()
	for _, c := range categories {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no category %s", name)
	return Category{}
}

func has(t *testing.T, diffs []string, parts ...string) {
	t.Helper()
	for _, diff := range diffs {
		all := true
		for _, part := range parts {
			all = all && strings.Contains(diff, part)
		}
		if all {
			return
		}
	}
	t.Errorf("no difference mentioning %v in %q", parts, diffs)
}

func snapshot(t *testing.T, runID, signalClose, planStop, created, draft string) Snapshot {
	return Snapshot{
		Signals: rows(t, `{"id":7,"ticker":"KO","session":"2026-12-04","kind":"trend_break","close":`+signalClose+
			`,"stop":null,"plan_id":3,"created_at":"`+created+`"}`),
		Plans: rows(t, `{"id":3,"ticker":"KO","status":"open","stop":`+planStop+`,"updated_at":"`+created+`"}`),
		Events: rows(t, `{"id":11,"plan_id":3,"session":"2026-12-04","event":"stop_hit","source":"host",`+
			`"reason":"跌破","created_at":"`+created+`"}`),
		Runs: rows(t, `{"id":1,"run_id":"`+runID+`","session":"2026-12-04","status":"ok","coverage":{"n":1},`+
			`"draft_md":"`+draft+` `+runID+`","started_at":"`+created+`","finished_at":"`+created+`"}`),
		Checkups: rows(t, `{"id":2,"run_id":"`+runID+`","session":"2026-12-04","ticker":"KO","role":"watch",`+
			`"status":"ok","trend":"up","body":{"close":1.50,"run":"`+runID+`"},"created_at":"`+created+`"}`),
		DraftFile: "草稿 " + runID,
		Review:    rows(t, `{"changes":[{"id":11,"plan_id":3,"event":"stop_hit","created_at":"`+created+`"}],"unchecked":[],"errors":[]}`),
	}
}

const (
	pyRun = "v3-20261207140000-0123abcd"
	goRun = "v3-20261207140000-feed9876"
)

func TestOnlyRunIdsAndRowTimesAreNormalized(t *testing.T) {
	python := snapshot(t, pyRun, "60.10", "58", "2026-12-07T14:00:00+00:00", "草稿")
	golang := snapshot(t, goRun, "60.1", "58.000000", "2026-12-08T09:00:00+00:00", "草稿") // the same values
	categories := Compare(python, golang)
	if n := Differences(categories); n != 0 {
		t.Fatalf("%d: %+v", n, categories)
	}
	var names []string
	for _, c := range categories {
		names = append(names, c.Name)
		if c.Python == 0 || c.Go == 0 {
			t.Errorf("%s compared nothing", c.Name)
		}
	}
	want := "草稿简报 运行记录 体检 信号 计划 计划事件 复查结论"
	if got := strings.Join(names, " "); got != want {
		t.Errorf("categories %s, want %s", got, want)
	}
}

func TestEveryRealDifferenceIsReported(t *testing.T) {
	python := snapshot(t, pyRun, "60.10", "58", "2026-12-07T14:00:00+00:00", "草稿")
	golang := snapshot(t, goRun, "60.11", "58.000001", "2026-12-07T14:00:00+00:00", "别的草稿")
	categories := Compare(python, golang)
	has(t, category(t, categories, "信号").Diffs, "KO", "trend_break", "close", "60.10", "60.11")
	has(t, category(t, categories, "计划").Diffs, "stop", "58.000001")
	has(t, category(t, categories, "草稿简报").Diffs, "第 1 行", "别的草稿")
	has(t, category(t, categories, "运行记录").Diffs, "draft_md")

	golang = snapshot(t, goRun, "60.10", "58", "2026-12-07T14:00:00+00:00", "草稿")
	golang.Signals, golang.Checkups = nil, append(golang.Checkups, golang.Checkups...)
	golang.DraftFile += "\n多出一行"
	categories = Compare(python, golang)
	has(t, category(t, categories, "信号").Diffs, "只在 Python", "KO")
	has(t, category(t, categories, "体检").Diffs, "只在 Go") // a repeated row is not swallowed
	has(t, category(t, categories, "草稿简报").Diffs, "草稿文件", "第 2 行", "多出一行")
}

func TestBacktestIsComparedWhenItRan(t *testing.T) {
	python := Snapshot{
		BacktestRuns: rows(t, `{"id":1,"status":"done","summary":{"n":2},"through":"2026-12-04"}`),
		Trades: rows(t, `{"id":1,"run_id":1,"ticker":"KO","session":"2026-01-02","control":false,"r_net":1.2}`,
			`{"id":2,"run_id":1,"ticker":"KO","session":"2026-01-02","control":true,"r_net":0}`),
	}
	golang := Snapshot{
		BacktestRuns: rows(t, `{"id":9,"status":"done","summary":{"n":2},"through":"2026-12-04"}`),
		Trades: rows(t, `{"id":5,"run_id":9,"ticker":"KO","session":"2026-01-02","control":true,"r_net":0}`,
			`{"id":6,"run_id":9,"ticker":"KO","session":"2026-01-02","control":false,"r_net":1.3}`),
	}
	categories := Compare(python, golang)
	if d := category(t, categories, "回测运行").Diffs; len(d) != 0 {
		t.Errorf("%q", d)
	}
	trades := category(t, categories, "回测逐笔")
	has(t, trades.Diffs, "r_net", "1.2", "1.3")
	if len(trades.Diffs) != 1 || trades.Python != 2 {
		t.Errorf("%+v", trades)
	}
}

func TestOnlyCustomFormatDumpsAreRestored(t *testing.T) {
	write := func(content string) string {
		path := filepath.Join(t.TempDir(), "x.dump")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	if err := CheckDump(write("PGDMP\x01\x0e\x00rest")); err != nil {
		t.Error(err)
	}
	// a plain SQL dump may carry \connect and write somewhere else
	for _, path := range []string{write("\\connect investment_assistant\nDROP TABLE x;"), write(""),
		filepath.Join(t.TempDir(), "absent")} {
		if err := CheckDump(path); err == nil {
			t.Errorf("accepted %s", path)
		}
	}
}

func TestReportListsEveryCategoryWithItsCounts(t *testing.T) {
	python := snapshot(t, pyRun, "60.10", "58", "2026-12-07T14:00:00+00:00", "草稿")
	golang := snapshot(t, goRun, "60.11", "58", "2026-12-07T14:00:00+00:00", "草稿")
	report := Render("2026-12-04", []string{"dump：x.dump"}, Compare(python, golang))
	for _, want := range []string{"# 影子运行 2026-12-04", "- dump：x.dump", "抹平规则", "run_id", "差异合计：1",
		"| 信号 | 1 | 1 | 1 |", "| 草稿简报 | 2 | 2 | 0 |", "## 信号", "close"} {
		if !strings.Contains(report, want) {
			t.Errorf("report lacks %q:\n%s", want, report)
		}
	}
}
