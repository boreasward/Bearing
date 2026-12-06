package yahoo

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net"
	"testing"
	"time"

	"github.com/wnjoon/go-yfinance/pkg/client"
	"github.com/wnjoon/go-yfinance/pkg/models"
)

// fakeSource stands in for go-yfinance so that these tests never touch the network.
type fakeSource struct {
	bars     []models.Bar
	calendar *models.Calendar
	news     []models.SearchNews
	err      error

	symbols []string
	history []models.HistoryParams
	search  []models.SearchParams
}

func (f *fakeSource) History(symbol string, p models.HistoryParams) ([]models.Bar, error) {
	f.symbols, f.history = append(f.symbols, symbol), append(f.history, p)
	return f.bars, f.err
}

func (f *fakeSource) Calendar(symbol string) (*models.Calendar, error) {
	f.symbols = append(f.symbols, symbol)
	return f.calendar, f.err
}

func (f *fakeSource) SearchNews(p models.SearchParams) ([]models.SearchNews, error) {
	f.search = append(f.search, p)
	return f.news, f.err
}

func day(text string) time.Time {
	d, err := time.Parse("2006-01-02", text)
	if err != nil {
		panic(err)
	}
	return d
}

// yahooBar is a complete daily bar stamped, as Yahoo stamps it, at the 09:30 New York open.
func yahooBar(date string, price float64) models.Bar {
	return models.Bar{
		Date: day(date).Add(13*time.Hour + 30*time.Minute), Open: price, High: price, Low: price, Close: price,
		AdjClose: price, Volume: 1000,
	}
}

func dailyBars(t *testing.T, source *fakeSource) ([]Bar, []time.Time) {
	t.Helper()
	bars, skipped, err := (&Client{source: source}).DailyBars(context.Background(), "nvda", day("2024-06-03"), day("2024-06-07"))
	if err != nil {
		t.Fatalf("DailyBars: %v", err)
	}
	return bars, skipped
}

func TestDailyBarsRoundsLikePython(t *testing.T) {
	bars, _ := dailyBars(t, &fakeSource{bars: []models.Bar{
		yahooBar("2024-06-03", 123.4567894), yahooBar("2024-06-04", 123.4567895), yahooBar("2024-06-05", 123.4567885),
	}})
	want := []string{"123.456789", "123.456790", "123.456788"}
	if len(bars) != len(want) {
		t.Fatalf("got %d bars, want %d", len(bars), len(want))
	}
	for i, bar := range bars {
		for name, got := range map[string]string{
			"open": bar.Open.StringFixed(6), "high": bar.High.StringFixed(6), "low": bar.Low.StringFixed(6),
			"close": bar.Close.StringFixed(6), "adj_close": bar.AdjClose.StringFixed(6),
		} {
			if got != want[i] {
				t.Errorf("bar %d %s = %s, want %s", i, name, got, want[i])
			}
		}
		if bar.Volume != 1000 {
			t.Errorf("bar %d volume = %d", i, bar.Volume)
		}
	}
}

func TestDailyBarsEndIsInclusive(t *testing.T) {
	source := &fakeSource{bars: []models.Bar{yahooBar("2024-06-07", 10)}}
	dailyBars(t, source)
	if len(source.history) != 1 || source.symbols[0] != "NVDA" {
		t.Fatalf("calls = %v %v", source.symbols, source.history)
	}
	p := source.history[0]
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2024, 6, 3, 0, 0, 0, 0, ny); p.Start == nil || !p.Start.Equal(want) {
		t.Errorf("start = %v, want %v", p.Start, want)
	}
	if want := time.Date(2024, 6, 8, 0, 0, 0, 0, ny); p.End == nil || !p.End.Equal(want) {
		t.Errorf("end = %v, want %v", p.End, want)
	}
	if p.Interval != "1d" || p.AutoAdjust || !p.Actions || p.Repair || p.KeepNA || p.Period != "" {
		t.Errorf("params = %+v", p)
	}
}

