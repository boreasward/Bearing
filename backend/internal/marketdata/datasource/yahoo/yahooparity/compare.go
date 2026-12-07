// Package yahooparity compares what the Go client gets from Yahoo with the reference exported from the Python
// production path (contracts/yahoo/). It is the gate of go-yfinance: there is deliberately no tolerance and no way
// to leave out a ticker, a day or a field.
package yahooparity

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
)

var (
	// BarTickers are the stocks whose whole daily history is compared.
	BarTickers = []string{"NVDA", "AAPL", "KO", "ARM"}
	// Tickers are the stocks whose earnings date and headlines are compared.
	Tickers = []string{"AAPL", "MSFT", "NVDA", "AMZN", "GOOGL", "META", "TSLA", "AVGO", "KO", "ARM"}
)

const (
	none       = "没有"
	notFetched = "未取到"
)

// BarsRef is contracts/yahoo/bars_<ticker>.json.
type BarsRef struct {
	Ticker      string   `json:"ticker"`
	Start       string   `json:"start"`
	End         string   `json:"end"`
	LastSession string   `json:"last_session"`
	ExportedAt  string   `json:"exported_at"`
	Skipped     []string `json:"skipped"`
	Bars        []BarRow `json:"bars"`
}

// BarRow is one day of BarsRef; prices and the split factor are 6-place decimal text.
type BarRow struct {
	Date        string `json:"date"`
	Open        string `json:"open"`
	High        string `json:"high"`
	Low         string `json:"low"`
	Close       string `json:"close"`
	AdjClose    string `json:"adj_close"`
	Volume      int64  `json:"volume"`
	SplitFactor string `json:"split_factor"`
}

// EarningsRef is contracts/yahoo/earnings.json.
type EarningsRef struct {
	Today      string             `json:"today"`
	ExportedAt string             `json:"exported_at"`
	Items      map[string]*string `json:"items"`
}

// NewsRef is contracts/yahoo/news.json.
type NewsRef struct {
	ExportedAt string               `json:"exported_at"`
	NewsCount  int                  `json:"news_count"`
	Items      map[string][]NewsRow `json:"items"`
}

// NewsRow is one headline of NewsRef.
type NewsRow struct {
	Title       string  `json:"title"`
	URL         string  `json:"url"`
	Publisher   *string `json:"publisher"`
	PublishedAt *string `json:"published_at"`
}

// BarsPath is where the bars reference of a ticker lives under dir.
func BarsPath(dir, ticker string) string { return filepath.Join(dir, "bars_"+ticker+".json") }

