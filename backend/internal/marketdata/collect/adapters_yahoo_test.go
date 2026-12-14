package collect_test

// The bars, news, earnings and universe adapters. The cases under testdata/golden/adapters are the answers of the
// Python adapters to the same upstream data (scripts/contracts/export_adapter_cases.py).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func date(text string) time.Time {
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return d
}

func find(t *testing.T, sources collect.Datasources, family string) collect.Adapter {
	t.Helper()
	for _, a := range collect.Registry(sources) {
		if a.ID == family {
			return a
		}
	}
	t.Fatalf("no adapter %s", family)
	return collect.Adapter{}
}

type barText struct {
	Date        string `json:"date"`
	Open        string `json:"open"`
	High        string `json:"high"`
	Low         string `json:"low"`
	Close       string `json:"close"`
	AdjClose    string `json:"adj_close"`
	Volume      int64  `json:"volume"`
	SplitFactor string `json:"split_factor"`
}

func (b barText) yahoo() yahoo.Bar {
	d := decimal.RequireFromString
	return yahoo.Bar{Date: date(b.Date), Open: d(b.Open), High: d(b.High), Low: d(b.Low), Close: d(b.Close),
		AdjClose: d(b.AdjClose), Volume: b.Volume, SplitFactor: d(b.SplitFactor)}
}

type window struct {
	Start   string    `json:"start"`
	End     string    `json:"end"`
	Bars    []barText `json:"bars"`
	Skipped []string  `json:"skipped"`
}

type fakeBars struct {
	t       *testing.T
	windows []window
}

func (f fakeBars) DailyBars(_ context.Context, ticker string, start, end time.Time) ([]yahoo.Bar, []time.Time, error) {
	for _, w := range f.windows {
		if w.Start != start.Format(time.DateOnly) || w.End != end.Format(time.DateOnly) {
			continue
		}
		if len(w.Bars)+len(w.Skipped) == 0 {
			return nil, nil, fmt.Errorf("daily bars of %s: %w", ticker, yahoo.ErrEmpty)
		}
		var bars []yahoo.Bar
		for _, b := range w.Bars {
			bars = append(bars, b.yahoo())
		}
		var skipped []time.Time
		for _, s := range w.Skipped {
			skipped = append(skipped, date(s))
		}
		return bars, skipped, nil
	}
	f.t.Errorf("unexpected window %s..%s", start.Format(time.DateOnly), end.Format(time.DateOnly))
	return nil, nil, errors.New("unexpected window")
}

// storedFrom answers the bars adapter's reads from a list of stored bars.
func storedFrom(rows []barText) func(context.Context, string, time.Time, []time.Time) (collect.StoredBars, error) {
	return func(_ context.Context, _ string, start time.Time, fetched []time.Time) (collect.StoredBars, error) {
		var out collect.StoredBars
		sorted := slices.Clone(rows)
		slices.SortFunc(sorted, func(a, b barText) int { return strings.Compare(a.Date, b.Date) })
		for _, row := range sorted {
			bar := row.yahoo()
			if bar.Date.Before(start) {
				out.Before = append(out.Before, bar.Date)
			}
			if !bar.SplitFactor.Equal(decimal.New(1, 0)) {
				out.Splits = append(out.Splits, model.Split{Date: bar.Date, Factor: bar.SplitFactor})
			}
			if out.Anchor == nil && slices.ContainsFunc(fetched, bar.Date.Equal) {
				anchor := model.Bar(bar)
				out.Anchor = &anchor
			}
		}
		return out, nil
	}
}

func failureJSON(err error) map[string]any {
	kind, status := httpx.Classify(err)
	out := map[string]any{"error": err.Error(), "kind": kind, "status": nil}
	if status != 0 {
		out["status"] = status
	}
	return out
}

func TestBarsAdapterMatchesPython(t *testing.T) {
	for _, c := range golden.Cases(t, "adapters/bars", "") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Target  string    `json:"target"`
				Session string    `json:"session"`
				Start   string    `json:"start"`
				Answers []window  `json:"answers"`
				Stored  []barText `json:"stored"`
			}
			c.Decode(t, &in)
			a := find(t, collect.Datasources{Bars: fakeBars{t: t, windows: in.Answers}, StoredBars: storedFrom(in.Stored)},
				"bars")
			out, err := a.Sources[0].Fetch(context.Background(), collect.Request{Target: in.Target,
				Session: date(in.Session), Start: date(in.Start), End: date(in.Session), Now: now})
			if err != nil {
				c.Check(t, failureJSON(err))
				return
			}
			rows := out.Rows.(collect.BarRows)
			bars := []barText{}
			for _, r := range rows.Rows {
				six := func(d decimal.Decimal) string { return d.StringFixed(6) }
				bars = append(bars, barText{Date: r.Date.Format(time.DateOnly), Open: six(r.Open), High: six(r.High),
					Low: six(r.Low), Close: six(r.Close), AdjClose: six(r.AdjClose), Volume: r.Volume,
					SplitFactor: six(r.SplitFactor)})
			}
			skipped := []string{}
			for _, d := range rows.Skipped {
				skipped = append(skipped, d.Format(time.DateOnly))
			}
			c.Check(t, map[string]any{"bars": bars, "skipped": skipped})
		})
	}
}

