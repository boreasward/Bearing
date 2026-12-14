package collect_test

// The whole collection over the made-up upstream answers of testdata/scenarios (collect.writes), written into a
// disposable schema and compared table by table, data_fetch_runs included, with what Python wrote from the same
// answers: three passes, the second with changed values and the third repeating it.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/fred"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type worldNews struct {
	Title     string  `json:"title"`
	URL       string  `json:"url"`
	Publisher *string `json:"publisher"`
	Published *string `json:"published"`
}

// world is what every upstream answers during one pass.
type world struct {
	Bars     map[string][]barText   `json:"bars"`
	Older    map[string][]barText   `json:"older"`
	News     map[string][]worldNews `json:"news"`
	Calendar map[string]*string     `json:"calendar"`
	Nasdaq   map[string]*string     `json:"nasdaq"`
	Fred     map[string]answered    `json:"fred"`
	SEC      map[string]answered    `json:"sec"`
}

func (w *world) DailyBars(_ context.Context, ticker string, start, end time.Time) ([]yahoo.Bar, []time.Time, error) {
	var out []yahoo.Bar
	d := decimal.RequireFromString
	for _, b := range slices.Concat(w.Bars[ticker], w.Older[ticker]) {
		if day := date(b.Date); !day.Before(start) && !day.After(end) {
			out = append(out, yahoo.Bar{Date: day, Open: d(b.Open), High: d(b.High), Low: d(b.Low), Close: d(b.Close),
				AdjClose: d(b.AdjClose), Volume: b.Volume, SplitFactor: d(b.SplitFactor)})
		}
	}
	if len(out) == 0 {
		return nil, nil, yahoo.ErrEmpty
	}
	slices.SortFunc(out, func(a, b yahoo.Bar) int { return a.Date.Compare(b.Date) })
	return out, nil, nil
}

func (w *world) newsOf(ticker string) ([]yahoo.NewsItem, error) {
	var out []yahoo.NewsItem
	for _, n := range w.News[ticker] {
		item := yahoo.NewsItem{Title: n.Title, URL: n.URL, RelatedTickers: []string{ticker}}
		if n.Publisher != nil {
			item.Publisher = *n.Publisher
		}
		if n.Published != nil {
			at, err := time.Parse(time.RFC3339, *n.Published)
			if err != nil {
				return nil, err
			}
			item.PublishedAt = at.UTC()
		}
		out = append(out, item)
	}
	return out, nil
}

type worldNewsSource struct{ w *world }

func (s worldNewsSource) News(_ context.Context, ticker string, _ int) ([]yahoo.NewsItem, error) {
	return s.w.newsOf(ticker)
}

func (w *world) NextEarnings(_ context.Context, ticker string, _ time.Time) (*time.Time, error) {
	value := w.Calendar[ticker]
	switch {
	case value == nil:
		return nil, nil
	case *value == "down":
		return nil, errors.Join(errors.New("calendar down"), yahoo.ErrNetwork)
	}
	day := date(*value)
	return &day, nil
}

type worldNasdaq struct{ w *world }

func (s worldNasdaq) EarningsDate(_ context.Context, ticker string, _ time.Time) (*time.Time, error) {
	value := s.w.Nasdaq[ticker]
	switch {
	case value == nil:
		return nil, nil
	case *value == "down":
		return nil, httpx.StatusError(503, "Nasdaq HTTP 503", "")
	}
	day := date(*value)
	return &day, nil
}

func replay(responses map[string]answered, key func(*http.Request) string) roundTrip {
	return func(r *http.Request) (*http.Response, error) {
		found, ok := responses[key(r)]
		if !ok {
			found = answered{404, "not found"}
		}
		return &http.Response{StatusCode: found.Status, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(found.Body))}, nil
	}
}

