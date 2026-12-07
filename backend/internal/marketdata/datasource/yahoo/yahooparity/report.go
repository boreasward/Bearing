package yahooparity

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
)

// Fetcher is the part of yahoo.Client that the comparison uses.
type Fetcher interface {
	DailyBars(ctx context.Context, ticker string, start, end time.Time) ([]yahoo.Bar, []time.Time, error)
	NextEarnings(ctx context.Context, ticker string, today time.Time) (*time.Time, error)
	News(ctx context.Context, ticker string, count int) ([]yahoo.NewsItem, error)
}

const (
	workers       = 4
	invalidSymbol = "ZZZZNOTREAL"
	emptyTicker   = "NVDA"
	listed        = 20 // differences listed per ticker
)

// a weekend: a range without any session
var (
	emptyStart = time.Date(2024, 6, 8, 0, 0, 0, 0, time.UTC)
	emptyEnd   = time.Date(2024, 6, 9, 0, 0, 0, 0, time.UTC)
)

// BarsResult is the comparison of one stock's history.
type BarsResult struct {
	Ticker, Start, End, ExportedAt             string
	WantDays, GotDays, WantSkipped, GotSkipped int
	Elapsed                                    time.Duration
	Err                                        string
	Diffs                                      []Diff
}

// EarningsRow is one line of the earnings comparison.
type EarningsRow struct {
	Ticker, Want, Got string
	Err               string
}

// ConcurrentResult measures fetching one year of bars of every ticker with several workers.
type ConcurrentResult struct {
	Workers, Tickers, Succeeded, RateLimited int
	Elapsed                                  time.Duration
	Errors                                   []string
}

// ErrorCase is what a request that has to fail actually returned.
type ErrorCase struct {
	Name, Request, Kind, Detail string
	OK                          bool
}

// Report is the outcome of a whole run.
type Report struct {
	RanAt                           time.Time
	Proxy                           string
	Bars                            []BarsResult
	EarningsToday, EarningsExported string
	Earnings                        []EarningsRow
	NewsExported                    string
	News                            []NewsOverlap
	NewsFails                       []Diff
	NewsErrors                      []string
	Concurrent                      ConcurrentResult
	ErrorCases                      []ErrorCase
}

// Failures names the parts of the gate that did not pass; empty means it passed. The concurrency measurement is
// reported but does not judge.
func (r Report) Failures() []string {
	var failed []string
	for _, b := range r.Bars {
		if b.Err != "" || len(b.Diffs) > 0 {
			failed = append(failed, "日线")
			break
		}
	}
	for _, e := range r.Earnings {
		if e.Err != "" || e.Want != e.Got {
			failed = append(failed, "财报日")
			break
		}
	}
	if len(r.NewsFails) > 0 {
		failed = append(failed, "资讯")
	}
	for _, c := range r.ErrorCases {
		if !c.OK {
			failed = append(failed, "异常")
			break
		}
	}
	return failed
}

