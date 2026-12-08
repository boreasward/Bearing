package shadow

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// Row is one row as JSON, numbers kept as their text (json.Number).
type Row = map[string]any

// Snapshot is what one side's facts run left behind.
type Snapshot struct {
	Runs, Checkups, Signals, Plans, Events []Row
	Review                                 []Row // the review part of the command's result
	DraftFile                              string
	BacktestRuns, Trades                   []Row // only with the backtest
}

// The normalization, the whole of it: these columns differ between any two runs and are not compared, and a run id is
// written as <run_id> wherever it appears.
var volatile = []string{"id", "run_id", "created_at", "updated_at", "started_at", "finished_at", "fetched_at"}

var runID = regexp.MustCompile(`v3-\d{14}-[0-9a-f]{8}`)

const draftRule = "草稿文件"

// Category is one kind of result: how many items each side has and where they differ.
type Category struct {
	Name       string
	Python, Go int
	Diffs      []string
}

func decode(document string) (Row, error) {
	decoder := json.NewDecoder(strings.NewReader(document))
	decoder.UseNumber()
	var row Row
	return row, decoder.Decode(&row)
}

func query(conn *gorm.DB, statement string, args ...any) ([]Row, error) {
	var documents []string
	if err := conn.Raw(statement, args...).Scan(&documents).Error; err != nil {
		return nil, err
	}
	out := make([]Row, len(documents))
	for i, document := range documents {
		row, err := decode(document)
		if err != nil {
			return nil, err
		}
		out[i] = row
	}
	return out, nil
}

// Read takes one side's results out of its database: the run with that id and its check-ups, every signal, plan and
// plan event, and with backtestRun the backtest run and its trades.
func Read(conn *gorm.DB, run string, backtestRun int64) (Snapshot, error) {
	var out Snapshot
	const all = "SELECT to_jsonb(t)::text FROM "
	for _, step := range []struct {
		into *[]Row
		sql  string
		args []any
	}{
		{&out.Runs, all + "v3_runs t WHERE run_id = ?", []any{run}},
		{&out.Checkups, all + "v3_checkups t WHERE run_id = ?", []any{run}},
		{&out.Signals, all + "v3_signals t", nil},
		{&out.Plans, all + "v3_plans t", nil},
		{&out.Events, all + "v3_plan_events t", nil},
	} {
		rows, err := query(conn, step.sql, step.args...)
		if err != nil {
			return out, err
		}
		*step.into = rows
	}
	if backtestRun == 0 {
		return out, nil
	}
	var err error
	if out.BacktestRuns, err = query(conn, all+"v3_backtest_runs t WHERE id = ?", backtestRun); err != nil {
		return out, err
	}
	out.Trades, err = query(conn, all+"v3_backtest_trades t WHERE run_id = ?", backtestRun)
	return out, err
}

// Review reads the review part of a facts run's JSON result.
func Review(result []byte) ([]Row, error) {
	row, err := decode(string(result))
	if err != nil {
		return nil, err
	}
	review, ok := row["review"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("result has no review")
	}
	return []Row{review}, nil
}

func normalize(value any) any {
	switch v := value.(type) {
	case string:
		return runID.ReplaceAllString(v, "<run_id>")
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = normalize(v[i])
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = normalize(item)
		}
		return out
	}
	return value
}

func text(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	if len(data) > 300 {
		return string(data[:300]) + "…"
	}
	return string(data)
}

func walk(path string, python, golang any, report func(path, python, golang string)) {
	switch want := python.(type) {
	case map[string]any:
		got, ok := golang.(map[string]any)
		if !ok {
			break
		}
		keys := slices.Collect(maps.Keys(want))
		for key := range got {
			if _, found := want[key]; !found {
				keys = append(keys, key)
			}
		}
		slices.Sort(keys)
		for _, key := range keys {
			a, inPython := want[key]
			b, inGo := got[key]
			child := strings.TrimPrefix(path+"."+key, ".")
			switch {
			case !inPython:
				report(child, "没有这一项", text(b))
			case !inGo:
				report(child, text(a), "没有这一项")
			default:
				walk(child, a, b, report)
			}
		}
		return
	case []any:
		got, ok := golang.([]any)
		if !ok || len(got) != len(want) {
			break
		}
		for i := range want {
			walk(fmt.Sprintf("%s[%d]", path, i), want[i], got[i], report)
		}
		return
	case json.Number: // the same value written differently (60.1 and 60.10) is the same number
		got, ok := golang.(json.Number)
		if !ok {
			break
		}
		a, errA := decimal.NewFromString(want.String())
		b, errB := decimal.NewFromString(got.String())
		if errA == nil && errB == nil && a.Equal(b) {
			return
		}
	default:
		if python == golang {
			return
		}
	}
	report(path, text(python), text(golang))
}

