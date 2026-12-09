package yahooparity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
)

// contractsDir is the committed reference exported from Python (backend/testdata/yahoo).
const contractsDir = "../../../../../testdata/yahoo"

func day(text string) time.Time {
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return d
}

func bar(date, price string, volume int64, split string) yahoo.Bar {
	p := decimal.RequireFromString(price)
	return yahoo.Bar{Date: day(date), Open: p, High: p, Low: p, Close: p, AdjClose: p, Volume: volume,
		SplitFactor: decimal.RequireFromString(split)}
}

func reference() BarsRef {
	row := func(date, price string, volume int64, split string) BarRow {
		return BarRow{Date: date, Open: price, High: price, Low: price, Close: price, AdjClose: price, Volume: volume,
			SplitFactor: split}
	}
	return BarsRef{
		Ticker: "NVDA", Start: "2024-06-07", End: "2024-06-11", LastSession: "2024-06-11",
		ExportedAt: "2026-12-06T00:00:00+00:00", Skipped: []string{"2024-06-11"},
		Bars: []BarRow{row("2024-06-07", "120.888000", 100, "1.000000"), row("2024-06-10", "121.790001", 200, "10.000000")},
	}
}

func matching() ([]yahoo.Bar, []time.Time) {
	return []yahoo.Bar{bar("2024-06-07", "120.888", 100, "1"), bar("2024-06-10", "121.790001", 200, "10")},
		[]time.Time{day("2024-06-11")}
}

func TestCompareBarsAcceptsTheSameData(t *testing.T) {
	bars, skipped := matching()
	if diffs := CompareBars(reference(), bars, skipped); len(diffs) != 0 {
		t.Fatalf("diffs = %v", diffs)
	}
}

// Every kind of mismatch is reported. Only adj_close has a tolerance (AdjCloseTolerance); every other field is compared exactly.
func TestCompareBarsReportsEveryKindOfDifference(t *testing.T) {
	bump := func(value *decimal.Decimal, by string) { *value = value.Add(decimal.RequireFromString(by)) }
	cases := []struct {
		name   string
		change func(bars []yahoo.Bar, skipped []time.Time) ([]yahoo.Bar, []time.Time)
		want   string
	}{
		{"open off by a millionth", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			bump(&b[0].Open, "0.000001")
			return b, s
		}, "2024-06-07 open"},
		{"high off by a millionth", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			bump(&b[0].High, "-0.000001")
			return b, s
		}, "2024-06-07 high"},
		{"low off by a millionth", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			bump(&b[1].Low, "0.000001")
			return b, s
		}, "2024-06-10 low"},
		{"close off by a millionth", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			bump(&b[1].Close, "0.000001")
			return b, s
		}, "2024-06-10 close"},
		{"adjusted close off by more than the tolerance", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			bump(&b[1].AdjClose, "0.0013")
			return b, s
		}, "2024-06-10 adj_close"},
		{"a seventh decimal is not rounded away", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			bump(&b[0].Close, "0.0000001")
			return b, s
		}, "2024-06-07 close"},
		{"volume off by one", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) { b[0].Volume++; return b, s }, "2024-06-07 volume"},
		{"split factor", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			b[1].SplitFactor = decimal.New(1, 0)
			return b, s
		}, "2024-06-10 split_factor"},
		{"a day too few", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) { return b[:1], s }, "2024-06-10 day"},
		{"a day too many", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) {
			return append(b, bar("2024-06-12", "1", 1, "1")), s
		}, "2024-06-12 day"},
		{"a day twice", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) { return append(b, b[1]), s }, "2024-06-10 day"},
		{"a skipped day missing", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) { return b, nil }, "2024-06-11 skipped"},
		{"another skipped day", func(b []yahoo.Bar, s []time.Time) ([]yahoo.Bar, []time.Time) { return b, append(s, day("2024-06-13")) }, "2024-06-13 skipped"},
	}
	for _, c := range cases {
		bars, skipped := c.change(matching())
		diffs := CompareBars(reference(), bars, skipped)
		if len(diffs) != 1 || diffs[0].Ticker != "NVDA" || diffs[0].Date+" "+diffs[0].Field != c.want || diffs[0].Want == diffs[0].Got {
			t.Errorf("%s: diffs = %+v, want one for %s", c.name, diffs, c.want)
		}
	}
}

