package collect_test

// The whole collection over the made-up upstream answers of testdata/scenarios (collect.writes), written into a
// disposable schema and compared table by table, data_fetch_runs included, with what Python wrote from the same
// answers: three passes, the second with changed values and the third repeating it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/fred"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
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

func TestLegacySameValueConfirmationAndDisjointLateWindow(t *testing.T) {
	for _, disjoint := range []bool{false, true} {
		name := "same_value_confirmation"
		if disjoint {
			name = "disjoint_windows"
		}
		t.Run(name, func(t *testing.T) {
			conn := disposable(t)
			chart := legacyChart("NVDA", "EQUITY", false)
			ds := legacySources(t, conn, func(*http.Request) (int, string) { return 200, chart },
				func(*http.Request) (int, string) { t.Error("unexpected Tiingo request"); return 500, `{}` }, "")
			adapter := find(t, ds, "bars")
			commit := func(day, now time.Time) collect.Receipt {
				ctx := context.Background()
				out, err := adapter.Sources[0].Fetch(ctx, collect.Request{Target: "NVDA", Start: day, End: day, Session: day, Now: now})
				if err != nil {
					t.Fatal(err)
				}
				var receipt collect.Receipt
				if err := conn.Transaction(func(tx *gorm.DB) error {
					var err error
					receipt, err = adapter.Store(tx, "NVDA", "yfinance", out.Rows, now)
					return err
				}); err != nil {
					t.Fatal(err)
				}
				return receipt
			}
			if !disjoint {
				if r := commit(legacyMonday, legacyNow.Add(-2*time.Hour)); r.Inserted != 1 {
					t.Fatal(r)
				}
			}
			newer := commit(legacyMonday, legacyNow)
			if !disjoint && (newer.Inserted != 0 || newer.Existing != 1) {
				t.Fatalf("same value should only confirm prior row: %+v", newer)
			}
			day, wantCount, wantPrice := legacyMonday, int64(1), "123"
			if disjoint {
				day, wantCount, wantPrice = legacyFriday, 2, "120"
			} else {
				chart = strings.Replace(chart, `"close":[120,123]`, `"close":[120,122]`, 1)
			}
			late := commit(day, legacyNow.Add(-time.Hour))
			if disjoint && late.Inserted != 1 || !disjoint && (late.Inserted != 0 || late.Existing != 1) {
				t.Errorf("late receipt %+v", late)
			}
			for _, table := range []struct{ name, key string }{{"price_bars", "price_date"}, {"md_daily_bars", "trade_date"}} {
				var price decimal.Decimal
				err := conn.Table(table.name).Select("close").Where(table.key+" = ?", day).Order("revision DESC").Limit(1).Row().Scan(&price)
				if err != nil || price.String() != wantPrice || (table.name == "price_bars" && legacyCount(t, conn, table.name) != wantCount) {
					t.Errorf("%s latest price %s (want %s): %v", table.name, price, wantPrice, err)
				}
			}
		})
	}
}

