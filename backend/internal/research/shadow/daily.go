package shadow

// The comparison of a shadow run of the whole daily job (`ia shadow-run --daily`): what both sides left in the
// database, the two brief files, the pushed messages and the result of the command.

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

// DailySnapshot is what one side's daily run left behind. Dir is the side's own directory and Since the moment the
// shadow run started: an instant not before it is a wall clock of this run.
type DailySnapshot struct {
	Dir   string
	Since time.Time

	Result                            []Row // the line the command printed
	Runs, Checkups, Briefs, ToolCalls []Row
	Plans, Events, Signals, Watchlist []Row
	Reviews, Verdicts                 []Row
	Pushes                            []Row
	DraftFile, FinalFile              string
}

// ReadDaily takes the rows of one side out of its database: the run with that id and its check-ups (none for an empty
// id), the day's brief row and brief-mode tool calls, and every plan, event, signal, watchlist item, holding review
// and verdict.
func ReadDaily(conn *gorm.DB, session, run string) (DailySnapshot, error) {
	var out DailySnapshot
	const all = "SELECT to_jsonb(t)::text FROM "
	for _, step := range []struct {
		into *[]Row
		sql  string
		args []any
	}{
		{&out.Runs, all + "v3_runs t WHERE run_id = ?", []any{run}},
		{&out.Checkups, all + "v3_checkups t WHERE run_id = ?", []any{run}},
		{&out.Briefs, all + "v3_briefs t WHERE session = CAST(? AS date)", []any{session}},
		{&out.ToolCalls, all + "v3_tool_calls t WHERE agent_session LIKE ?", []any{"brief-" + session + "-%"}},
		{&out.Plans, all + "v3_plans t", nil},
		{&out.Events, all + "v3_plan_events t", nil},
		{&out.Signals, all + "v3_signals t", nil},
		{&out.Watchlist, all + "watchlist_items t", nil},
		{&out.Reviews, all + "v3_holding_reviews t", nil},
		{&out.Verdicts, all + "v3_verdicts t", nil},
	} {
		rows, err := query(conn, step.sql, step.args...)
		if err != nil {
			return out, err
		}
		*step.into = rows
	}
	return out, nil
}

// ReadFiles adds the side's brief files and pushed messages; what is not there stays empty and shows as a difference.
func (s *DailySnapshot) ReadFiles(briefs, session, sink string) error {
	read := func(path string) (string, error) {
		data, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		return string(data), err
	}
	var err error
	if s.DraftFile, err = read(filepath.Join(briefs, session+".draft.md")); err != nil {
		return err
	}
	if s.FinalFile, err = read(filepath.Join(briefs, session+".md")); err != nil {
		return err
	}
	pushed, err := read(sink)
	if err != nil {
		return err
	}
	s.Pushes = nil
	for _, line := range strings.Split(strings.TrimSpace(pushed), "\n") {
		if line == "" {
			continue
		}
		row, err := decode(line)
		if err != nil {
			return err
		}
		s.Pushes = append(s.Pushes, row)
	}
	return nil
}