// Yahoo's adjusted close differs by float32-sized amounts between two requests for the same range (even for the
// Python chain against itself), so adj_close is compared with a relative tolerance and nothing else is.
func TestAdjCloseToleranceIsRelativeAndInclusive(t *testing.T) {
	if AdjCloseTolerance != "0.000005" {
		t.Fatalf("AdjCloseTolerance = %s, want the agreed 5e-6", AdjCloseTolerance)
	}
	if !decimal.RequireFromString(AdjCloseTolerance).Equal(decimal.RequireFromString(tolerancePretty)) {
		t.Errorf("tolerancePretty %s is not AdjCloseTolerance %s", tolerancePretty, AdjCloseTolerance)
	}
	for _, c := range []struct {
		name, want, got string
		ok              bool
	}{
		{"identical", "121.790001", "121.790001", true},
		{"below the tolerance", "121.790001", "121.790500", true},
		{"below, other direction", "121.790001", "121.789500", true},
		{"exactly the tolerance", "100.000000", "100.000500", true},
		{"exactly the tolerance, other direction", "100.000000", "99.999500", true},
		{"just above the tolerance", "100.000000", "100.000501", false},
		{"just above, other direction", "100.000000", "99.999499", false},
		{"relative, not absolute: a cheap stock", "2.000000", "2.000020", false},
		{"relative, not absolute: an expensive stock", "5000.000000", "5000.020000", true},
		{"a tiny price wrong in the sixth place", "0.000100", "0.000101", false},
	} {
		ref := reference()
		ref.Bars[1].AdjClose = c.want
		bars, skipped := matching()
		bars[1].AdjClose = decimal.RequireFromString(c.got)
		diffs := CompareBars(ref, bars, skipped)
		if c.ok && len(diffs) != 0 {
			t.Errorf("%s: want %s got %s: diffs = %+v, want none", c.name, c.want, c.got, diffs)
		}
		if !c.ok && (len(diffs) != 1 || diffs[0].Field != "adj_close" || diffs[0].Want != c.want || diffs[0].Got != c.got) {
			t.Errorf("%s: want %s got %s: diffs = %+v, want one adj_close diff carrying both values", c.name, c.want, c.got, diffs)
		}
	}
}

// The tolerance belongs to adj_close alone: a difference that small in any other field is still a diff.
func TestToleranceDoesNotApplyToOtherFields(t *testing.T) {
	for _, name := range []string{"open", "high", "low", "close"} {
		bars, skipped := matching()
		field := map[string]*decimal.Decimal{"open": &bars[1].Open, "high": &bars[1].High, "low": &bars[1].Low, "close": &bars[1].Close}[name]
		*field = field.Add(decimal.RequireFromString("0.0001"))
		diffs := CompareBars(reference(), bars, skipped)
		if len(diffs) != 1 || diffs[0].Field != name {
			t.Errorf("%s off by 0.0001: diffs = %+v, want one for %s", name, diffs, name)
		}
	}
}