func TestLegacyRefetchOlderHistorySourceSelection(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		name := "503_switches_once"
		if conflict {
			name = "identity_conflict_stops"
		}
		t.Run(name, func(t *testing.T) {
			conn := disposable(t)
			if err := conn.Transaction(func(tx *gorm.DB) error {
				initial := security.Span{Start: legacyFriday, End: legacyFriday}
				_, err := repository.StoreFoundation(tx, model.Batch{Profile: model.Profile{ID: legacyNVDA, Currency: "USD", Exchange: "NASDAQ",
					Source: "sec", Progress: model.Progress{InitialStart: &initial.Start, InitialEnd: &initial.End}},
					Span: initial, BarsComplete: true, ActionsComplete: true, FetchedAt: legacyFriday})
				if err != nil {
					return err
				}
				_, err = repository.StoreBars(tx, "NVDA", []model.Bar{model.Bar(barText{Date: "2024-06-07", Open: "1190", High: "1220", Low: "1180", Close: "1200", AdjClose: "119.5", Volume: 100, SplitFactor: "1"}.yahoo())}, legacyFriday, "yfinance")
				return err
			}); err != nil {
				t.Fatal(err)
			}
			var charts, tiingoCalls int
			mondayStart := fmt.Sprint(legacyMonday.Add(4 * time.Hour).Unix())
			ds := legacySources(t, conn, func(r *http.Request) (int, string) {
				charts++
				if r.URL.Query().Get("period1") == mondayStart {
					return 200, legacyChart("NVDA", "EQUITY", true)
				}
				if conflict {
					return 200, legacyChart("NVDA", "ETF", true)
				}
				return 503, `{}`
			}, func(r *http.Request) (int, string) {
				tiingoCalls++
				if strings.HasSuffix(r.URL.Path, "/prices") && r.URL.Query().Get("startDate") != "2024-06-07" {
					t.Error("backup must include the mandatory older interval in its first query")
				}
				return legacyTiingo(r)
			}, "test-key")
			adapter := find(t, ds, "bars")
			out, err := adapter.Sources[0].Fetch(context.Background(), collect.Request{
				Target: "NVDA", Session: legacyMonday, Start: legacyMonday, End: legacyMonday, Now: legacyNow,
			})
			rows := out.Rows.(collect.BarRows)
			if conflict {
				if kind, _ := httpx.Classify(err); kind != httpx.Parse || tiingoCalls != 0 || charts != 2 || rows.Foundation != nil {
					t.Fatalf("identity conflict: charts=%d backup=%d rows=%+v err=%v", charts, tiingoCalls, rows, err)
				}
				return
			}
			if err != nil || charts != 4 || tiingoCalls != 2 || !rows.Fallback.Tried || len(rows.Attempts) != 6 || rows.Foundation == nil ||
				rows.Source != "tiingo" || len(rows.Rows) != 2 || rows.Rows[0].Close.String() != "120" || rows.Rows[1].SplitFactor.String() != "10" {
				t.Fatalf("older window fallback: charts=%d backup=%d rows=%+v err=%v", charts, tiingoCalls, rows, err)
			}
			if err := conn.Transaction(func(tx *gorm.DB) error {
				_, err := adapter.Store(tx, "NVDA", rows.Source, rows, legacyNow)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if legacyCount(t, conn, "price_bars") != 3 || legacyCount(t, conn, "md_daily_bars") != 1 || legacyCount(t, conn, "md_corporate_actions") != 1 {
				t.Fatal("wrong dual write after older-window fallback")
			}
		})
	}
}

func TestLegacyDisjointWindowsAcrossSplitCommitOrders(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mondayFirst bool
		agrees      bool
	}{
		{"monday_first", true, false},
		{"friday_first", false, false},
		{"late_disjoint_in_same_basis", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := disposable(t)
			fridayTime := legacyFriday.Add(22 * time.Hour)
			fridayStamp := legacyFriday.Add(14 * time.Hour).Unix()
			beforeSplit := fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":"NVDA","instrumentType":"EQUITY","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","currency":"USD","regularMarketTime":%d},"timestamp":[%d],"indicators":{"quote":[{"open":[1190],"high":[1220],"low":[1180],"close":[1200],"volume":[100]}]}}]}}`, fridayStamp, fridayStamp)
			mondayStamp := legacyMonday.Add(14 * time.Hour).Unix()
			current := legacyChart("NVDA", "EQUITY", true)
			onlyMonday := strings.Replace(current, fmt.Sprintf(`"timestamp":[%d,%d]`, fridayStamp, mondayStamp), fmt.Sprintf(`"timestamp":[%d]`, mondayStamp), 1)
			for _, column := range [][2]string{{"119,121", "121"}, {"122,124", "124"}, {"118,120", "120"}, {"120,123", "123"}, {"1000,1100", "1100"}, {"119.5,122.5", "122.5"}} {
				onlyMonday = strings.Replace(onlyMonday, "["+column[0]+"]", "["+column[1]+"]", 1)
			}
			fetch := func(day, now time.Time, chart string) (collect.Adapter, collect.BarRows) {
				ds := legacySourcesAt(t, conn, now, func(*http.Request) (int, string) { return 200, chart },
					func(*http.Request) (int, string) { t.Error("unexpected Tiingo request"); return 500, `{}` }, "")
				a := find(t, ds, "bars")
				out, err := a.Sources[0].Fetch(context.Background(), collect.Request{Target: "NVDA", Start: day, Session: day, End: day, Now: now})
				if err != nil {
					t.Fatal(err)
				}
				return a, out.Rows.(collect.BarRows)
			}
			commit := func(a collect.Adapter, rows collect.BarRows, now time.Time) (collect.Receipt, error) {
				var receipt collect.Receipt
				err := conn.Transaction(func(tx *gorm.DB) error {
					var err error
					receipt, err = a.Store(tx, "NVDA", rows.Source, rows, now)
					return err
				})
				return receipt, err
			}
			// Both fetches finish before either transaction acquires the security lock.
			fridayChart, initialClose := beforeSplit, "1200"
			if tc.agrees {
				fridayChart, initialClose = current, "120"
				fridayTime = legacyNow.Add(-time.Minute)
			}
			friAdapter, fri := fetch(legacyFriday, fridayTime, fridayChart)
			monAdapter, mon := fetch(legacyMonday, legacyNow, onlyMonday)
			if len(fri.Rows) != 1 || len(mon.Rows) != 1 || fri.Rows[0].Close.String() != initialClose || mon.Rows[0].SplitFactor.String() != "10" {
				t.Fatalf("expected independently acquired disjoint projections: Friday %+v, Monday %+v", fri.Rows, mon.Rows)
			}
			a, rows, now, laterWindow := friAdapter, fri, fridayTime, legacyMonday
			if tc.mondayFirst {
				a, rows, now, laterWindow = monAdapter, mon, legacyNow, legacyFriday
			}
			if r, err := commit(a, rows, now); err != nil || r.Inserted != 1 {
				t.Fatalf("first commit: %+v %v", r, err)
			}
			if tc.mondayFirst {
				a, rows, now = friAdapter, fri, fridayTime
			} else {
				a, rows, now = monAdapter, mon, legacyNow
			}
			r, err := commit(a, rows, now)
			if tc.agrees {
				if err != nil || r.Inserted != 1 {
					t.Fatalf("compatible late commit must fill the disjoint date: %+v %v", r, err)
				}
			} else {
				if err == nil || legacyCount(t, conn, "price_bars") != 1 || legacyCount(t, conn, "md_daily_bars") != 1 {
					t.Fatalf("incompatible second commit should roll back both views: %+v %v", r, err)
				}
				retryTime := legacyNow.Add(time.Minute)
				a, rows = fetch(laterWindow, retryTime, current)
				if r, err := commit(a, rows, retryTime); err != nil || r.Inserted == 0 {
					t.Fatalf("consistent refetch should fill the missing day: %+v %v", r, err)
				}
			}
			var old, raw, factor decimal.Decimal
			if err := conn.Raw(`SELECT close FROM price_bars WHERE price_date=? ORDER BY revision DESC LIMIT 1`, legacyFriday).Row().Scan(&old); err != nil {
				t.Fatal(err)
			}
			if err := conn.Raw(`SELECT close FROM md_daily_bars WHERE trade_date=? ORDER BY revision DESC LIMIT 1`, legacyFriday).Row().Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if err := conn.Raw(`SELECT split_factor FROM md_corporate_actions WHERE ex_date=? ORDER BY revision DESC LIMIT 1`, legacyMonday).Row().Scan(&factor); err != nil {
				t.Fatal(err)
			}
			if old.String() != "120" || raw.String() != "1200" || factor.String() != "10" || legacyCount(t, conn, "md_daily_bars") != 2 {
				t.Fatalf("completed window: old %s, raw %s, action %s", old, raw, factor)
			}
		})
	}
}