var (
	instant     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:?\d{2})?$`)
	elapsedText = regexp.MustCompile(`耗时 \d+(\.\d+)? 秒`)
)

const (
	dailyRule = "抹平规则（只这些）：自增 id、时间戳列（本次运行写下的时刻写作 <ts>，两边共用的固定时刻照比）、运行号 <run_id>、" +
		"耗时 <elapsed>（含页脚文字）、两边各自的运行目录 <dir>；结果里含以上内容时不比它的 sha256；数值按大小比。"
	madeAnew = "<含本次生成值>"
)

func (s DailySnapshot) text(value string) string {
	if s.Dir != "" {
		value = strings.ReplaceAll(value, s.Dir, "<dir>")
	}
	value = runID.ReplaceAllString(value, "<run_id>")
	return elapsedText.ReplaceAllString(value, "耗时 <elapsed> 秒")
}

// mask evens out what this run made anew, at any depth.
func (s DailySnapshot) mask(key string, value any) any {
	if key == "elapsed_seconds" && value != nil {
		return "<elapsed>"
	}
	switch v := value.(type) {
	case string:
		if instant.MatchString(v) {
			for _, layout := range []string{"2006-01-02T15:04:05Z07:00", "2006-01-02 15:04:05Z07:00",
				"2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
				if at, err := time.Parse(layout, v); err == nil {
					if !at.Before(s.Since) {
						return "<ts>"
					}
					break
				}
			}
		}
		return s.text(v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = s.mask(key, v[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for name, item := range v {
			out[name] = s.mask(name, item)
		}
		// the hash of a result that holds something of this run cannot agree; the results themselves are compared
		if result, found := v["result"]; found && v["result_sha256"] != nil && !same(result, out["result"]) {
			out["result_sha256"] = madeAnew
		}
		return out
	}
	return value
}

func same(a, b any) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

func (s DailySnapshot) rows(rows []Row, drop ...string) []Row {
	out := make([]Row, len(rows))
	for i, row := range rows {
		cleaned := maps.Clone(row)
		for _, column := range drop {
			delete(cleaned, column)
		}
		out[i] = s.mask("", cleaned).(map[string]any)
	}
	return out
}

// compareText compares one file of each side, line by line.
func compareText(name string, python, golang string) Category {
	out := Category{Name: name}
	if python != "" {
		out.Python = 1
	}
	if golang != "" {
		out.Go = 1
	}
	want, got := strings.Split(python, "\n"), strings.Split(golang, "\n")
	line := func(lines []string, i int) string {
		if i < len(lines) {
			return lines[i]
		}
		return "（没有这一行）"
	}
	for i := range max(len(want), len(got)) {
		if line(want, i) != line(got, i) {
			out.Diffs = append(out.Diffs, name+" 第 "+strconv.Itoa(i+1)+" 行：Python "+strconv.Quote(line(want, i))+"，Go "+
				strconv.Quote(line(got, i)))
		}
	}
	return out
}

// CompareDaily lists every category of a daily run with both sides' counts and where they differ.
func CompareDaily(python, golang DailySnapshot) []Category {
	compare := func(name string, key []string, of func(DailySnapshot) []Row, drop ...string) Category {
		return compareRows(name, key, python.rows(of(python), drop...), golang.rows(of(golang), drop...))
	}
	numbered := func(rows []Row) []Row { // messages are matched by their place
		out := make([]Row, len(rows))
		for i, row := range rows {
			out[i] = maps.Clone(row)
			out[i]["n"] = strconv.Itoa(1000 + i)[1:]
		}
		return out
	}
	return []Category{
		compare("运行结果", nil, func(s DailySnapshot) []Row { return s.Result }),
		compare("运行记录", []string{"session"}, func(s DailySnapshot) []Row { return s.Runs }),
		compare("体检", []string{"ticker", "role"}, func(s DailySnapshot) []Row { return s.Checkups }),
		compare("简报行", []string{"session"}, func(s DailySnapshot) []Row { return s.Briefs }),
		compareText("草稿文件", python.text(python.DraftFile), golang.text(golang.DraftFile)),
		compareText("终稿文件", python.text(python.FinalFile), golang.text(golang.FinalFile)),
		compare("推送消息", []string{"n"}, func(s DailySnapshot) []Row { return numbered(s.Pushes) }),
		compare("工具调用", []string{"agent_session", "seq"}, func(s DailySnapshot) []Row { return s.ToolCalls }, "called_at"),
		compare("计划", []string{"id", "ticker"}, func(s DailySnapshot) []Row { return s.Plans }),
		compare("计划事件", []string{"plan_id", "session", "event", "source"}, func(s DailySnapshot) []Row { return s.Events }),
		compare("信号", []string{"ticker", "kind", "session"}, func(s DailySnapshot) []Row { return s.Signals }),
		compare("关注名单", []string{"ticker"}, func(s DailySnapshot) []Row { return s.Watchlist }),
		compare("持仓复查", []string{"plan_id", "session"}, func(s DailySnapshot) []Row { return s.Reviews }),
		compare("信号复核", []string{"session", "ticker"}, func(s DailySnapshot) []Row { return s.Verdicts }),
	}
}

// Unchanged names the categories a run did not write to: only rows that were there before were compared.
func Unchanged(before, after DailySnapshot) []string {
	var out []string
	for _, c := range CompareDaily(before, after) {
		if len(c.Diffs) == 0 && c.Go > 0 {
			out = append(out, c.Name)
		}
	}
	return out
}

// RenderDaily writes the report of a daily shadow run.
func RenderDaily(session string, preamble []string, categories []Category) string {
	return render("影子运行（每日任务） "+session, append(preamble[:len(preamble):len(preamble)], dailyRule), categories)
}