func TestLegacyLastDayRepairAndMergedQuery(t *testing.T) {
	var starts []string
	ds := legacySources(t, nil, func(r *http.Request) (int, string) {
		starts = append(starts, r.URL.Query().Get("period1"))
		chart := legacyChart("NVDA", "EQUITY", true)
		if len(starts) == 1 {
			chart = strings.Replace(chart, `"close":[120,123]`, `"close":[120,null]`, 1)
		}
		return 200, chart
	}, func(*http.Request) (int, string) { t.Error("unexpected backup on last-day repair"); return 500, `{}` }, "")
	out, err := find(t, ds, "bars").Sources[0].Fetch(context.Background(), collect.Request{
		Target: "NVDA", Session: legacyMonday, Start: legacyFriday, End: legacyMonday, Now: legacyNow,
	})
	rows := out.Rows.(collect.BarRows)
	wantStart := fmt.Sprint(legacyMonday.AddDate(0, 0, -420).Add(4 * time.Hour).Unix())
	wantLastOnly := fmt.Sprint(legacyMonday.Add(4 * time.Hour).Unix())
	if err != nil || !slices.Equal(starts, []string{wantStart, wantLastOnly}) || len(rows.Attempts) != 2 ||
		len(rows.Rows) != 2 || len(rows.Skipped) != 0 || !rows.Rows[1].Date.Equal(legacyMonday) {
		t.Fatalf("query starts %v, rows %+v, err %v", starts, rows, err)
	}
}

func TestFilingNewsMatchesPython(t *testing.T) {
	c := golden.One(t, "adapters/news", "filing_news.eight_k_only")
	var in struct {
		Metas []struct {
			Ticker     string     `json:"ticker"`
			Form       string     `json:"form"`
			EdgarURL   string     `json:"edgar_url"`
			Items      []string   `json:"items"`
			AcceptedAt *time.Time `json:"accepted_at"`
		} `json:"metas"`
	}
	c.Decode(t, &in)
	var listings []collect.FilingListing
	for _, m := range in.Metas {
		listings = append(listings, collect.FilingListing{Ticker: m.Ticker, Form: m.Form, EdgarURL: m.EdgarURL,
			Items: m.Items, AcceptedAt: m.AcceptedAt})
	}
	got := []map[string]any{}
	for _, item := range collect.FilingNews(listings) {
		var published any
		if item.PublishedAt != nil {
			published = item.PublishedAt.UTC().Format("2006-01-02T15:04:05-07:00")
		}
		got = append(got, map[string]any{"source": item.Source, "title": item.Title, "url": item.URL,
			"publisher": item.Publisher, "published_at": published, "tickers": item.Tickers})
	}
	c.Check(t, got)
}

type fakeNews []yahoo.NewsItem

func (f fakeNews) News(context.Context, string, int) ([]yahoo.NewsItem, error) { return f, nil }

type fakeCalendar struct {
	answers []any // *time.Time or error, one per call
	calls   *int
}

func (f fakeCalendar) NextEarnings(context.Context, string, time.Time) (*time.Time, error) {
	answer := f.answers[min(*f.calls, len(f.answers)-1)]
	*f.calls++
	if err, failed := answer.(error); failed {
		return nil, err
	}
	found, _ := answer.(*time.Time)
	return found, nil
}

type fakeNasdaq struct {
	date *time.Time
	err  error
}

func (f fakeNasdaq) EarningsDate(context.Context, string, time.Time) (*time.Time, error) {
	return f.date, f.err
}

func TestEarningsSourcesAndFallback(t *testing.T) {
	when := date("2026-12-17")
	for _, c := range []struct {
		name    string
		primary []any
		backup  fakeNasdaq
		want    string // record, then the stored row
		reason  string
	}{
		{"known", []any{&when}, fakeNasdaq{}, "A true yfinance 1 - false:- known 2026-12-17", ""},
		{"none announced", []any{nil}, fakeNasdaq{}, "A true yfinance 1 - false:- unknown ", ""},
		{"retried inside", []any{fmt.Errorf("x: %w", yahoo.ErrNetwork), &when}, fakeNasdaq{},
			"A true yfinance 2 - false:- known 2026-12-17", ""},
		{"rate limited, backup knows", []any{fmt.Errorf("x: %w", yahoo.ErrRateLimited)}, fakeNasdaq{date: &when},
			"A true nasdaq 4 - true:HTTP 429 (3 attempts) known 2026-12-17", ""},
		{"both fail", []any{fmt.Errorf("x: %w", yahoo.ErrNetwork)}, fakeNasdaq{},
			"A false - 4 network true:network error: ConnectionError (3 attempts) ",
			"network error: ConnectionError (3 attempts)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			a := find(t, collect.Datasources{Calendar: fakeCalendar{answers: c.primary, calls: &calls}, Nasdaq: c.backup,
				Sleep: func(time.Duration) {}}, "earnings")
			var stored string
			a.Store = func(_ *gorm.DB, _, _ string, rows any, _ time.Time) (collect.Receipt, error) {
				row := rows.(model.Earnings)
				stored = row.Status + " "
				if row.Date != nil {
					stored += row.Date.Format(time.DateOnly)
				}
				return collect.Receipt{}, nil
			}
			tally := run(t, a, []string{"A"}, nil)
			if got := line(tally.RecordFor("A")) + " " + stored; got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
			if reason := tally.RecordFor("A").Reason; c.reason != "" && (reason == nil || *reason != c.reason) {
				t.Errorf("reason: %v", reason)
			}
		})
	}
}