func TestDailyBarsUsesTheNewYorkTradingDay(t *testing.T) {
	late := yahooBar("2024-06-03", 10)
	late.Date = time.Date(2024, 6, 4, 1, 0, 0, 0, time.UTC) // 21:00 on June 3rd in New York
	bars, _ := dailyBars(t, &fakeSource{bars: []models.Bar{late}})
	if len(bars) != 1 || !bars[0].Date.Equal(day("2024-06-03")) || bars[0].Date.Location() != time.UTC {
		t.Fatalf("bars = %+v, want one dated 2024-06-03 00:00 UTC", bars)
	}
}

func TestDailyBarsSplitFactor(t *testing.T) {
	split := yahooBar("2024-06-04", 12)
	split.Splits = 10
	bars, _ := dailyBars(t, &fakeSource{bars: []models.Bar{yahooBar("2024-06-03", 10), split, yahooBar("2024-06-05", 11)}})
	want := []string{"1.000000", "10.000000", "1.000000"}
	if len(bars) != len(want) {
		t.Fatalf("got %d bars", len(bars))
	}
	for i, bar := range bars {
		if got := bar.SplitFactor.StringFixed(6); got != want[i] {
			t.Errorf("bar %d split factor = %s, want %s", i, got, want[i])
		}
	}
}

func TestDailyBarsSkipsIncompleteRows(t *testing.T) {
	noClose := yahooBar("2024-06-04", 10)
	noClose.Close = 0 // go-yfinance reports a null price as 0
	noAdj := yahooBar("2024-06-05", 10)
	noAdj.AdjClose = 0
	tiny := yahooBar("2024-06-06", 10)
	tiny.Low = 0.0000001 // rounds to 0, which Python skips too
	nan := yahooBar("2024-06-07", 10)
	nan.High = math.NaN()
	idle := yahooBar("2024-06-10", 10)
	idle.Volume = 0 // a real zero volume is kept
	bars, skipped := dailyBars(t, &fakeSource{bars: []models.Bar{yahooBar("2024-06-03", 10), noClose, noAdj, tiny, nan, idle}})
	if len(bars) != 2 || !bars[0].Date.Equal(day("2024-06-03")) || !bars[1].Date.Equal(day("2024-06-10")) {
		t.Fatalf("bars = %+v", bars)
	}
	var got []string
	for _, d := range skipped {
		got = append(got, d.Format("2006-01-02"))
	}
	if want := "[2024-06-04 2024-06-05 2024-06-06 2024-06-07]"; fmt.Sprint(got) != want {
		t.Errorf("skipped = %v, want %s", got, want)
	}
}

func TestErrorMapping(t *testing.T) {
	wrapped := func(err error) error { return fmt.Errorf("failed to fetch history: %w", err) }
	cases := []struct {
		name string
		err  error
		want error
	}{
		{"rate limit", wrapped(client.WrapRateLimitError()), ErrRateLimited},
		{"no data", wrapped(client.WrapNoDataError("X")), ErrEmpty},
		{"invalid symbol", wrapped(client.WrapInvalidSymbolError("X")), ErrEmpty},
		{"not found", wrapped(client.WrapNotFoundError("X")), ErrEmpty},
		{"chart says not found", client.NewChartAPIError("X", "Not Found", "No data found, symbol may be delisted"), ErrEmpty},
		{"timeout", wrapped(client.WrapTimeoutError(errors.New("slow"))), ErrNetwork},
		{"network", wrapped(client.WrapNetworkError(errors.New("down"))), ErrNetwork},
		{"dial", wrapped(&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("refused")}), ErrNetwork},
		{"transport failure inside an HTTP error", wrapped(client.HTTPStatusToError(421, "Request returned a Syscall Error: lookup failed")), ErrNetwork},
		{"anything else", errors.New("no quote data in response"), nil},
	}
	for _, c := range cases {
		source := &fakeSource{err: c.err}
		yahoo := &Client{source: source}
		_, _, barsErr := yahoo.DailyBars(context.Background(), "X", day("2024-06-03"), day("2024-06-07"))
		_, earningsErr := yahoo.NextEarnings(context.Background(), "X", day("2024-06-03"))
		_, newsErr := yahoo.News(context.Background(), "X", 20)
		for call, got := range map[string]error{"DailyBars": barsErr, "NextEarnings": earningsErr, "News": newsErr} {
			if got == nil {
				t.Errorf("%s: %s returned no error", c.name, call)
				continue
			}
			for _, kind := range []error{ErrEmpty, ErrRateLimited, ErrNetwork} {
				if errors.Is(got, kind) != (kind == c.want) {
					t.Errorf("%s: %s: errors.Is(%v, %v) = %t", c.name, call, got, kind, errors.Is(got, kind))
				}
			}
		}
	}
}