func TestCollectionWritesLikePython(t *testing.T) {
	c := golden.ContractOne(t, "scenarios", "collect.writes")
	var in struct {
		Watch   []string          `json:"watch"`
		Members []string          `json:"members"`
		Extra   []string          `json:"extra"`
		Dumps   map[string]string `json:"dumps"`
		Facts   struct {
			Pool       []string `json:"pool"`
			Holdings   []string `json:"holdings"`
			SectorETFs []string `json:"sector_etfs"`
		} `json:"facts"`
		Passes []struct {
			Session string    `json:"session"`
			Now     time.Time `json:"now"`
			RunID   string    `json:"run_id"`
			World   world     `json:"world"`
		} `json:"passes"`
	}
	c.Decode(t, &in)
	var out struct {
		Passes []map[string][]string `json:"passes"`
	}
	if err := json.Unmarshal(c.Output, &out); err != nil {
		t.Fatal(err)
	}
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	filings, evidence := filepath.Join(base, "filings"), filepath.Join(base, "evidence")
	conn := disposable(t)
	universe := collect.UniverseRange{Name: "made-up", AsOf: date("2026-11-01"), Source: "fixture", Tickers: in.Members}
	loadUniverse := func() (collect.UniverseRange, error) { return universe, nil }
	deps := func() (collect.Deps, error) {
		d := collect.NewDeps(conn)
		d.LoadUniverse, d.FREDAPIKey = loadUniverse, "fixture-key"
		d.Sleep = func(time.Duration) {}
		return d, nil
	}
	transaction := collect.NewDeps(conn).Transaction

	for i, pass := range in.Passes {
		w := pass.World
		s := collect.Service{Deps: deps, Settings: collect.Settings{CollectWorkers: 1, SecWorkers: 1},
			// one set of sources per call, as Python builds one AdapterDeps per call
			Datasources: func() (collect.Datasources, error) {
				return collect.Datasources{
					Bars: &w, News: worldNewsSource{&w}, Calendar: &w, Nasdaq: worldNasdaq{&w},
					StoredBars: collect.ReadStoredBars(transaction), Universe: loadUniverse,
					SEC: sec.New(sec.Options{EvidenceDir: evidence, UserAgent: "fixture-agent @",
						Sleep: func(time.Duration) {}, Throttle: time.Nanosecond,
						Transport: replay(w.SEC, func(r *http.Request) string { return r.URL.String() })}),
					SectorGroups: collect.SectorGroupsFrom(root),
					Texts:        collect.TextSettings{Dir: filings, Known: collect.ReadFiledTexts(transaction)},
					FRED: &fred.Client{APIKey: "fixture-key", Sleep: func(time.Duration) {},
						HTTP: &http.Client{Transport: replay(w.Fred,
							func(r *http.Request) string { return r.URL.Query().Get("series_id") })}},
					Sleep: func(time.Duration) {},
				}, nil
			}}
		run := collect.Run{Session: date(pass.Session), Now: pass.Now.UTC(), RunID: pass.RunID, Trigger: "manual_batch"}
		facts := collect.TargetFacts{Pool: in.Facts.Pool, Holdings: in.Facts.Holdings, SectorETFs: in.Facts.SectorETFs}
		for _, step := range []struct {
			scope    string
			families []string
			explicit []string
		}{
			{"daily", collect.DailyFamilies, nil},
			{"screen_new_members", collect.ExtraFamilies, in.Extra},
			{"screen_new_members", []string{"sec_text"}, in.Extra},
		} {
			_, status, err := s.Collect(context.Background(), run, step.scope, step.families, facts, step.explicit)
			if err != nil || status.Error != nil {
				t.Fatal(err, status.Error)
			}
		}
		for _, table := range []string{"md_securities", "md_daily_bars", "md_corporate_actions"} {
			if n := legacyCount(t, conn, table); n != 0 {
				t.Fatalf("legacy-only sources wrote %d rows to %s", n, table)
			}
		}
		got := dbtest.Dump(t, conn, in.Dumps)
		for _, rows := range got {
			for n := range rows {
				rows[n] = strings.ReplaceAll(strings.ReplaceAll(rows[n], filings, "<filings>"), evidence, "<evidence>")
			}
		}
		dbtest.SameDump(t, "pass "+string(rune('1'+i)), out.Passes[i], got)
	}
}

func TestLegacyUnprovenSplitBasisKeepsCompatibleBars(t *testing.T) {
	conn := disposable(t)
	ds := legacySources(t, conn, func(*http.Request) (int, string) {
		// The chart prices are present and usable by the old path, but its last reported trade is beyond the series.
		chart := strings.Replace(legacyChart("NVDA", "EQUITY", false), `"regularMarketTime":1718028000`, `"regularMarketTime":1718114400`, 1)
		return 200, chart
	}, func(*http.Request) (int, string) {
		t.Error("unexpected backup for usable legacy bars")
		return 500, `{}`
	}, "")
	r := legacyRun(t, conn, ds, "NVDA", legacyMonday)
	if !r.OK || legacyCount(t, conn, "price_bars") != 2 || legacyCount(t, conn, "md_securities") != 1 ||
		legacyCount(t, conn, "md_daily_bars") != 0 || legacyCount(t, conn, "md_corporate_actions") != 0 {
		t.Fatalf("unproven raw prices should leave only the legacy prices and profile: %+v", r)
	}
}

func TestLegacyLateResponseDoesNotOverwriteNewerPrices(t *testing.T) {
	conn := disposable(t)
	chart := legacyChart("NVDA", "EQUITY", true)
	ds := legacySources(t, conn, func(*http.Request) (int, string) { return 200, chart },
		func(*http.Request) (int, string) { t.Error("unexpected backup"); return 500, `{}` }, "")
	if first := legacyRun(t, conn, ds, "NVDA", legacyMonday); !first.OK {
		t.Fatalf("first collection: %+v", first)
	}
	chart = strings.Replace(chart, `"close":[120,123]`, `"close":[121,123]`, 1)
	a := find(t, ds, "bars")
	_, err := collect.RunAdapter(context.Background(), a, []string{"NVDA"}, collect.RunOptions{
		Scope: "daily", Trigger: "scheduled", Session: legacyMonday, Now: legacyNow.Add(-time.Hour),
		Deps: collect.NewDeps(conn), BackupSources: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"price_bars", "md_daily_bars"} {
		if n := legacyCount(t, conn, table); n != 2 {
			t.Errorf("%s has %d rows after a late response", table, n)
		}
	}
}