// Run fetches everything the reference under dir covers and compares it. The error is only about the reference
// itself; what goes wrong while fetching is part of the report.
func Run(ctx context.Context, f Fetcher, dir string, now time.Time) (Report, error) {
	report := Report{RanAt: now}
	references := make([]BarsRef, 0, len(BarTickers))
	for _, ticker := range BarTickers {
		ref, err := LoadBars(BarsPath(dir, ticker))
		if err != nil {
			return report, err
		}
		references = append(references, ref)
	}
	earnings, err := LoadEarnings(filepath.Join(dir, "earnings.json"))
	if err != nil {
		return report, err
	}
	headlines, err := LoadNews(filepath.Join(dir, "news.json"))
	if err != nil {
		return report, err
	}
	today, err := time.Parse(time.DateOnly, earnings.Today)
	if err != nil {
		return report, fmt.Errorf("earnings.json today: %w", err)
	}

	for _, ref := range references {
		start, errStart := time.Parse(time.DateOnly, ref.Start)
		end, errEnd := time.Parse(time.DateOnly, ref.End)
		if err := errors.Join(errStart, errEnd); err != nil {
			return report, fmt.Errorf("bars reference of %s: %w", ref.Ticker, err)
		}
		result := BarsResult{Ticker: ref.Ticker, Start: ref.Start, End: ref.End, ExportedAt: ref.ExportedAt,
			WantDays: len(ref.Bars), WantSkipped: len(ref.Skipped)}
		began := time.Now()
		bars, skipped, err := f.DailyBars(ctx, ref.Ticker, start, end)
		result.Elapsed = time.Since(began)
		if err != nil {
			result.Err = err.Error()
		} else {
			result.GotDays, result.GotSkipped = len(bars), len(skipped)
			result.Diffs = CompareBars(ref, bars, skipped)
		}
		report.Bars = append(report.Bars, result)
	}

	report.EarningsToday, report.EarningsExported = earnings.Today, earnings.ExportedAt
	for _, ticker := range Tickers {
		row := EarningsRow{Ticker: ticker, Want: wantedDate(earnings.Items[ticker]), Got: notFetched}
		if next, err := f.NextEarnings(ctx, ticker, today); err != nil {
			row.Err = err.Error()
		} else {
			row.Got = dateText(next)
		}
		report.Earnings = append(report.Earnings, row)
	}

	report.NewsExported = headlines.ExportedAt
	got := map[string][]yahoo.NewsItem{}
	for _, ticker := range Tickers {
		items, err := f.News(ctx, ticker, headlines.NewsCount)
		if err != nil {
			report.NewsErrors = append(report.NewsErrors, ticker+": "+err.Error())
			continue
		}
		got[ticker] = items
	}
	report.NewsFails, report.News = CheckNews(headlines, got)

	report.Concurrent = concurrently(ctx, f, now)
	report.ErrorCases = []ErrorCase{
		errorCase(ctx, f, "无效代码", invalidSymbol, today.AddDate(0, 0, -7), today),
		errorCase(ctx, f, "空区间（周末）", emptyTicker, emptyStart, emptyEnd),
	}
	return report, nil
}

func concurrently(ctx context.Context, f Fetcher, now time.Time) ConcurrentResult {
	result := ConcurrentResult{Workers: workers, Tickers: len(Tickers)}
	failures := make([]error, len(Tickers))
	slots := make(chan struct{}, workers)
	var wg sync.WaitGroup
	began := time.Now()
	for i, ticker := range Tickers {
		slots <- struct{}{}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-slots }()
			_, _, failures[i] = f.DailyBars(ctx, ticker, now.AddDate(-1, 0, 0), now)
		}()
	}
	wg.Wait()
	result.Elapsed = time.Since(began)
	for i, err := range failures {
		switch {
		case err == nil:
			result.Succeeded++
			continue
		case errors.Is(err, yahoo.ErrRateLimited):
			result.RateLimited++
		}
		result.Errors = append(result.Errors, Tickers[i]+": "+err.Error())
	}
	return result
}

func kindName(err error) string {
	switch {
	case err == nil:
		return "无错误"
	case errors.Is(err, yahoo.ErrEmpty):
		return "ErrEmpty"
	case errors.Is(err, yahoo.ErrRateLimited):
		return "ErrRateLimited"
	case errors.Is(err, yahoo.ErrNetwork):
		return "ErrNetwork"
	}
	return "其他"
}

func errorCase(ctx context.Context, f Fetcher, name, ticker string, start, end time.Time) ErrorCase {
	_, _, err := f.DailyBars(ctx, ticker, start, end)
	result := ErrorCase{
		Name:    name,
		Request: fmt.Sprintf("%s %s..%s", ticker, start.Format(time.DateOnly), end.Format(time.DateOnly)),
		Kind:    kindName(err),
		OK:      errors.Is(err, yahoo.ErrEmpty),
	}
	if err != nil {
		result.Detail = err.Error()
	}
	return result
}