func deferredLegacyBarDay(t *testing.T, conn *gorm.DB, day, now time.Time, chart string) func() (collect.Receipt, error) {
	t.Helper()
	return deferredLegacyBarWindow(t, conn, day, day, now, chart)
}

func deferredLegacyBarWindow(t *testing.T, conn *gorm.DB, start, day, now time.Time, chart string) func() (collect.Receipt, error) {
	t.Helper()
	ds := legacySourcesAt(t, conn, now, func(*http.Request) (int, string) { return 200, chart },
		func(*http.Request) (int, string) { t.Error("unexpected Tiingo request"); return 500, `{}` }, "")
	a := find(t, ds, "bars")
	out, err := a.Sources[0].Fetch(context.Background(), collect.Request{Target: "NVDA", Start: start, Session: day, End: day, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	rows := out.Rows.(collect.BarRows)
	if !slices.ContainsFunc(rows.Rows, func(b model.Bar) bool { return b.Date.Equal(day) }) || rows.Foundation == nil {
		t.Fatalf("no verified legacy row on %s: %+v", day.Format(time.DateOnly), rows)
	}
	return func() (collect.Receipt, error) {
		var receipt collect.Receipt
		err := conn.Transaction(func(tx *gorm.DB) error {
			var err error
			receipt, err = a.Store(tx, "NVDA", rows.Source, rows, now)
			return err
		})
		return receipt, err
	}
}

func legacySplitWindowChart(fridayQuote, factor int, includeFriday bool, afterMonday ...int) string {
	friday, monday := legacyFriday.Add(14*time.Hour).Unix(), legacyMonday.Add(14*time.Hour).Unix()
	stamps, prices, volumes := []int64{monday}, []int{123}, []int{1100}
	if includeFriday {
		stamps, prices, volumes = append([]int64{friday}, stamps...), append([]int{fridayQuote}, prices...), append([]int{100 * factor}, volumes...)
	}
	for i, price := range afterMonday {
		stamps = append(stamps, legacyMonday.AddDate(0, 0, i+1).Add(14*time.Hour).Unix())
		prices, volumes = append(prices, price), append(volumes, 1200)
	}
	series := func(values any) string {
		body, err := json.Marshal(values)
		if err != nil {
			panic(err)
		}
		return string(body)
	}
	price := series(prices)
	events := `{}`
	if factor != 1 {
		events = fmt.Sprintf(`{"splits":{"%d":{"date":%d,"numerator":%d,"denominator":1,"splitRatio":"%d:1"}}}`, monday, monday, factor, factor)
	}
	return fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":"NVDA","instrumentType":"EQUITY","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","currency":"USD","regularMarketTime":%d},"timestamp":%s,"indicators":{"quote":[{"open":%s,"high":%s,"low":%s,"close":%s,"volume":%s}]},"events":%s}]}}`,
		stamps[len(stamps)-1], series(stamps), price, price, price, price, series(volumes), events)
}

func requireLegacySplitPrices(t *testing.T, conn *gorm.DB, wantLegacy string) {
	t.Helper()
	var old, raw decimal.Decimal
	if err := conn.Raw(`SELECT close FROM price_bars WHERE price_date=? ORDER BY revision DESC LIMIT 1`, legacyFriday).Row().Scan(&old); err != nil {
		t.Fatal(err)
	}
	if err := conn.Raw(`SELECT close FROM md_daily_bars WHERE trade_date=? ORDER BY revision DESC LIMIT 1`, legacyFriday).Row().Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if old.String() != wantLegacy || raw.String() != "1200" {
		t.Fatalf("Friday old %s, want %s, raw %s, want 1200", old, wantLegacy, raw)
	}
}

func TestLegacyAdoptStoredSplitOnFirstBackfill(t *testing.T) {
	tuesday, wednesday := legacyMonday.AddDate(0, 0, 1), legacyMonday.AddDate(0, 0, 2)
	seedLegacy := func(t *testing.T) *gorm.DB {
		t.Helper()
		conn := disposable(t)
		var seed []model.Bar
		for _, b := range []barText{
			{Date: "2024-06-07", Open: "120", High: "120", Low: "120", Close: "120", AdjClose: "120", Volume: 1000, SplitFactor: "1"},
			{Date: "2024-06-10", Open: "123", High: "123", Low: "123", Close: "123", AdjClose: "123", Volume: 1100, SplitFactor: "10"},
			{Date: "2024-06-11", Open: "125", High: "125", Low: "125", Close: "125", AdjClose: "125", Volume: 1200, SplitFactor: "1"},
		} {
			seed = append(seed, model.Bar(b.yahoo()))
		}
		if _, err := repository.StoreBars(conn, "NVDA", seed, tuesday.Add(22*time.Hour), "yfinance"); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	type counts struct{ legacy, profiles, raw, actions int64 }
	stored := func(t *testing.T, conn *gorm.DB) counts {
		t.Helper()
		return counts{legacyCount(t, conn, "price_bars"), legacyCount(t, conn, "md_securities"),
			legacyCount(t, conn, "md_daily_bars"), legacyCount(t, conn, "md_corporate_actions")}
	}

	t.Run("same_split", func(t *testing.T) {
		conn := seedLegacy(t)
		chart := legacySplitWindowChart(120, 10, true, 125, 126)
		for attempt, wantInserted := range []int{1, 0} {
			now := wednesday.Add(22*time.Hour + time.Duration(attempt)*time.Minute)
			store := deferredLegacyBarWindow(t, conn, tuesday, wednesday, now, chart)
			r, err := store()
			if err != nil || r.Inserted != wantInserted || r.Existing != 2-wantInserted {
				t.Fatalf("incremental write %d with unchanged Tuesday anchor: %+v %v", attempt, r, err)
			}
			if got, want := stored(t, conn), (counts{4, 1, 4, 1}); got != want {
				t.Fatalf("after write %d got %+v, want %+v", attempt, got, want)
			}
			requireLegacySplitPrices(t, conn, "120")
			var matched int
			if err := conn.Raw(`SELECT count(*) FROM price_bars p JOIN md_daily_bars b ON p.price_date = b.trade_date
			    JOIN md_corporate_actions a ON b.security_id = a.security_id
			    WHERE p.price_date = ? AND p.close = 126 AND b.close = 126 AND a.ex_date = ? AND a.active AND a.split_factor = 10`,
				wednesday, legacyMonday).Row().Scan(&matched); err != nil || matched != 1 {
				t.Fatalf("missing Wednesday dual write or Monday split: %d %v", matched, err)
			}
		}
	})

	t.Run("conflicting_split", func(t *testing.T) {
		conn := seedLegacy(t)
		chart := legacySplitWindowChart(240, 5, true, 125, 126)
		store := deferredLegacyBarWindow(t, conn, tuesday, wednesday, wednesday.Add(22*time.Hour), chart)
		if r, err := store(); err == nil || !strings.Contains(err.Error(), "changes the stored legacy split") {
			t.Fatalf("expected a split conflict: %+v %v", r, err)
		}
		if got, want := stored(t, conn), (counts{legacy: 3}); got != want {
			t.Fatalf("backfill must roll back: got %+v, want %+v", got, want)
		}
	})
}

func TestLegacyDisjointWindowWithFoundationOnlySplit(t *testing.T) {
	for _, tc := range []struct {
		name         string
		tuesdayFirst bool
		agrees       bool
	}{
		{"tuesday_first", true, false},
		{"friday_first", false, false},
		{"compatible_disjoint_friday", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := disposable(t)
			fridayTime := legacyFriday.Add(22 * time.Hour)
			tuesday, tuesdayTime := legacyMonday.AddDate(0, 0, 1), legacyNow.AddDate(0, 0, 1)
			fridayStamp := legacyFriday.Add(14 * time.Hour).Unix()
			prior := fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":"NVDA","instrumentType":"EQUITY","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","currency":"USD","regularMarketTime":%d},"timestamp":[%d],"indicators":{"quote":[{"open":[1200],"high":[1200],"low":[1200],"close":[1200],"volume":[100]}]}}]}}`, fridayStamp, fridayStamp)
			current := legacySplitWindowChart(120, 10, true, 125)
			if tc.agrees {
				prior, fridayTime = current, tuesdayTime.Add(-time.Minute)
			}
			friday := deferredLegacyBarDay(t, conn, legacyFriday, fridayTime, prior)
			tues := deferredLegacyBarDay(t, conn, tuesday, tuesdayTime, legacySplitWindowChart(120, 10, false, 125))
			first, second, retryDay := friday, tues, tuesday
			if tc.tuesdayFirst {
				first, second, retryDay = tues, friday, legacyFriday
			}
			if r, err := first(); err != nil || r.Inserted != 1 || legacyCount(t, conn, "price_bars") != 1 {
				t.Fatalf("first disjoint write: %+v %v", r, err)
			}
			if tc.tuesdayFirst {
				var split decimal.Decimal
				var day time.Time
				if err := conn.Raw(`SELECT split_factor FROM md_corporate_actions WHERE ex_date=? AND active`, legacyMonday).Row().Scan(&split); err != nil || split.String() != "10" {
					t.Fatalf("Monday action missing from the foundation: %s %v", split, err)
				}
				if err := conn.Raw(`SELECT price_date FROM price_bars`).Row().Scan(&day); err != nil || !day.Equal(tuesday) {
					t.Fatalf("Tuesday is the only legacy date: %v %v", day, err)
				}
			}
			rawBefore, actionsBefore := legacyCount(t, conn, "md_daily_bars"), legacyCount(t, conn, "md_corporate_actions")
			r, err := second()
			if tc.agrees {
				if err != nil || r.Inserted != 1 {
					t.Fatalf("matching split evidence must fill the disjoint date: %+v %v", r, err)
				}
			} else {
				if err == nil || legacyCount(t, conn, "price_bars") != 1 || legacyCount(t, conn, "md_daily_bars") != rawBefore ||
					legacyCount(t, conn, "md_corporate_actions") != actionsBefore {
					t.Fatalf("conflicting late write must roll back both views and actions: %+v %v", r, err)
				}
				retry := deferredLegacyBarDay(t, conn, retryDay, tuesdayTime.Add(time.Minute), current)
				if r, err := retry(); err != nil || r.Inserted == 0 {
					t.Fatalf("consistent refetch must fill missing legacy history: %+v %v", r, err)
				}
			}
			requireLegacySplitPrices(t, conn, "120")
			if tc.tuesdayFirst {
				var mondayLegacy int
				if err := conn.Raw(`SELECT count(*) FROM price_bars WHERE price_date=?`, legacyMonday).Row().Scan(&mondayLegacy); err != nil || mondayLegacy != 0 {
					t.Fatalf("foundation action must not expand the legacy window to Monday: %d %v", mondayLegacy, err)
				}
			}
		})
	}
}

func TestLegacyRespectsNewestFoundationSplitRevision(t *testing.T) {
	for _, tc := range []struct {
		name      string
		active    bool
		legacyBar bool
	}{
		{"latest_active_revision", true, false},
		{"latest_retraction", false, false},
		{"latest_active_revision_conflicts_with_legacy_marker", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := disposable(t)
			legacySeedStock(t, conn)
			put := func(factor int64, active bool, now time.Time) {
				t.Helper()
				if err := conn.Transaction(func(tx *gorm.DB) error {
					_, err := repository.StoreFoundation(tx, model.Batch{Profile: model.Profile{ID: legacyNVDA}, Source: "yfinance", FetchedAt: now,
						Span: security.Span{Start: legacyMonday, End: legacyMonday}, ActionsComplete: true,
						Actions: []security.Action{{ExDate: legacyMonday, SplitFactor: decimal.NewFromInt(factor), Active: active}}})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			put(10, true, legacyNow.Add(-time.Hour))
			if tc.legacyBar {
				bar := barText{Date: "2024-06-10", Open: "123", High: "123", Low: "123", Close: "123", AdjClose: "123", Volume: 1100, SplitFactor: "10"}
				if _, err := repository.StoreBars(conn, "NVDA", []model.Bar{model.Bar(bar.yahoo())}, legacyNow.Add(-time.Hour), "yfinance"); err != nil {
					t.Fatal(err)
				}
			}
			chart := legacySplitWindowChart(120, 10, true)
			if !tc.active {
				chart = legacySplitWindowChart(1200, 1, true)
			}
			friday := deferredLegacyBarDay(t, conn, legacyFriday, legacyNow, chart)
			put(5, tc.active, legacyNow.Add(time.Minute))
			var revision int
			var isActive bool
			var factor decimal.Decimal
			if err := conn.Raw(`SELECT revision, active, split_factor FROM md_corporate_actions ORDER BY revision DESC LIMIT 1`).Row().Scan(&revision, &isActive, &factor); err != nil ||
				revision != 2 || isActive != tc.active || tc.active && factor.String() != "5" {
				t.Fatalf("latest split revision %d, active %v, factor %s: %v", revision, isActive, factor, err)
			}
			oldBefore := legacyCount(t, conn, "price_bars")
			if r, err := friday(); tc.active {
				if err == nil || legacyCount(t, conn, "price_bars") != oldBefore || legacyCount(t, conn, "md_daily_bars") != 0 {
					t.Fatalf("earlier factor 10 must be rejected after factor 5 became authoritative: %+v %v", r, err)
				}
				chart := legacySplitWindowChart(240, 5, true)
				if tc.legacyBar {
					freshFriday := deferredLegacyBarDay(t, conn, legacyFriday, legacyNow.Add(2*time.Minute), chart)
					if r, err := freshFriday(); err == nil || legacyCount(t, conn, "price_bars") != oldBefore || legacyCount(t, conn, "md_daily_bars") != 0 {
						t.Fatalf("foundation evidence alone cannot override a conflicting old split marker: %+v %v", r, err)
					}
					refreshMonday := deferredLegacyBarDay(t, conn, legacyMonday, legacyNow.Add(3*time.Minute), chart)
					if r, err := refreshMonday(); err != nil || r.Inserted != 1 {
						t.Fatalf("overlapping refresh must reconcile the Monday split: %+v %v", r, err)
					}
				}
				current := deferredLegacyBarDay(t, conn, legacyFriday, legacyNow.Add(4*time.Minute), chart)
				if r, err := current(); err != nil || r.Inserted != 1 {
					t.Fatalf("latest chain must permit the genuine Friday fill: %+v %v", r, err)
				}
				requireLegacySplitPrices(t, conn, "240")
			} else {
				if err != nil || r.Inserted != 1 {
					t.Fatalf("retracted revision must suppress the earlier active split: %+v %v", r, err)
				}
				requireLegacySplitPrices(t, conn, "1200")
			}
			if n := legacyCount(t, conn, "md_corporate_actions"); n != 2 {
				t.Fatalf("Friday's tail evidence wrote a split revision: %d", n)
			}
		})
	}
}

func TestLegacyStaleSplitRebaseRollsBackBothViews(t *testing.T) {
	conn := disposable(t)
	chart := legacyChart("NVDA", "EQUITY", false)
	ds := legacySources(t, conn, func(*http.Request) (int, string) { return 200, chart },
		func(*http.Request) (int, string) { t.Error("unexpected fallback"); return 500, `{}` }, "")
	if r := legacyRun(t, conn, ds, "NVDA", legacyMonday); !r.OK {
		t.Fatal(r)
	}
	chart = legacyChart("NVDA", "EQUITY", true)
	now := legacyNow.Add(-time.Hour)
	a := find(t, ds, "bars")
	out, err := a.Sources[0].Fetch(context.Background(), collect.Request{
		Target: "NVDA", Start: legacyMonday, Session: legacyMonday, End: legacyMonday, Now: now,
	})
	if err != nil || len(out.Rows.(collect.BarRows).Rows) != 2 {
		t.Fatalf("expected the entire split rebase before taking the lock: %+v, %v", out.Rows, err)
	}
	err = conn.Transaction(func(tx *gorm.DB) error {
		_, err := a.Store(tx, "NVDA", "yfinance", out.Rows, now)
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "newer legacy history conflicts with split rebase") ||
		legacyCount(t, conn, "price_bars") != 2 || legacyCount(t, conn, "md_daily_bars") != 2 || legacyCount(t, conn, "md_corporate_actions") != 0 {
		t.Fatalf("inconsistent rebase must roll back all prices and events: %v", err)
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

func TestLegacyLateSplitAfterRetraction(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(fmt.Sprintf("active_%t", active), func(t *testing.T) {
			conn := disposable(t)
			legacySeedStock(t, conn)
			put := func(factor int64, active bool, now time.Time) {
				action := security.Action{ExDate: legacyMonday, SplitFactor: decimal.NewFromInt(factor), Active: active}
				if active && factor == 1 {
					action.CashDividend = decimal.NewFromInt(1)
					action.DividendCurrency = "USD"
				}
				if err := conn.Transaction(func(tx *gorm.DB) error {
					_, err := repository.StoreFoundation(tx, model.Batch{Profile: model.Profile{ID: legacyNVDA}, Source: "yfinance", FetchedAt: now, Span: security.Span{Start: legacyMonday, End: legacyMonday}, ActionsComplete: true, Actions: []security.Action{action}})
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			put(10, true, legacyNow.Add(-time.Hour))
			stale := deferredLegacyBarDay(t, conn, legacyFriday, legacyNow, legacySplitWindowChart(120, 10, true))
			put(1, active, legacyNow.Add(time.Minute))
			if r, err := stale(); err == nil || legacyCount(t, conn, "price_bars") != 0 || legacyCount(t, conn, "md_daily_bars") != 0 || legacyCount(t, conn, "md_corporate_actions") != 2 {
				t.Fatalf("stale tail must roll back both views, preserving r2: %+v %v", r, err)
			}
			fresh := deferredLegacyBarDay(t, conn, legacyFriday, legacyNow.Add(2*time.Minute), legacySplitWindowChart(1200, 1, true))
			if r, err := fresh(); err != nil || r.Inserted != 1 {
				t.Fatalf("fresh basis: %+v %v", r, err)
			}
			requireLegacySplitPrices(t, conn, "1200")
		})
	}
}
