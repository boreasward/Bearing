// Package collectparity compares what the Python and the Go collection wrote into two throwaway databases
// (`ia collect-parity`). Every column of every row is equal, except what is listed here: the columns that differ
// between any two runs (Volatile), the adjusted close within the tolerance of phase 0, the zone a moment is written
// in, and the search results of the news family, which are judged by the news rules of phase 0.
package collectparity

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo/yahooparity"
)

// Row is one row as JSON, numbers kept as their text (json.Number).
type Row = map[string]any

type table struct {
	key      []string // the business key rows are matched by
	volatile []string // left out: they differ between any two runs
}

// Tables are the tables compared row by row; news_items rows of the news search go through News instead.
var Tables = []string{"price_bars", "earnings_dates", "macro_observations", "sector_classifications", "filings",
	"filing_news", "us_research_observations", "us_research_collection_state", "data_fetch_runs"}

var tables = map[string]table{
	"price_bars":             {[]string{"ticker", "price_date", "revision"}, []string{"id", "fetched_at", "created_at"}},
	"earnings_dates":         {[]string{"ticker"}, []string{"id", "fetched_at", "created_at"}},
	"macro_observations":     {[]string{"series_id", "obs_date"}, []string{"id", "fetched_at", "created_at"}},
	"sector_classifications": {[]string{"ticker"}, []string{"id", "fetched_at", "created_at"}},
	"filings": {[]string{"accession_number", "primary_document"},
		[]string{"id", "run_id", "downloaded_at", "created_at"}},
	"filing_news": {[]string{"url", "ticker"}, []string{"id", "fetched_at", "created_at"}},
	"us_research_observations": {[]string{"security_id", "dataset", "natural_key", "revision"},
		[]string{"id", "first_seen_at", "last_seen_at"}},
	"us_research_collection_state": {[]string{"security_id", "dataset"}, []string{"attempted_at", "succeeded_at"}},
	"data_fetch_runs":              {[]string{"family"}, []string{"id", "run_id", "started_at", "finished_at", "created_at"}},
	"filing_text":                  {[]string{"accession_number", "primary_document"}, nil},
}

// Volatile lists, per table, the columns that are not compared (for the report).
func Volatile(name string) []string { return tables[name].volatile }

// scrub drops what is volatile.
func scrub(name string, row Row) Row {
	out := maps.Clone(row)
	for _, column := range tables[name].volatile {
		delete(out, column)
	}
	if name != "data_fetch_runs" {
		return out
	}
	detail, ok := out["detail"].(map[string]any)
	if !ok {
		return out
	}
	detail = maps.Clone(detail)
	delete(detail, "run_id")
	if targets, ok := detail["targets"].([]any); ok {
		cleaned := make([]any, len(targets))
		for i, target := range targets {
			cleaned[i] = target
			if record, ok := target.(map[string]any); ok {
				record = maps.Clone(record)
				delete(record, "elapsed_ms")
				if out["family"] == "news" { // how many headlines the search gave: the news rules
					delete(record, "rows")
					delete(record, "latest")
				}
				cleaned[i] = record
			}
		}
		detail["targets"] = cleaned
	}
	out["detail"] = detail
	return out
}

func text(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprint(value)
	}
	return string(data)
}

func keyOf(name string, row Row) string {
	var parts []string
	for _, column := range tables[name].key {
		parts = append(parts, strings.Trim(text(row[column]), `"`))
	}
	return strings.Join(parts, " ")
}

// sameMoment reports whether two texts are one instant written with different zones or precision.
func sameMoment(a, b string) bool {
	x, errX := time.Parse(time.RFC3339Nano, a)
	y, errY := time.Parse(time.RFC3339Nano, b)
	return errX == nil && errY == nil && x.Equal(y)
}

func walk(name, path string, python, golang any, report func(path, python, golang string)) {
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
				walk(name, child, a, b, report)
			}
		}
		return
	case []any:
		got, ok := golang.([]any)
		if !ok || len(got) != len(want) {
			break
		}
		for i := range want {
			walk(name, fmt.Sprintf("%s[%d]", path, i), want[i], got[i], report)
		}
		return
	case json.Number:
		got, ok := golang.(json.Number)
		if ok && (want == got ||
			(name == "price_bars" && path == "adj_close" && yahooparity.AdjCloseWithin(want.String(), got.String()))) {
			return
		}
	case string:
		if got, ok := golang.(string); ok && (want == got || sameMoment(want, got)) {
			return
		}
	default:
		if python == golang {
			return
		}
	}
	report(path, text(python), text(golang))
}

// Compare lists the differences of one table's rows, matched by their business key.
func Compare(name string, python, golang []Row) []string {
	var diffs []string
	index := func(side string, rows []Row) map[string]Row {
		out := map[string]Row{}
		for _, row := range rows {
			key := keyOf(name, row)
			if _, found := out[key]; found {
				diffs = append(diffs, fmt.Sprintf("%s：%s 里有重复的键 %s", name, side, key))
			}
			out[key] = scrub(name, row)
		}
		return out
	}
	want, got := index("Python", python), index("Go", golang)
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
		switch {
		case !inPython:
			diffs = append(diffs, fmt.Sprintf("%s %s：只在 Go", name, key))
		case !inGo:
			diffs = append(diffs, fmt.Sprintf("%s %s：只在 Python", name, key))
		default:
			walk(name, "", a, b, func(path, python, golang string) {
				diffs = append(diffs, fmt.Sprintf("%s %s：%s Python %s，Go %s", name, key, path, python, golang))
			})
		}
	}
	return diffs
}

// NewsLine is one stock's headlines on both sides.
type NewsLine struct {
	Ticker     string
	Python, Go int
	Shared     int // links both sides have; fewer is recorded, not a difference
	Problems   []string
}

// News applies the news rules of phase 0: every Go item has a title, a link and a publication time in UTC, and when
// Python found any, Go found at least half as many.
func News(tickers []string, python, golang []Row) []NewsLine {
	field := func(row Row, name string) string { value, _ := row[name].(string); return value }
	var out []NewsLine
	for _, ticker := range tickers {
		line := NewsLine{Ticker: ticker}
		links := map[string]bool{}
		for _, row := range python {
			if field(row, "ticker") == ticker {
				line.Python++
				links[field(row, "url")] = true
			}
		}
		for _, row := range golang {
			if field(row, "ticker") != ticker {
				continue
			}
			line.Go++
			url, published := field(row, "url"), field(row, "published_at")
			if links[url] {
				line.Shared++
			}
			problem := func(what string) {
				line.Problems = append(line.Problems, fmt.Sprintf("%s：%s（%q）", ticker, what, url))
			}
			if strings.TrimSpace(field(row, "title")) == "" {
				problem("标题为空")
			}
			if url == "" {
				problem("链接为空")
			}
			if published == "" {
				problem("没有发布时间")
			} else if _, err := time.Parse(time.RFC3339Nano, published); err != nil {
				problem("发布时间解析不了：" + published)
			}
		}
		if line.Go*2 < line.Python {
			line.Problems = append(line.Problems,
				fmt.Sprintf("%s：条数 %d 不到参照的一半（%d）", ticker, line.Go, line.Python))
		}
		out = append(out, line)
	}
	return out
}
