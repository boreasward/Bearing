package collectparity

import (
	"encoding/json"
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

func bar(day, close, adj string) string {
	return `{"ticker":"KO","price_date":"` + day + `","revision":1,"open":10.000000,"high":10.000000,"low":10.000000,` +
		`"close":` + close + `,"adj_close":` + adj + `,"volume":5,"split_factor":1.000000,"source":"yfinance"}`
}

func contains(t *testing.T, diffs []string, parts ...string) {
	t.Helper()
	for _, diff := range diffs {
		matched := true
		for _, part := range parts {
			matched = matched && strings.Contains(diff, part)
		}
		if matched {
			return
		}
	}
	t.Errorf("no difference mentioning %v in %q", parts, diffs)
}

func TestOnlyTheAdjustedCloseHasATolerance(t *testing.T) {
	python := rows(t, bar("2026-12-03", "100.000000", "100.000000"))
	within := rows(t, bar("2026-12-03", "100.000000", "100.000500")) // relative 5e-6, inclusive
	if diffs := Compare("price_bars", python, within); len(diffs) != 0 {
		t.Errorf("within tolerance: %q", diffs)
	}
	contains(t, Compare("price_bars", python, rows(t, bar("2026-12-03", "100.000000", "100.000501"))),
		"adj_close", "100.000501", "KO", "2026-12-03")
	contains(t, Compare("price_bars", python, rows(t, bar("2026-12-03", "100.000001", "100.000000"))),
		"close", "100.000001")
	// the tolerance belongs to price_bars.adj_close alone
	macro := func(value string) []Row {
		return rows(t, `{"series_id":"T10Y2Y","obs_date":"2026-12-03","value":`+value+`}`)
	}
	contains(t, Compare("macro_observations", macro("100.000000"), macro("100.000001")), "value")
}

func TestMissingExtraAndDuplicateRows(t *testing.T) {
	python := rows(t, bar("2026-12-02", "1.000000", "1.000000"), bar("2026-12-03", "1.000000", "1.000000"))
	diffs := Compare("price_bars", python, rows(t, bar("2026-12-03", "1.000000", "1.000000"),
		bar("2026-12-04", "1.000000", "1.000000")))
	contains(t, diffs, "只在 Python", "2026-12-02")
	contains(t, diffs, "只在 Go", "2026-12-04")
	if len(diffs) != 2 {
		t.Errorf("%q", diffs)
	}
	contains(t, Compare("price_bars", python, append(rows(t, bar("2026-12-02", "1.000000", "1.000000")), python...)),
		"重复")
}

func TestColumnsAndNullsAreCompared(t *testing.T) {
	python := rows(t, `{"ticker":"KO","sic":"2080","sic_description":null,"group":"consumer","source":"sec"}`)
	contains(t, Compare("sector_classifications", python,
		rows(t, `{"ticker":"KO","sic":"2080","sic_description":"","group":"consumer","source":"sec"}`)), "sic_description")
	contains(t, Compare("sector_classifications", python,
		rows(t, `{"ticker":"KO","sic":"2080","group":"consumer","source":"sec"}`)), "sic_description")
}

// run builds one data_fetch_runs row with one target.
func run(family, status, latest string, rowsWritten, elapsed int) string {
	number := func(n int) string { data, _ := json.Marshal(n); return string(data) }
	return `{"family":"` + family + `","job":"v3","trigger":"manual_batch","scope":"daily","ticker":null,` +
		`"session":"2026-12-04","status":"` + status + `","target_count":1,"ok_count":1,"failures":[],` +
		`"detail":{"scope":"daily","targets":[{"target":"KO","ok":true,"attempts":1,"rows":` + number(rowsWritten) +
		`,"latest":"` + latest + `","elapsed_ms":` + number(elapsed) + `}]}}`
}

func TestFetchRunsIgnoreElapsedTimeAndTheZoneOfAMoment(t *testing.T) {
	python := rows(t, run("earnings", "success", "2026-12-08T09:00:00.5+08:00", 1, 900))
	golang := rows(t, run("earnings", "success", "2026-12-08T01:00:00.500000+00:00", 1, 3))
	if diffs := Compare("data_fetch_runs", python, golang); len(diffs) != 0 {
		t.Errorf("%q", diffs)
	}
	contains(t, Compare("data_fetch_runs", python,
		rows(t, run("earnings", "success", "2026-12-08T01:00:00.600000+00:00", 1, 900))), "earnings", "latest")
	contains(t, Compare("data_fetch_runs", python,
		rows(t, run("earnings", "partial", "2026-12-08T09:00:00.5+08:00", 2, 900))), "status")
}

// A search answers differently minute by minute: how many headlines a news target wrote is judged by the news rules,
// everything else about the run still exactly.
func TestNewsFetchRunsLeaveTheHeadlineCountsToTheNewsRules(t *testing.T) {
	python := rows(t, run("news", "success", "2026-12-08T01:00:00+00:00", 8, 1))
	if diffs := Compare("data_fetch_runs", python,
		rows(t, run("news", "success", "2026-12-08T02:00:00+00:00", 6, 2))); len(diffs) != 0 {
		t.Errorf("%q", diffs)
	}
	contains(t, Compare("data_fetch_runs", python,
		rows(t, run("news", "failed", "2026-12-08T01:00:00+00:00", 8, 1))), "news", "status")
}

func headline(ticker, url, title, published string) string {
	at := "null"
	if published != "" {
		at = `"` + published + `"`
	}
	return `{"ticker":"` + ticker + `","source":"yfinance","url":"` + url + `","title":"` + title +
		`","published_at":` + at + `}`
}

func TestNewsRules(t *testing.T) {
	at := "2026-12-04T10:00:00+00:00"
	python := rows(t, headline("KO", "https://a", "t", at), headline("KO", "https://b", "t", at),
		headline("KO", "https://c", "t", at), headline("KO", "https://d", "t", at))
	golang := rows(t, headline("KO", "https://a", "t", at), headline("KO", "https://z", "t", at))
	lines := News([]string{"KO", "ARM"}, python, golang)
	if len(lines) != 2 || lines[0].Ticker != "KO" || lines[0].Python != 4 || lines[0].Go != 2 || lines[0].Shared != 1 ||
		len(lines[0].Problems) != 0 { // half is enough, links that differ are only recorded
		t.Fatalf("%+v", lines)
	}
	if lines[1].Python != 0 || lines[1].Go != 0 || len(lines[1].Problems) != 0 {
		t.Errorf("%+v", lines[1])
	}
	few := News([]string{"KO"}, python, golang[:1])
	contains(t, few[0].Problems, "不到参照的一半")
	bad := News([]string{"KO"}, nil, rows(t, headline("KO", "https://a", "", at), headline("KO", "", "t", at),
		headline("KO", "https://b", "t", ""), headline("KO", "https://c", "t", "yesterday")))
	for _, want := range []string{"标题为空", "链接为空", "没有发布时间", "解析不了"} {
		contains(t, bad[0].Problems, want)
	}
}