// compareRows matches rows by their business key; rows sharing a key are matched in a fixed order, so a repeated one
// shows up as extra.
func compareRows(name string, key []string, python, golang []Row) Category {
	out := Category{Name: name, Python: len(python), Go: len(golang)}
	index := func(rows []Row) map[string]Row {
		type keyed struct {
			key, text string
			row       Row
		}
		items := make([]keyed, len(rows))
		for i, row := range rows {
			var parts []string
			for _, column := range key {
				parts = append(parts, strings.Trim(text(row[column]), `"`))
			}
			cleaned := maps.Clone(row)
			for _, column := range volatile {
				delete(cleaned, column)
			}
			cleaned = normalize(cleaned).(map[string]any)
			data, _ := json.Marshal(cleaned)
			items[i] = keyed{strings.Join(parts, " "), string(data), cleaned}
		}
		slices.SortFunc(items, func(a, b keyed) int {
			return strings.Compare(a.key+"\x00"+a.text, b.key+"\x00"+b.text)
		})
		found, seen := map[string]Row{}, map[string]int{}
		for _, item := range items {
			seen[item.key]++
			at := item.key
			if seen[item.key] > 1 {
				at = fmt.Sprintf("%s #%d", item.key, seen[item.key])
			}
			found[at] = item.row
		}
		return found
	}
	want, got := index(python), index(golang)
	keys := slices.Collect(maps.Keys(want))
	for k := range got {
		if _, found := want[k]; !found {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		a, inPython := want[k]
		b, inGo := got[k]
		switch {
		case !inPython:
			out.Diffs = append(out.Diffs, strings.TrimSpace(name+" "+k)+"：只在 Go")
		case !inGo:
			out.Diffs = append(out.Diffs, strings.TrimSpace(name+" "+k)+"：只在 Python")
		default:
			walk("", a, b, func(path, python, golang string) {
				out.Diffs = append(out.Diffs, fmt.Sprintf("%s：%s Python %s，Go %s", strings.TrimSpace(name+" "+k), path,
					python, golang))
			})
		}
	}
	return out
}

// compareDrafts compares the draft brief, as stored in the run and as written to the file, line by line.
func compareDrafts(python, golang Snapshot) Category {
	out := Category{Name: "草稿简报"}
	stored := func(s Snapshot) (string, bool) {
		if len(s.Runs) != 1 {
			return "", false
		}
		draft, ok := s.Runs[0]["draft_md"].(string)
		return draft, ok
	}
	file := func(s Snapshot) (string, bool) { return s.DraftFile, s.DraftFile != "" }
	for _, each := range []struct {
		name string
		of   func(Snapshot) (string, bool)
	}{{"运行记录 draft_md", stored}, {draftRule, file}} {
		a, inPython := each.of(python)
		b, inGo := each.of(golang)
		if inPython {
			out.Python++
		}
		if inGo {
			out.Go++
		}
		if !inPython && !inGo {
			continue
		}
		want := strings.Split(runID.ReplaceAllString(a, "<run_id>"), "\n")
		got := strings.Split(runID.ReplaceAllString(b, "<run_id>"), "\n")
		for i := range max(len(want), len(got)) {
			line := func(lines []string) string {
				if i < len(lines) {
					return lines[i]
				}
				return "（没有这一行）"
			}
			if line(want) != line(got) {
				out.Diffs = append(out.Diffs, fmt.Sprintf("%s 第 %d 行：Python %q，Go %q", each.name, i+1, line(want), line(got)))
			}
		}
	}
	return out
}

// changeRows drops the volatile columns of the review's changes, which are plan event rows.
func changeRows(reviews []Row) []Row {
	out := make([]Row, len(reviews))
	for i, review := range reviews {
		out[i] = maps.Clone(review)
		changes, ok := review["changes"].([]any)
		if !ok {
			continue
		}
		cleaned := make([]any, len(changes))
		for j, change := range changes {
			cleaned[j] = change
			if event, ok := change.(map[string]any); ok {
				event = maps.Clone(event)
				for _, column := range volatile {
					delete(event, column)
				}
				cleaned[j] = event
			}
		}
		out[i]["changes"] = cleaned
	}
	return out
}

// Compare lists the categories of the two sides; the backtest ones only when a backtest ran.
func Compare(python, golang Snapshot) []Category {
	out := []Category{
		compareDrafts(python, golang),
		compareRows("运行记录", []string{"session"}, python.Runs, golang.Runs),
		compareRows("体检", []string{"ticker", "role"}, python.Checkups, golang.Checkups),
		compareRows("信号", []string{"ticker", "kind", "session"}, python.Signals, golang.Signals),
		compareRows("计划", []string{"id", "ticker"}, python.Plans, golang.Plans),
		compareRows("计划事件", []string{"plan_id", "session", "event", "source"}, python.Events, golang.Events),
		compareRows("复查结论", nil, changeRows(python.Review), changeRows(golang.Review)),
	}
	if len(python.BacktestRuns)+len(golang.BacktestRuns) > 0 {
		out = append(out,
			compareRows("回测运行", nil, python.BacktestRuns, golang.BacktestRuns),
			compareRows("回测逐笔", []string{"ticker", "session", "control"}, python.Trades, golang.Trades))
	}
	return out
}

// Differences is the total over the categories.
func Differences(categories []Category) int {
	n := 0
	for _, c := range categories {
		n += len(c.Diffs)
	}
	return n
}