func load(path string, into any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// LoadBars reads one bars reference; one without bars would make any comparison pass and is refused.
func LoadBars(path string) (BarsRef, error) {
	var ref BarsRef
	if err := load(path, &ref); err != nil {
		return ref, err
	}
	if ref.Ticker == "" || ref.Start == "" || ref.End == "" || len(ref.Bars) == 0 {
		return ref, fmt.Errorf("%s: not a bars reference (ticker, start, end and bars are required)", path)
	}
	return ref, nil
}

func covers[V any](path string, items map[string]V) error {
	for _, ticker := range Tickers {
		if _, ok := items[ticker]; !ok {
			return fmt.Errorf("%s: the reference lacks %s", path, ticker)
		}
	}
	return nil
}

// LoadEarnings reads the earnings reference, which has to cover every ticker of Tickers.
func LoadEarnings(path string) (EarningsRef, error) {
	var ref EarningsRef
	if err := load(path, &ref); err != nil {
		return ref, err
	}
	return ref, covers(path, ref.Items)
}

// LoadNews reads the news reference, which has to cover every ticker of Tickers.
func LoadNews(path string) (NewsRef, error) {
	var ref NewsRef
	if err := load(path, &ref); err != nil {
		return ref, err
	}
	if ref.NewsCount <= 0 {
		return ref, fmt.Errorf("%s: news_count is missing", path)
	}
	return ref, covers(path, ref.Items)
}

// Diff is one disagreement: Want is the reference, Got is what Go fetched.
type Diff struct {
	Ticker, Date, Field, Want, Got string
}

// exact writes a value with 6 places, or with all of its places when it has more: nothing is rounded away.
func exact(value decimal.Decimal) string {
	if value.Equal(value.Truncate(6)) {
		return value.StringFixed(6)
	}
	return value.String()
}

func fields(row BarRow) [][2]string {
	return [][2]string{
		{"open", row.Open}, {"high", row.High}, {"low", row.Low}, {"close", row.Close}, {"adj_close", row.AdjClose},
		{"volume", strconv.FormatInt(row.Volume, 10)}, {"split_factor", row.SplitFactor},
	}
}

func rowOf(bar yahoo.Bar) BarRow {
	return BarRow{
		Date: bar.Date.Format(time.DateOnly), Open: exact(bar.Open), High: exact(bar.High), Low: exact(bar.Low),
		Close: exact(bar.Close), AdjClose: exact(bar.AdjClose), Volume: bar.Volume, SplitFactor: exact(bar.SplitFactor),
	}
}

// AdjCloseTolerance is the largest relative difference (|got-want| / |want|, inclusive) accepted for adj_close, and
// for no other field. Yahoo returns a slightly different adjusted close on every request for the same range
// (float32-sized jitter, up to about 1.6e-6 here, also between two runs of the Python chain), so exact equality
// cannot hold; 5e-6 leaves a margin of three over what was measured. See docs/operations/go-yfinance-parity.md.
const AdjCloseTolerance = "0.000005"

var adjCloseTolerance = decimal.RequireFromString(AdjCloseTolerance)

// tolerancePretty is AdjCloseTolerance as the report prints it; a test keeps the two in step.
const tolerancePretty = "5e-6"

// adjCloseWithin reports whether got is within AdjCloseTolerance of want. Text that is not a number never is,
// unless the two texts are identical.
func adjCloseWithin(want, got string) bool {
	if want == got {
		return true
	}
	w, werr := decimal.NewFromString(want)
	g, gerr := decimal.NewFromString(got)
	if werr != nil || gerr != nil {
		return false
	}
	return g.Sub(w).Abs().LessThanOrEqual(w.Abs().Mul(adjCloseTolerance))
}

// CompareBars compares every field of every day (all exactly, except adj_close within AdjCloseTolerance), then the
// sets of trading days and of skipped days.
func CompareBars(ref BarsRef, got []yahoo.Bar, skipped []time.Time) []Diff {
	var diffs []Diff
	add := func(date, field, want, have string) {
		diffs = append(diffs, Diff{Ticker: ref.Ticker, Date: date, Field: field, Want: want, Got: have})
	}
	days := map[string]BarRow{}
	for _, bar := range got {
		row := rowOf(bar)
		if _, twice := days[row.Date]; twice {
			add(row.Date, "day", "一次", "重复")
		}
		days[row.Date] = row
	}
	for _, want := range ref.Bars {
		have, ok := days[want.Date]
		if !ok {
			add(want.Date, "day", "有", none)
			continue
		}
		delete(days, want.Date)
		haveFields := fields(have)
		for i, field := range fields(want) {
			same := field[1] == haveFields[i][1]
			if field[0] == "adj_close" {
				same = adjCloseWithin(field[1], haveFields[i][1])
			}
			if !same {
				add(want.Date, field[0], field[1], haveFields[i][1])
			}
		}
	}
	for date := range days {
		add(date, "day", none, "有")
	}
	missing := map[string]bool{}
	for _, date := range ref.Skipped {
		missing[date] = true
	}
	for _, moment := range skipped {
		date := moment.Format(time.DateOnly)
		if !missing[date] {
			add(date, "skipped", "未跳过", "跳过")
			continue
		}
		delete(missing, date)
	}
	for date := range missing {
		add(date, "skipped", "跳过", "未跳过")
	}
	slices.SortStableFunc(diffs, func(a, b Diff) int { return cmp.Compare(a.Date, b.Date) })
	return diffs
}

func dateText(date *time.Time) string {
	if date == nil {
		return none
	}
	return date.Format(time.DateOnly)
}

func wantedDate(date *string) string {
	if date == nil {
		return none
	}
	return *date
}

// CompareEarnings compares the next earnings date of every ticker of the reference, including "there is none".
// A ticker absent from got was not fetched, which is a difference too.
func CompareEarnings(ref EarningsRef, got map[string]*time.Time) []Diff {
	var diffs []Diff
	for _, ticker := range slices.Sorted(maps.Keys(ref.Items)) {
		want, have := wantedDate(ref.Items[ticker]), notFetched
		if date, ok := got[ticker]; ok {
			have = dateText(date)
		}
		if want != have {
			diffs = append(diffs, Diff{Ticker: ticker, Date: ref.Today, Field: "next_earnings", Want: want, Got: have})
		}
	}
	return diffs
}

// NewsOverlap records how the headlines of one ticker relate to the reference. The titles are filled in only when
// the two sides share no link at all.
type NewsOverlap struct {
	Ticker                     string
	Reference, Got, Shared     int
	ReferenceTitles, GotTitles []string
}

// CheckNews judges the headlines: every ticker fetched, every item with a title, a link and a UTC time, and at
// least half as many items as the reference has. News moves with time, so links that differ are only recorded.
func CheckNews(ref NewsRef, got map[string][]yahoo.NewsItem) (fails []Diff, notes []NewsOverlap) {
	for _, ticker := range slices.Sorted(maps.Keys(ref.Items)) {
		wanted := ref.Items[ticker]
		items, fetched := got[ticker]
		fail := func(field, want, have string) {
			fails = append(fails, Diff{Ticker: ticker, Date: ref.ExportedAt, Field: field, Want: want, Got: have})
		}
		links := map[string]bool{}
		for _, row := range wanted {
			links[row.URL] = true
		}
		note := NewsOverlap{Ticker: ticker, Reference: len(wanted), Got: len(items)}
		for _, item := range items {
			if links[item.URL] {
				note.Shared++
			}
			switch {
			case item.Title == "":
				fail("title", "非空", "空："+item.URL)
			case item.URL == "":
				fail("url", "非空", "空："+item.Title)
			case item.PublishedAt.IsZero() || item.PublishedAt.Location() != time.UTC:
				fail("published_at", "UTC 时间", "缺失："+item.Title)
			}
		}
		switch {
		case !fetched:
			fail("fetch", "取到", notFetched)
		case len(items)*2 < len(wanted):
			fail("count", fmt.Sprintf("至少 %d 的一半", len(wanted)), strconv.Itoa(len(items)))
		}
		if note.Shared == 0 {
			for _, row := range wanted {
				note.ReferenceTitles = append(note.ReferenceTitles, row.Title)
			}
			for _, item := range items {
				note.GotTitles = append(note.GotTitles, item.Title)
			}
		}
		notes = append(notes, note)
	}
	return fails, notes
}

// AdjCloseWithin is the same rule for the comparison of collected rows (collectparity).
func AdjCloseWithin(want, got string) bool { return adjCloseWithin(want, got) }