func TestDailyBarsEmptyAnswerIsErrEmpty(t *testing.T) {
	_, _, err := (&Client{source: &fakeSource{}}).DailyBars(context.Background(), "X", day("2024-06-08"), day("2024-06-09"))
	if !errors.Is(err, ErrEmpty) {
		t.Fatalf("err = %v, want ErrEmpty", err)
	}
}

func TestCancelledContextSendsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	source := &fakeSource{}
	yahoo := &Client{source: source}
	_, _, barsErr := yahoo.DailyBars(ctx, "X", day("2024-06-03"), day("2024-06-07"))
	_, earningsErr := yahoo.NextEarnings(ctx, "X", day("2024-06-03"))
	_, newsErr := yahoo.News(ctx, "X", 20)
	for _, err := range []error{barsErr, earningsErr, newsErr} {
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
	}
	if len(source.symbols)+len(source.search) != 0 {
		t.Errorf("requests were sent: %v %v", source.symbols, source.search)
	}
}

func TestNextEarningsPicksEarliestNotPast(t *testing.T) {
	// go-yfinance hands the timestamps over in the machine's time zone, as Python's fromtimestamp does.
	at := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 16, 0, 0, 0, time.Local) }
	next := func(today string, dates ...time.Time) *time.Time {
		t.Helper()
		got, err := (&Client{source: &fakeSource{calendar: &models.Calendar{EarningsDate: dates}}}).
			NextEarnings(context.Background(), "AAPL", day(today))
		if err != nil {
			t.Fatalf("NextEarnings: %v", err)
		}
		return got
	}
	all := []time.Time{at(2027, 1, 30), at(2026, 11, 1), at(2027, 1, 28)}
	if got := next("2026-12-05", all...); got == nil || !got.Equal(day("2027-01-28")) {
		t.Errorf("next = %v, want 2027-01-28", got)
	}
	if got := next("2027-01-28", all...); got == nil || !got.Equal(day("2027-01-28")) {
		t.Errorf("a date equal to today counts: got %v", got)
	}
	if got := next("2027-02-01", all...); got != nil {
		t.Errorf("all past: got %v, want nil", got)
	}
	if got := next("2026-12-05"); got != nil {
		t.Errorf("no dates: got %v, want nil", got)
	}
}