func TestCompareEarnings(t *testing.T) {
	text := func(s string) *string { return &s }
	date := func(s string) *time.Time { d := day(s); return &d }
	ref := EarningsRef{Today: "2026-12-06", Items: map[string]*string{
		"AAPL": text("2027-01-29"), "MSFT": text("2027-01-28"), "KO": nil, "ARM": nil, "AVGO": text("2026-12-10"),
		"META": text("2027-01-28"),
	}}
	got := map[string]*time.Time{
		"AAPL": date("2027-01-29"), "MSFT": date("2027-01-29"), "KO": nil, "ARM": date("2027-02-04"), "AVGO": nil,
	}
	var lines []string
	for _, d := range CompareEarnings(ref, got) {
		lines = append(lines, d.Ticker+" "+d.Want+" "+d.Got)
	}
	want := []string{"ARM 没有 2027-02-04", "AVGO 2026-12-10 没有", "META 2027-01-28 未取到", "MSFT 2027-01-28 2027-01-29"}
	if fmt.Sprint(lines) != fmt.Sprint(want) {
		t.Errorf("diffs = %q, want %q", lines, want)
	}
}

func headline(url string) yahoo.NewsItem {
	return yahoo.NewsItem{Title: "title of " + url, URL: url, PublishedAt: time.Unix(1733400000, 0).UTC()}
}

func rows(urls ...string) []NewsRow {
	out := make([]NewsRow, 0, len(urls))
	for _, url := range urls {
		out = append(out, NewsRow{Title: "title of " + url, URL: url})
	}
	return out
}

func TestCheckNews(t *testing.T) {
	ref := NewsRef{NewsCount: 20, Items: map[string][]NewsRow{
		"AAPL": rows("a", "b", "c", "d", "e"), "MSFT": rows("a", "b", "c", "d", "e"), "GOOGL": nil,
		"KO": rows("a"), "ARM": rows("a"), "META": rows("a"), "TSLA": rows("a"),
	}}
	untitled, unlinked, undated := headline("x"), headline("x"), headline("x")
	untitled.Title, unlinked.URL, undated.PublishedAt = "", "", time.Time{}
	got := map[string][]yahoo.NewsItem{
		"AAPL":  {headline("a"), headline("x"), headline("y")}, // 3 of 5: half or more
		"MSFT":  {headline("a"), headline("b")},                // 2 of 5: too few
		"GOOGL": {},                                            // nothing to compare with
		"KO":    {untitled}, "ARM": {unlinked}, "META": {undated},
		// TSLA was not fetched at all
	}
	fails, notes := CheckNews(ref, got)
	var failed []string
	for _, d := range fails {
		failed = append(failed, d.Ticker+" "+d.Field)
	}
	want := []string{"ARM url", "KO title", "META published_at", "MSFT count", "TSLA fetch"}
	if fmt.Sprint(failed) != fmt.Sprint(want) {
		t.Errorf("fails = %q, want %q", failed, want)
	}
	if len(notes) != len(ref.Items) {
		t.Fatalf("notes = %+v", notes)
	}
	byTicker := map[string]NewsOverlap{}
	for _, n := range notes {
		byTicker[n.Ticker] = n
	}
	if n := byTicker["AAPL"]; n.Reference != 5 || n.Got != 3 || n.Shared != 1 || len(n.ReferenceTitles)+len(n.GotTitles) != 0 {
		t.Errorf("AAPL = %+v", n)
	}
	// No shared link is recorded with both sides' titles, but it is not a failure.
	if n := byTicker["KO"]; n.Shared != 0 || fmt.Sprint(n.ReferenceTitles) != "[title of a]" || len(n.GotTitles) != 1 {
		t.Errorf("KO = %+v", n)
	}
}