// FieldSummary counts the differences of one field and, for numbers, how far apart the two sides are at most.
type FieldSummary struct {
	Field                    string
	Count                    int
	MaxAbsolute, MaxRelative string // empty for values that are not numbers
}

// Summarize describes differences by field. It only informs: any difference fails the comparison.
func Summarize(diffs []Diff) []FieldSummary {
	counts := map[string]int{}
	absolute, relative := map[string]decimal.Decimal{}, map[string]float64{}
	for _, d := range diffs {
		counts[d.Field]++
		want, errWant := decimal.NewFromString(d.Want)
		got, errGot := decimal.NewFromString(d.Got)
		if errWant != nil || errGot != nil {
			continue
		}
		gap := want.Sub(got).Abs()
		absolute[d.Field] = decimal.Max(absolute[d.Field], gap)
		if !want.IsZero() {
			relative[d.Field] = max(relative[d.Field], gap.InexactFloat64()/want.Abs().InexactFloat64())
		}
	}
	summary := make([]FieldSummary, 0, len(counts))
	for _, field := range slices.Sorted(maps.Keys(counts)) {
		entry := FieldSummary{Field: field, Count: counts[field]}
		if gap, numeric := absolute[field]; numeric {
			entry.MaxAbsolute, entry.MaxRelative = gap.StringFixed(6), fmt.Sprintf("%.1e", relative[field])
		}
		summary = append(summary, entry)
	}
	return summary
}

// WriteDiffsCSV writes every difference of a run, which the Markdown report only samples.
func WriteDiffsCSV(w io.Writer, r Report) error {
	out := csv.NewWriter(w)
	rows := [][]string{{"section", "ticker", "date", "field", "python", "go"}}
	add := func(section string, d Diff) {
		rows = append(rows, []string{section, d.Ticker, d.Date, d.Field, d.Want, d.Got})
	}
	for _, b := range r.Bars {
		if b.Err != "" {
			add("bars", Diff{Ticker: b.Ticker, Field: "fetch", Got: b.Err})
		}
		for _, d := range b.Diffs {
			add("bars", d)
		}
	}
	for _, e := range r.Earnings {
		if e.Err != "" || e.Want != e.Got {
			add("earnings", Diff{Ticker: e.Ticker, Field: "next_earnings", Want: e.Want, Got: e.Got})
		}
	}
	for _, d := range r.NewsFails {
		add("news", d)
	}
	return out.WriteAll(rows)
}