func TestNewsFiltersLikePython(t *testing.T) {
	item := func(title, link string, related []string) models.SearchNews {
		return models.SearchNews{Title: title, Link: link, Publisher: "Wire", PublishTime: 1733400000, RelatedTickers: related}
	}
	undated := item("Undated", "http://example.invalid/undated", nil)
	undated.PublishTime = 0
	source := &fakeSource{news: []models.SearchNews{
		item("  Kept  ", "https://example.invalid/a", []string{"MSFT", "AAPL"}),
		item("Other company", "https://example.invalid/b", []string{"MSFT"}),
		item("Empty list", "https://example.invalid/c", []string{}),
		item("   ", "https://example.invalid/d", []string{"AAPL"}),
		item("No scheme", "example.invalid/e", []string{"AAPL"}),
		item("No link", "", []string{"AAPL"}),
		undated, // no relatedTickers at all: kept
	}}
	got, err := (&Client{source: source}).News(context.Background(), "aapl", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(source.search) != 1 {
		t.Fatalf("searches = %v", source.search)
	}
	want := models.SearchParams{Query: "AAPL", NewsCount: 20, MaxResults: 0, EnableFuzzyQuery: false}
	if source.search[0] != want {
		t.Errorf("search params = %+v, want %+v", source.search[0], want)
	}
	if len(got) != 2 {
		t.Fatalf("news = %+v", got)
	}
	first := got[0]
	if first.Title != "Kept" || first.URL != "https://example.invalid/a" || first.Publisher != "Wire" ||
		!first.PublishedAt.Equal(time.Unix(1733400000, 0)) || first.PublishedAt.Location() != time.UTC ||
		fmt.Sprint(first.RelatedTickers) != "[MSFT AAPL]" {
		t.Errorf("first = %+v", first)
	}
	if got[1].Title != "Undated" || !got[1].PublishedAt.IsZero() {
		t.Errorf("second = %+v", got[1])
	}
}

func TestProxyComesFromOptionsThenEnvironment(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "")
	t.Setenv("https_proxy", "")
	if got := proxyURL(Options{}); got != "" {
		t.Errorf("no proxy: %q", got)
	}
	t.Setenv("https_proxy", "http://127.0.0.1:2")
	if got := proxyURL(Options{}); got != "http://127.0.0.1:2" {
		t.Errorf("lower case: %q", got)
	}
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	if got := proxyURL(Options{}); got != "http://127.0.0.1:1" {
		t.Errorf("upper case: %q", got)
	}
	if got := proxyURL(Options{Proxy: "http://127.0.0.1:3"}); got != "http://127.0.0.1:3" {
		t.Errorf("explicit: %q", got)
	}
}

// The only test that runs the real go-yfinance path. Its proxy is a closed port on this machine, so nothing leaves
// it: every call has to fail, and be told apart as a network failure rather than as bad or missing data.
func TestUnreachableProxyIsNetworkError(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	yahoo, err := New(Options{Proxy: "http://" + address, TimeoutSeconds: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer yahoo.Close()
	ctx := context.Background()
	_, _, barsErr := yahoo.DailyBars(ctx, "AAPL", day("2024-06-03"), day("2024-06-07"))
	_, earningsErr := yahoo.NextEarnings(ctx, "AAPL", day("2024-06-03"))
	_, newsErr := yahoo.News(ctx, "AAPL", 20)
	for call, got := range map[string]error{"DailyBars": barsErr, "NextEarnings": earningsErr, "News": newsErr} {
		if !errors.Is(got, ErrNetwork) || errors.Is(got, ErrEmpty) {
			t.Errorf("%s: %v, want ErrNetwork", call, got)
		}
	}
}

// go-yfinance loses the status of some failures (a search answered with 429 only fails to parse), so an error of no
// known kind is explained by one more request.
func TestUnknownFailureIsExplainedByAProbe(t *testing.T) {
	original := errors.New("failed to parse search response: invalid character 'T'")
	response := func(status int, body string) *client.Response {
		return &client.Response{StatusCode: status, Body: body}
	}
	cases := []struct {
		name     string
		response *client.Response
		err      error
		want     error
	}{
		{"probe fails", nil, errors.New("closed"), ErrNetwork},
		{"probe cannot connect", response(401, "Request returned a Syscall Error: refused"), nil, ErrNetwork},
		{"probe without a status", response(0, ""), nil, ErrNetwork},
		{"probe is rate limited", response(429, "Too Many Requests"), nil, ErrRateLimited},
		{"yahoo answers", response(200, "crumb"), nil, nil},
		{"yahoo refuses the probe", response(401, `{"finance":{}}`), nil, nil},
	}
	for _, c := range cases {
		got := fail("news of X", withProbe(original, c.response, c.err))
		if !errors.Is(got, original) {
			t.Errorf("%s: the original error is lost: %v", c.name, got)
		}
		for _, kind := range []error{ErrEmpty, ErrRateLimited, ErrNetwork} {
			if errors.Is(got, kind) != (kind == c.want) {
				t.Errorf("%s: errors.Is(%v, %v) = %t", c.name, got, kind, errors.Is(got, kind))
			}
		}
	}
}