func TestCommittedReferenceLoads(t *testing.T) {
	for _, ticker := range BarTickers {
		ref, err := LoadBars(BarsPath(contractsDir, ticker))
		if err != nil {
			t.Fatal(err)
		}
		if ref.Ticker != ticker || len(ref.Bars) < 500 || ref.Start != "2016-01-01" {
			t.Errorf("%s: %s %d bars from %s", ticker, ref.Ticker, len(ref.Bars), ref.Start)
		}
	}
	splits := map[string]string{"NVDA 2024-06-10": "10.000000", "AAPL 2020-08-31": "4.000000"}
	for key, want := range splits {
		ticker, date, _ := strings.Cut(key, " ")
		ref, err := LoadBars(BarsPath(contractsDir, ticker))
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		for _, row := range ref.Bars {
			if row.Date == date {
				got = row.SplitFactor
			}
		}
		if got != want {
			t.Errorf("%s split factor = %q, want %s", key, got, want)
		}
	}
	earnings, err := LoadEarnings(filepath.Join(contractsDir, "earnings.json"))
	if err != nil || len(earnings.Items) != len(Tickers) {
		t.Fatalf("earnings: %v %v", earnings.Items, err)
	}
	headlines, err := LoadNews(filepath.Join(contractsDir, "news.json"))
	if err != nil || len(headlines.Items) != len(Tickers) || headlines.NewsCount != 20 {
		t.Fatalf("news: %d %v", len(headlines.Items), err)
	}
}