func summaryText(diffs []Diff) string {
	var parts []string
	for _, s := range Summarize(diffs) {
		part := fmt.Sprintf("%s %d 处", s.Field, s.Count)
		if s.MaxAbsolute != "" {
			part += fmt.Sprintf("（最大绝对差 %s，最大相对差 %s）", s.MaxAbsolute, s.MaxRelative)
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "；")
}

// cell keeps a value from breaking out of its table cell.
func cell(value string) string {
	return strings.NewReplacer("|", "\\|", "\r", " ", "\n", " ").Replace(value)
}

func verdict(ok bool) string {
	if ok {
		return "通过"
	}
	return "失败"
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.1fs", d.Seconds()) }

// RenderMarkdown writes the report as the tables that docs/operations/go-yfinance-parity.md records.
func RenderMarkdown(r Report) string {
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	row := func(values ...any) {
		cells := make([]string, len(values))
		for i, value := range values {
			cells[i] = cell(fmt.Sprint(value))
		}
		line("| %s |", strings.Join(cells, " | "))
	}
	table := func(headers ...any) {
		row(headers...)
		line("|%s", strings.Repeat(" --- |", len(headers)))
	}

	line("## go-yfinance 对照结果")
	line("")
	if failed := r.Failures(); len(failed) == 0 {
		line("结论：通过")
	} else {
		line("结论：未通过（%s）", strings.Join(failed, "、"))
	}
	line("")
	line("运行时间：%s；代理：%s", r.RanAt.UTC().Format(time.RFC3339), orNone(r.Proxy))

	line("\n### 日线\n")
	line("日线口径：adj_close 相对容差 %s（含），其余字段逐位相等\n", tolerancePretty)
	table("股票", "Python 交易日", "Go 交易日", "Python 跳过", "Go 跳过", "差异数", "结果", "区间", "单只耗时", "参照导出时间")
	for _, x := range r.Bars {
		row(x.Ticker, x.WantDays, x.GotDays, x.WantSkipped, x.GotSkipped, len(x.Diffs),
			verdict(x.Err == "" && len(x.Diffs) == 0), x.Start+".."+x.End, seconds(x.Elapsed), x.ExportedAt)
	}
	for _, x := range r.Bars {
		if x.Err != "" {
			line("\n%s 取数失败：%s", x.Ticker, cell(x.Err))
		}
		if len(x.Diffs) == 0 {
			continue
		}
		line("\n%s 的差异（共 %d 处，列出前 %d 处）。按字段：%s\n", x.Ticker, len(x.Diffs), min(len(x.Diffs), listed),
			summaryText(x.Diffs))
		table("股票", "日期", "字段", "Python", "Go")
		for _, d := range x.Diffs[:min(len(x.Diffs), listed)] {
			row(d.Ticker, d.Date, d.Field, d.Want, d.Got)
		}
	}

	line("\n### 财报日（today = %s，参照导出时间 %s）\n", r.EarningsToday, r.EarningsExported)
	table("股票", "Python", "Go", "结果", "错误")
	for _, e := range r.Earnings {
		row(e.Ticker, e.Want, e.Got, verdict(e.Err == "" && e.Want == e.Got), e.Err)
	}

	line("\n### 资讯（参照导出时间 %s）\n", r.NewsExported)
	failedNews := map[string]bool{}
	for _, d := range r.NewsFails {
		failedNews[d.Ticker] = true
	}
	table("股票", "Python 条数", "Go 条数", "相同链接", "结果")
	for _, n := range r.News {
		row(n.Ticker, n.Reference, n.Got, n.Shared, verdict(!failedNews[n.Ticker]))
	}
	if len(r.NewsFails) > 0 {
		line("")
		table("股票", "字段", "要求", "实际")
		for _, d := range r.NewsFails {
			row(d.Ticker, d.Field, d.Want, d.Got)
		}
	}
	for _, e := range r.NewsErrors {
		line("\n取数失败：%s", cell(e))
	}
	for _, n := range r.News {
		if n.Shared > 0 || n.Reference+n.Got == 0 {
			continue
		}
		line("\n%s 两边没有相同链接，标题并列（只记录，不判失败）：\n", n.Ticker)
		table("Python", "Go")
		for i := range max(len(n.ReferenceTitles), len(n.GotTitles)) {
			row(at(n.ReferenceTitles, i), at(n.GotTitles, i))
		}
	}

	c := r.Concurrent
	line("\n### 并发\n")
	line("并发 %d 取 %d 只近一年日线：总耗时 %s，成功 %d，429 次数：%d", c.Workers, c.Tickers, seconds(c.Elapsed),
		c.Succeeded, c.RateLimited)
	for _, e := range c.Errors {
		line("\n- %s", cell(e))
	}

	line("\n### 异常\n")
	table("情形", "请求", "错误种类", "结果", "错误信息")
	for _, x := range r.ErrorCases {
		row(x.Name, x.Request, x.Kind, verdict(x.OK), x.Detail)
	}
	return b.String()
}

func orNone(value string) string {
	if value == "" {
		return "无"
	}
	return value
}

func at(values []string, i int) string {
	if i < len(values) {
		return values[i]
	}
	return ""
}
