package shadow

import (
	"strings"
	"testing"
	"time"
)

func daily(t *testing.T, side, run string, second int) DailySnapshot {
	t.Helper()
	stamp := "2026-12-09T01:00:0" + string(rune('0'+second)) + ".5+00:00" // written during the comparison
	dir := "/work/.local/shadow/r/" + side
	return DailySnapshot{
		Dir: dir, Since: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC),
		Result: rows(t, `{"session":"2026-11-06","status":"final","attempts":2,"brief_path":"`+dir+`/briefs/2026-11-06.md"}`),
		Runs:   rows(t, `{"id":`+string(rune('1'+second))+`,"session":"2026-11-06","run_id":"`+run+`","draft_md":"运行 `+run+`","started_at":"`+stamp+`"}`),
		Briefs: rows(t, `{"id":3,"session":"2026-11-06","elapsed_seconds":`+string(rune('1'+second))+`,"final_md":"# x\n耗时 `+string(rune('1'+second))+` 秒","pushed_final_at":"2026-11-09T14:00:00+00:00","updated_at":"`+stamp+`"}`),
		ToolCalls: rows(t, `{"id":9,"agent_session":"brief-2026-11-06-1","seq":1,"tool":"save_summary","called_at":"`+stamp+`",`+
			`"result":{"a_long_text":"`+strings.Repeat("长", 200)+`","final_md":null,"updated_at":"`+stamp+`","valid_from":"2026-11-09"},"result_sha256":"`+side+`"}`,
			`{"id":10,"agent_session":"brief-2026-11-06-1","seq":2,"tool":"get_plans","result":{"n":1},"result_sha256":"same"}`),
		Pushes:    rows(t, `{"channel":"signals","content":"完整简报：`+dir+`/briefs/2026-11-06.md"}`),
		DraftFile: "运行 " + run + "\n", FinalFile: "# x\n耗时 " + string(rune('1'+second)) + " 秒\n",
	}
}

func named(t *testing.T, all []Category, name string) Category {
	t.Helper()
	for _, c := range all {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no category %s", name)
	return Category{}
}

// Only what a run makes anew is evened out: ids, the run id, wall-clock instants, elapsed times, the side's directory.
func TestCompareDailyMasks(t *testing.T) {
	python := daily(t, "py", "v3-20261209010000-aaaaaaaa", 1)
	golang := daily(t, "go", "v3-20261209010007-bbbbbbbb", 7)
	got := CompareDaily(python, golang)
	for _, c := range got {
		if len(c.Diffs) != 0 {
			t.Errorf("%s: %v", c.Name, c.Diffs)
		}
	}
	for _, name := range []string{"运行结果", "运行记录", "体检", "简报行", "草稿文件", "终稿文件", "推送消息", "工具调用", "计划", "计划事件", "信号",
		"关注名单", "持仓复查", "信号复核"} {
		category(t, got, name)
	}
	if c := category(t, got, "推送消息"); c.Python != 1 || c.Go != 1 {
		t.Errorf("%+v", c)
	}
}

func TestCompareDailyReports(t *testing.T) {
	python := daily(t, "py", "v3-20261209010000-aaaaaaaa", 1)
	for name, change := range map[string]struct {
		category string
		apply    func(*DailySnapshot)
	}{
		"a push":                {"推送消息", func(s *DailySnapshot) { s.Pushes = append(s.Pushes, s.Pushes[0]) }},
		"a pinned instant":      {"简报行", func(s *DailySnapshot) { s.Briefs[0]["pushed_final_at"] = "2026-11-09T14:00:01+00:00" }},
		"a result's hash alone": {"工具调用", func(s *DailySnapshot) { s.ToolCalls[1]["result_sha256"] = "other" }},
		"a date in a result": {"工具调用", func(s *DailySnapshot) {
			s.ToolCalls[0]["result"].(map[string]any)["valid_from"] = "2026-11-10"
		}},
		"the final brief": {"终稿文件", func(s *DailySnapshot) { s.FinalFile = strings.Replace(s.FinalFile, "# x", "# y", 1) }},
		"the attempts":    {"运行结果", func(s *DailySnapshot) { s.Result[0]["attempts"] = "3" }},
	} {
		golang := daily(t, "go", "v3-20261209010007-bbbbbbbb", 7)
		change.apply(&golang)
		got := CompareDaily(python, golang)
		if Differences(got) != 1 || len(category(t, got, change.category).Diffs) != 1 {
			for _, c := range got {
				t.Log(c.Name, c.Diffs)
			}
			t.Errorf("%s: %d differences", name, Differences(got))
		}
	}
}