func write(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// smallReference writes a complete reference directory in which every ticker has the two bars of reference().
func smallReference(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, ticker := range BarTickers {
		ref := reference()
		ref.Ticker = ticker
		write(t, BarsPath(dir, ticker), ref)
	}
	next := "2027-01-28"
	earnings := EarningsRef{Today: "2026-12-06", Items: map[string]*string{}}
	headlines := NewsRef{NewsCount: 20, Items: map[string][]NewsRow{}}
	for _, ticker := range Tickers {
		earnings.Items[ticker] = &next
		headlines.Items[ticker] = rows("https://example.invalid/" + ticker)
	}
	write(t, filepath.Join(dir, "earnings.json"), earnings)
	write(t, filepath.Join(dir, "news.json"), headlines)
	return dir
}

func TestLoadRefusesAnIncompleteReference(t *testing.T) {
	dir := smallReference(t)
	empty := reference()
	empty.Bars = nil
	write(t, BarsPath(dir, "KO"), empty)
	if _, err := LoadBars(BarsPath(dir, "KO")); err == nil {
		t.Error("a reference without bars was accepted")
	}
	write(t, filepath.Join(dir, "earnings.json"), EarningsRef{Today: "2026-12-06", Items: map[string]*string{"AAPL": nil}})
	if _, err := LoadEarnings(filepath.Join(dir, "earnings.json")); err == nil {
		t.Error("an earnings reference that lacks tickers was accepted")
	}
	write(t, filepath.Join(dir, "news.json"), NewsRef{NewsCount: 20, Items: map[string][]NewsRow{"AAPL": nil}})
	if _, err := LoadNews(filepath.Join(dir, "news.json")); err == nil {
		t.Error("a news reference that lacks tickers was accepted")
	}
}

// fakeYahoo answers like smallReference until a test breaks it.
type fakeYahoo struct {
	volume      int64
	invalidKind error
	oneYearErr  map[string]error
}

func (f *fakeYahoo) DailyBars(_ context.Context, ticker string, start, end time.Time) ([]yahoo.Bar, []time.Time, error) {
	switch {
	case ticker == invalidSymbol:
		return nil, nil, fmt.Errorf("daily bars: %w", f.invalidKind)
	case start.Equal(emptyStart):
		return nil, nil, fmt.Errorf("daily bars: %w", yahoo.ErrEmpty)
	case !start.Equal(day("2024-06-07")): // the one-year requests of the concurrency measurement
		if err := f.oneYearErr[ticker]; err != nil {
			return nil, nil, err
		}
	}
	bars, skipped := matching()
	bars[0].Volume += f.volume
	return bars, skipped, nil
}

func (f *fakeYahoo) NextEarnings(context.Context, string, time.Time) (*time.Time, error) {
	d := day("2027-01-28")
	return &d, nil
}

func (f *fakeYahoo) News(_ context.Context, ticker string, count int) ([]yahoo.NewsItem, error) {
	if count != 20 {
		return nil, errors.New("not the count of the reference")
	}
	return []yahoo.NewsItem{headline("https://example.invalid/" + ticker)}, nil
}

func TestRunPassesWhenEverythingMatches(t *testing.T) {
	fake := &fakeYahoo{invalidKind: yahoo.ErrEmpty, oneYearErr: map[string]error{"KO": fmt.Errorf("x: %w", yahoo.ErrRateLimited)}}
	report, err := Run(context.Background(), fake, smallReference(t), time.Date(2026, 12, 6, 3, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if failures := report.Failures(); len(failures) != 0 {
		t.Fatalf("failures = %v", failures)
	}
	if c := report.Concurrent; c.Workers != 4 || c.Tickers != 10 || c.Succeeded != 9 || c.RateLimited != 1 || len(c.Errors) != 1 {
		t.Errorf("concurrent = %+v", c)
	}
	text := RenderMarkdown(report)
	for _, want := range []string{"结论：通过", "日线口径：adj_close 相对容差 5e-6（含），其余字段逐位相等", "| NVDA | 2 | 2 | 1 | 1 | 0 |", "| AAPL | 2027-01-28 | 2027-01-28 |", "429 次数：1", "ZZZZNOTREAL", "ErrEmpty"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
}

func TestRunFailsOnADifference(t *testing.T) {
	report, err := Run(context.Background(), &fakeYahoo{volume: 1, invalidKind: yahoo.ErrNetwork}, smallReference(t), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(report.Failures()); got != "[日线 异常]" {
		t.Errorf("failures = %s", got)
	}
	text := RenderMarkdown(report)
	for _, want := range []string{"结论：未通过（日线、异常）", "| NVDA | 2024-06-07 | volume | 100 | 101 |", "ErrNetwork"} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
}

func TestSummarizeCountsByFieldAndMeasuresTheGap(t *testing.T) {
	got := Summarize([]Diff{
		{Field: "adj_close", Want: "10.000000", Got: "10.000002"},
		{Field: "adj_close", Want: "100.000000", Got: "99.999990"},
		{Field: "volume", Want: "100", Got: "101"},
		{Field: "day", Want: "有", Got: "没有"},
	})
	want := []FieldSummary{
		{Field: "adj_close", Count: 2, MaxAbsolute: "0.000010", MaxRelative: "2.0e-07"},
		{Field: "day", Count: 1},
		{Field: "volume", Count: 1, MaxAbsolute: "1.000000", MaxRelative: "1.0e-02"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("summary = %+v", got)
	}
}

// The report only lists the first differences of a stock; the CSV has every one of them.
func TestDiffsCSVListsEveryDifference(t *testing.T) {
	var diffs []Diff
	for i := range 30 {
		diffs = append(diffs, Diff{Ticker: "KO", Date: fmt.Sprintf("2016-02-%02d", i), Field: "adj_close", Want: "1", Got: "2"})
	}
	report := Report{
		Bars:      []BarsResult{{Ticker: "KO", Diffs: diffs}},
		Earnings:  []EarningsRow{{Ticker: "ARM", Want: "2027-02-04", Got: "没有"}, {Ticker: "KO", Want: "没有", Got: "没有"}},
		NewsFails: []Diff{{Ticker: "META", Date: "x", Field: "count", Want: "at least 10", Got: "1"}},
	}
	var out strings.Builder
	if err := WriteDiffsCSV(&out, report); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 33 || lines[0] != "section,ticker,date,field,python,go" || lines[30] != "bars,KO,2016-02-29,adj_close,1,2" ||
		lines[31] != "earnings,ARM,,next_earnings,2027-02-04,没有" || lines[32] != "news,META,x,count,at least 10,1" {
		t.Errorf("%d lines:\n%s", len(lines), out.String())
	}
	text := RenderMarkdown(report)
	if !strings.Contains(text, "按字段：adj_close 30 处（最大绝对差 1.000000，最大相对差 1.0e+00）") ||
		strings.Contains(text, "2016-02-29") {
		t.Errorf("report:\n%s", text)
	}
}