// A message that is not one of the known kinds never carries the session's crumb.
func TestYahooMessagesDropTheCrumb(t *testing.T) {
	calls := 0
	a := find(t, collect.Datasources{Calendar: fakeCalendar{calls: &calls,
		answers: []any{errors.New(`Get "https://query2.finance.yahoo.com/x?crumb=s3cr3t&lang=en": nope`)}},
		Sleep: func(time.Duration) {}}, "earnings")
	_, err := a.Sources[0].Fetch(context.Background(), collect.Request{Target: "A", Session: session})
	if err == nil || strings.Contains(err.Error(), "s3cr3t") || !strings.Contains(err.Error(), "lang=en") {
		t.Errorf("err = %v", err)
	}
}

func TestAdapterSources(t *testing.T) {
	var got []string
	for _, a := range collect.Registry(collect.Datasources{}) {
		if !slices.Contains([]string{"bars", "news", "earnings", "universe"}, a.ID) {
			continue
		}
		var sources []string
		for _, s := range a.Sources {
			sources = append(sources, fmt.Sprintf("%s/%d", s.ID, len(s.Policy.Backoff)))
		}
		got = append(got, a.ID+":"+strings.Join(sources, ","))
	}
	want := "bars:yfinance/2 news:yfinance/2 earnings:yfinance/0,nasdaq/0 universe:file/0"
	if strings.Join(got, " ") != want {
		t.Errorf("sources: %v", got)
	}
}

// The four adapters against a disposable schema: what each store writes and reports.
func TestYahooAdaptersStore(t *testing.T) {
	conn := disposable(t)
	published := now.Add(-time.Hour)
	later := now.Add(time.Hour)
	when := date("2026-12-17")
	calls := 0
	deps := collect.NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	sources := collect.Datasources{
		Bars: fakeBars{t: t, windows: []window{{Start: session.AddDate(0, 0, -420).Format(time.DateOnly),
			End: "2026-12-04", Bars: []barText{{Date: "2026-12-04", Open: "10", High: "11", Low: "9", Close: "10",
				AdjClose: "10", Volume: 5, SplitFactor: "1"}}}}},
		StoredBars: collect.ReadStoredBars(deps.Transaction),
		News: fakeNews{{Title: "a", URL: "https://x/a", PublishedAt: published},
			{Title: "b", URL: "https://x/b", PublishedAt: later}, {Title: "c", URL: "https://x/c"}},
		Calendar: fakeCalendar{answers: []any{&when}, calls: &calls},
		Universe: func() (collect.UniverseRange, error) {
			return collect.UniverseRange{Name: "nasdaq100", AsOf: date("2026-10-22"), Tickers: []string{"A", "B"}}, nil
		},
	}
	record := func(family, target string, at time.Time) string {
		t.Helper()
		tally := run(t, find(t, sources, family), []string{target}, func(o *collect.RunOptions) {
			o.Deps, o.Now = deps, at
		})
		r := tally.RecordFor(target)
		encoded, err := json.Marshal([]any{r.OK, r.Rows, r.Latest, r.Reason})
		if err != nil {
			t.Fatal(err)
		}
		return string(encoded)
	}
	for _, c := range []struct{ family, target, want string }{
		{"bars", "AAPL", `[true,1,"2026-12-04",null]`},
		{"bars", "AAPL", `[true,0,"2026-12-04",null]`},
		// b was published after the cutoff and is not stored
		{"news", "AAPL", `[true,2,"2026-12-05T00:00:00+00:00",null]`},
		{"earnings", "AAPL", `[true,1,"2026-12-05T01:00:00+00:00",null]`},
		{"universe", "nasdaq100", `[true,0,"2026-10-22",null]`},
	} {
		if got := record(c.family, c.target, now); got != c.want {
			t.Errorf("%s: %s, want %s", c.family, got, c.want)
		}
	}
	// an unchanged answer reports when it was first known
	if got := record("earnings", "AAPL", now.Add(24*time.Hour)); got != `[true,0,"2026-12-05T01:00:00+00:00",null]` {
		t.Errorf("unchanged earnings: %s", got)
	}
}
