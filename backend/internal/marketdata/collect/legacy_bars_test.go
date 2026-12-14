package collect_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

var (
	legacyFriday = date("2024-06-07")
	legacyMonday = date("2024-06-10")
	legacyNow    = legacyMonday.Add(22 * time.Hour)
	legacyNVDA   = security.ID{Market: "US", AssetType: "stock", Code: "NVDA"}
)

type legacyTransport func(*http.Request) (int, string)

func (f legacyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	status, body := f(r)
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}},
		Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func legacyFeed(transport legacyTransport) feed.Options {
	return feed.Options{Client: &http.Client{Transport: transport}, Now: func() time.Time { return legacyNow },
		Limiter: feed.NewLimiter(0), Quota: feed.NewQuota(feed.QuotaLimits{})}
}

// Known funds take the original DailyBars entry point. With a test HTTP transport available, project those rows
// through the same parser without reaching the real upstream.
type legacyTestYahoo struct{ *yahoo.Client }

func (y legacyTestYahoo) DailyBars(ctx context.Context, ticker string, start, end time.Time) ([]yahoo.Bar, []time.Time, error) {
	_, old, _ := y.FetchWithLegacy(ctx, feed.Request{Symbol: ticker, Market: "US", AssetType: "stock", Start: start, End: end})
	return old.Bars, old.Skipped, old.Err
}

func legacyChart(symbol, kind string, split bool) string {
	friday, monday := legacyFriday.Add(14*time.Hour).Unix(), legacyMonday.Add(14*time.Hour).Unix()
	events := `{}`
	if split {
		events = fmt.Sprintf(`{"splits":{"%d":{"date":%d,"numerator":10,"denominator":1,"splitRatio":"10:1"}}}`, monday, monday)
	}
	return fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":%q,"instrumentType":%q,"exchangeName":"NMS","exchangeTimezoneName":"America/New_York","currency":"USD","regularMarketTime":%d},"timestamp":[%d,%d],"indicators":{"quote":[{"open":[119,121],"high":[122,124],"low":[118,120],"close":[120,123],"volume":[1000,1100]}],"adjclose":[{"adjclose":[119.5,122.5]}]},"events":%s}],"error":null}}`, symbol, kind, monday, friday, monday, events)
}

func legacySources(t *testing.T, db *gorm.DB, chart, backup legacyTransport, key string, etfs ...string) collect.Datasources {
	t.Helper()
	return legacySourcesAt(t, db, legacyNow, chart, backup, key, etfs...)
}

func legacySourcesAt(t *testing.T, db *gorm.DB, now time.Time, chart, backup legacyTransport, key string, etfs ...string) collect.Datasources {
	t.Helper()
	yahooFeed, tiingoFeed := legacyFeed(chart), legacyFeed(backup)
	yahooFeed.Now = func() time.Time { return now }
	tiingoFeed.Now = yahooFeed.Now
	market, err := yahoo.New(yahoo.Options{Foundation: yahooFeed})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(market.Close)
	y := legacyTestYahoo{market}
	ds := collect.Datasources{Bars: y, Sleep: func(time.Duration) {}}
	var readProfile func(context.Context, security.ID) (*model.Profile, error)
	if db != nil {
		ds.StoredBars = collect.ReadStoredBars(collect.NewDeps(db).Transaction)
		readProfile = func(ctx context.Context, id security.ID) (*model.Profile, error) {
			return repository.LoadProfile(db.WithContext(ctx), id)
		}
	}
	ds.LegacyBars = collect.NewLegacyBars(y, collect.LegacyBarsOptions{SectorETFs: etfs, Key: key, Tiingo: tiingoFeed,
		ReadProfile: readProfile, StoredBars: ds.StoredBars, Sleep: ds.Sleep, Calendar: security.Calendar{Market: "US", Exchange: "US",
			Location: "America/New_York", Close: "16:00", ValidFrom: date("2023-01-01"), ValidTo: date("2025-01-01")}})
	return ds
}

func legacySeedStock(t *testing.T, db *gorm.DB) {
	t.Helper()
	listed := legacyFriday
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := repository.StoreFoundation(tx, model.Batch{Profile: model.Profile{ID: legacyNVDA, Exchange: "NASDAQ",
			Currency: "USD", Source: "sec", ListedDate: &listed, FetchedAt: legacyFriday}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func legacyRun(t *testing.T, db *gorm.DB, ds collect.Datasources, ticker string, end time.Time) collect.Record {
	t.Helper()
	deps := collect.NewDeps(db)
	id := "task-5-legacy"
	tally, err := collect.RunAdapter(context.Background(), find(t, ds, "bars"), []string{ticker}, collect.RunOptions{
		Scope: "daily", Trigger: "manual_family", RunID: &id, Session: end, Now: legacyNow, Deps: deps, BackupSources: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = deps.WriteRuns(context.Background(), []model.FetchRun{tally.Row(collect.RowParams{
		Scope: "daily", Trigger: "manual_family", RunID: &id, Session: end, StartedAt: legacyNow, FinishedAt: legacyNow,
	})})
	if err != nil {
		t.Fatal(err)
	}
	return tally.RecordFor(ticker)
}

func legacyCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestLegacyETFIsolation(t *testing.T) {
	db := dbtest.Migrated(t)
	for _, tc := range []struct{ symbol, kind string }{
		{"SPY", "EQUITY"}, {"QQQ", "EQUITY"}, {"CUSTOM", "EQUITY"}, {"UNLISTED", "ETF"}, {"UNKNOWN", ""},
	} {
		t.Run(tc.symbol, func(t *testing.T) {
			for _, status := range []int{200, 503} {
				var yahooCalls, tiingoCalls int
				ds := legacySources(t, db, func(r *http.Request) (int, string) {
					yahooCalls++
					return status, legacyChart(tc.symbol, tc.kind, false)
				}, func(*http.Request) (int, string) { tiingoCalls++; return 500, `{}` }, "test-key", "QQQ", "CUSTOM")
				before := legacyCount(t, db, "price_bars")
				record := legacyRun(t, db, ds, tc.symbol, legacyMonday)
				wantOldBars, wantCalls := int64(2), 1
				if status != 200 {
					wantOldBars, wantCalls = 0, 3
				}
				oldBars := legacyCount(t, db, "price_bars") - before
				foundationRows := legacyCount(t, db, "md_securities") + legacyCount(t, db, "md_daily_bars") + legacyCount(t, db, "md_corporate_actions")
				if tiingoCalls != 0 || foundationRows != 0 || oldBars != wantOldBars {
					t.Fatal(tiingoCalls, foundationRows, oldBars)
				}
				if record.OK != (status == 200) || yahooCalls != wantCalls || record.Attempts == nil || *record.Attempts != yahooCalls || record.Fallback.Tried {
					t.Fatalf("status %d, yahoo calls %d: %+v", status, yahooCalls, record)
				}
				if tc.symbol == "UNKNOWN" && !record.IdentityPending {
					t.Fatalf("unknown identity: %+v", record)
				}
			}
		})
	}
}

const legacyTiingoPrices = `[
{"date":"2024-06-07","open":1190,"high":1220,"low":1180,"close":1200,"volume":100,"adjClose":119.5,"splitFactor":1,"divCash":0},
{"date":"2024-06-10","open":121,"high":124,"low":120,"close":123,"volume":1100,"adjClose":122.5,"splitFactor":10,"divCash":1}]`

func legacyTiingo(r *http.Request) (int, string) {
	if path.Base(r.URL.Path) == "prices" {
		return 200, legacyTiingoPrices
	}
	return 200, `{"ticker":"NVDA","exchangeCode":"NASDAQ","startDate":"2024-06-07","name":"NVIDIA"}`
}

func TestLegacyStockFallback(t *testing.T) {
	db := dbtest.Migrated(t)
	legacySeedStock(t, db)
	var calls []string
	ds := legacySources(t, db, func(*http.Request) (int, string) {
		calls = append(calls, "yfinance")
		return 503, `{}`
	}, func(r *http.Request) (int, string) {
		calls = append(calls, path.Base(r.URL.Path))
		if r.Header.Get("Authorization") != "Token test-key" || strings.Contains(r.URL.RawQuery, "test-key") {
			t.Error("incorrect Tiingo authentication")
		}
		return legacyTiingo(r)
	}, "test-key")
	const legacyTicker = " NVDA "
	record := legacyRun(t, db, ds, legacyTicker, legacyMonday)
	if !record.OK || record.Attempts == nil || *record.Attempts != 5 || !record.Fallback.Tried || record.SourceUsed == nil || *record.SourceUsed != "tiingo" ||
		!slices.Equal(calls, []string{"yfinance", "yfinance", "yfinance", "NVDA", "prices"}) {
		t.Fatalf("calls %v, record %+v", calls, record)
	}
	var attempts int
	var bookedSource string
	var bookedFallback bool
	if err := db.Raw(`SELECT (detail->'targets'->0->>'attempts')::int, detail->'targets'->0->>'source_used',
		(detail->'targets'->0->'fallback'->>'tried')::bool FROM data_fetch_runs WHERE family='bars'`).Row().
		Scan(&attempts, &bookedSource, &bookedFallback); err != nil || attempts != 5 || bookedSource != "tiingo" || !bookedFallback {
		t.Fatalf("persisted ledger has attempts=%d source=%s fallback=%t: %v", attempts, bookedSource, bookedFallback, err)
	}
	var old, raw model.Bar
	var oldSource, rawSource string
	for _, q := range []struct {
		sql    string
		args   []any
		row    *model.Bar
		source *string
	}{
		{`SELECT open, high, low, close, volume, adj_close, split_factor, source FROM price_bars WHERE ticker=? AND price_date=?`, []any{legacyTicker, legacyFriday}, &old, &oldSource},
		{`SELECT open, high, low, close, volume, close, 1, source FROM md_daily_bars WHERE security_id=? AND trade_date=?`, []any{legacyNVDA.String(), legacyFriday}, &raw, &rawSource},
	} {
		r := q.row
		if err := db.Raw(q.sql, q.args...).Row().Scan(&r.Open, &r.High, &r.Low, &r.Close, &r.Volume, &r.AdjClose, &r.SplitFactor, q.source); err != nil {
			t.Fatal(err)
		}
	}
	if !old.Close.Equal(decimal.NewFromInt(120)) || old.Volume != 1000 || !raw.Close.Equal(decimal.NewFromInt(1200)) {
		t.Fatal(old, raw)
	}
	if old.Open.String() != "119" || old.High.String() != "122" || old.Low.String() != "118" || old.AdjClose.String() != "119.5" ||
		old.SplitFactor.String() != "1" || raw.Volume != 100 || oldSource != "tiingo" || rawSource != "tiingo" {
		t.Fatal(old, raw, oldSource, rawSource)
	}
	var oldFactor, factor, cash decimal.Decimal
	var actionSource string
	if err := db.Raw(`SELECT split_factor FROM price_bars WHERE ticker=? AND price_date=?`, legacyTicker, legacyMonday).Row().Scan(&oldFactor); err != nil {
		t.Fatal(err)
	}
	if err := db.Raw(`SELECT split_factor, cash_dividend, source FROM md_corporate_actions WHERE security_id=? AND ex_date=?`,
		legacyNVDA.String(), legacyMonday).Row().Scan(&factor, &cash, &actionSource); err != nil {
		t.Fatal(err)
	}
	if oldFactor.String() != "10" || factor.String() != "10" || cash.String() != "1" || actionSource != "tiingo" {
		t.Fatal(oldFactor, factor, cash, actionSource)
	}
}

func TestLegacyBackupWithIncompleteActions(t *testing.T) {
	db := dbtest.Migrated(t)
	legacySeedStock(t, db)
	err := db.Transaction(func(tx *gorm.DB) error {
		_, err := repository.StoreFoundation(tx, model.Batch{Profile: model.Profile{ID: legacyNVDA, FetchedAt: legacyFriday},
			Span: security.Span{Start: legacyMonday, End: legacyMonday}, Source: "yfinance", FetchedAt: legacyFriday,
			ActionsComplete: true, Actions: []security.Action{{ExDate: legacyMonday, SplitFactor: decimal.NewFromInt(10),
				CashDividend: decimal.NewFromInt(2), DividendCurrency: "USD", Active: true}}})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	ds := legacySources(t, db, func(*http.Request) (int, string) { return 503, `{}` },
		func(r *http.Request) (int, string) {
			if path.Base(r.URL.Path) == "prices" {
				return 200, strings.Replace(legacyTiingoPrices, `,"divCash":1`, "", 1)
			}
			return legacyTiingo(r)
		}, "test-key")
	r := legacyRun(t, db, ds, "NVDA", legacyMonday)
	if !r.OK || !r.ActionsSkippedOnBackup || legacyCount(t, db, "price_bars") != 2 ||
		legacyCount(t, db, "md_daily_bars") != 2 || legacyCount(t, db, "md_corporate_actions") != 1 {
		t.Fatalf("prices should commit and incomplete backup actions should leave the prior event intact: %+v", r)
	}
	var cash decimal.Decimal
	if err := db.Raw(`SELECT cash_dividend FROM md_corporate_actions WHERE security_id=?`, legacyNVDA.String()).Row().Scan(&cash); err != nil || cash.String() != "2" {
		t.Fatalf("prior verified cash dividend %s: %v", cash, err)
	}
}

func TestLegacyConflictingYahooIdentity(t *testing.T) {
	db := dbtest.Migrated(t)
	legacySeedStock(t, db)
	ds := legacySources(t, db, func(*http.Request) (int, string) { return 200, legacyChart("NVDA", "ETF", false) },
		func(*http.Request) (int, string) {
			t.Error("conflicting evidence cannot authorize Tiingo")
			return 500, `{}`
		}, "test-key")
	r := legacyRun(t, db, ds, "NVDA", legacyMonday)
	if !r.OK || !r.IdentityPending || r.Fallback.Tried || legacyCount(t, db, "price_bars") != 2 || legacyCount(t, db, "md_daily_bars") != 0 {
		t.Fatalf("only legacy rows should survive conflicting Yahoo and archived evidence: %+v", r)
	}
}

func TestLegacyAtomic(t *testing.T) {
	db := dbtest.Migrated(t)
	if err := db.Exec(`ALTER TABLE price_bars ADD CONSTRAINT task5_reject_nvda CHECK(ticker <> 'NVDA')`).Error; err != nil {
		t.Fatal(err)
	}
	var calls int
	ds := legacySources(t, db, func(*http.Request) (int, string) { calls++; return 200, legacyChart("NVDA", "EQUITY", true) },
		func(*http.Request) (int, string) {
			t.Error("unexpected backup after database failure")
			return 500, `{}`
		}, "test-key")
	record := legacyRun(t, db, ds, "NVDA", legacyMonday)
	if record.OK || calls != 1 || record.Attempts == nil || *record.Attempts != 1 || record.Reason == nil || !strings.Contains(*record.Reason, "task5_reject_nvda") {
		t.Fatalf("calls %d, record %+v", calls, record)
	}
	for _, table := range []string{"price_bars", "md_securities", "md_daily_bars", "md_corporate_actions"} {
		if n := legacyCount(t, db, table); n != 0 {
			t.Errorf("%s: %d rows after failed transaction", table, n)
		}
	}
}

func TestLegacyBacktestReadOnly(t *testing.T) {
	db := dbtest.Migrated(t)
	legacySeedStock(t, db)
	for _, mode := range []string{"yahoo_without_db", "fallback", "unauthorized", "empty", "missing", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			var yahooCalls, backupCalls int
			conn := db
			if mode == "yahoo_without_db" {
				conn = nil
			}
			ds := legacySources(t, conn, func(*http.Request) (int, string) {
				yahooCalls++
				if mode == "yahoo_without_db" {
					return 200, legacyChart("NVDA", "EQUITY", true)
				}
				return 503, `{}`
			}, func(r *http.Request) (int, string) {
				backupCalls++
				if mode == "unauthorized" {
					return 401, `{"message":"test-key"}`
				}
				if path.Base(r.URL.Path) == "prices" {
					if mode == "empty" {
						return 200, `[]`
					}
					if mode == "missing" {
						return 200, `[{"date":"2024-06-07","open":1190,"splitFactor":1,"divCash":0}]`
					}
					if r.URL.Query().Get("endDate") != "2024-06-10" {
						t.Error("Tiingo should request through actual split basis")
					}
				}
				return legacyTiingo(r)
			}, "test-key")
			s := collect.Service{Datasources: func() (collect.Datasources, error) { return ds, nil }}
			ticker := "NVDA"
			if mode == "unknown" {
				ticker = "NOCONFIRM"
			}
			rows, err := s.BacktestBars(context.Background(), ticker, legacyFriday, legacyFriday)
			if mode == "yahoo_without_db" || mode == "fallback" {
				if err != nil || len(rows.Rows) != 1 || rows.Rows[0].Close.String() != "120" || rows.Rows[0].Volume != 1000 ||
					rows.Rows[0].AdjClose.String() != "119.5" || !rows.Rows[0].Date.Equal(legacyFriday) || rows.Foundation != nil {
					t.Fatalf("rows %+v, err %v", rows, err)
				}
			} else if err == nil || strings.Contains(err.Error(), "test-key") {
				t.Fatalf("expected a sanitized error, got %v", err)
			}
			wantYahoo, wantBackup := 3, 2
			switch mode {
			case "yahoo_without_db":
				wantYahoo, wantBackup = 1, 0
			case "unauthorized":
				wantBackup = 1
			case "unknown":
				wantBackup = 0
			}
			if yahooCalls != wantYahoo || backupCalls != wantBackup {
				t.Fatalf("requests: Yahoo %d, Tiingo %d", yahooCalls, backupCalls)
			}
			for _, table := range []string{"price_bars", "md_daily_bars", "md_corporate_actions", "data_fetch_runs"} {
				if n := legacyCount(t, db, table); n != 0 {
					t.Errorf("backtest wrote %s: %d", table, n)
				}
			}
			p, profileErr := repository.LoadProfile(db, legacyNVDA)
			if profileErr != nil || p == nil || p.Source != "sec" || !p.FetchedAt.Equal(legacyFriday) || legacyCount(t, db, "md_securities") != 1 {
				t.Fatalf("backtest changed profile %+v: %v", p, profileErr)
			}
		})
	}
}

func TestLegacySharedWindowAndGaps(t *testing.T) {
	db := dbtest.Migrated(t)
	calls := 0
	ds := legacySources(t, db, func(r *http.Request) (int, string) {
		calls++
		if r.URL.Query().Get("period2") != fmt.Sprint(legacyMonday.AddDate(0, 0, 1).Add(4*time.Hour).Unix()) {
			t.Error("Yahoo should request through the actual local split basis")
		}
		return 200, legacyChart("NVDA", "EQUITY", true)
	}, func(*http.Request) (int, string) { t.Error("unexpected Tiingo request"); return 503, `{}` }, "")
	record := legacyRun(t, db, ds, "NVDA", legacyFriday)
	if calls != 1 || !record.OK || record.Attempts == nil || *record.Attempts != 1 || record.IdentityPending {
		t.Fatalf("requests %d, record %+v", calls, record)
	}
	if legacyCount(t, db, "price_bars") != 1 || legacyCount(t, db, "md_daily_bars") != 1 || legacyCount(t, db, "md_corporate_actions") != 0 {
		t.Fatal("post-window observations entered storage")
	}
	p, err := repository.LoadProfile(db, legacyNVDA)
	if err != nil || p == nil || p.InitialStatus != "partial" || !slices.ContainsFunc(p.InitialGaps, func(g security.Gap) bool { return g.Kind == security.GapBars }) {
		t.Fatalf("missing sessions must stay pending: %+v %v", p, err)
	}
	var close decimal.Decimal
	if err := db.Raw(`SELECT close FROM md_daily_bars WHERE security_id=?`, legacyNVDA.String()).Row().Scan(&close); err != nil || close.String() != "1200" {
		t.Fatalf("restored price %s: %v", close, err)
	}
}

func TestLegacyVerifiedShareClassKeepsDottedTicker(t *testing.T) {
	db := dbtest.Migrated(t)
	id := security.ID{Market: "US", AssetType: "stock", Code: "BRK-B"}
	if err := db.Transaction(func(tx *gorm.DB) error {
		_, err := repository.StoreFoundation(tx, model.Batch{Profile: model.Profile{ID: id, Source: "sec", Exchange: "NYSE", Currency: "USD", FetchedAt: legacyFriday}})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var symbols []string
	ds := legacySources(t, db, func(r *http.Request) (int, string) {
		symbols = append(symbols, path.Base(r.URL.Path))
		return 200, strings.Replace(legacyChart("BRK-B", "EQUITY", false), `"exchangeName":"NMS"`, `"exchangeName":"NYQ"`, 1)
	}, func(*http.Request) (int, string) { t.Error("unexpected backup"); return 500, `{}` }, "test-key")
	r := legacyRun(t, db, ds, "BRK.B", legacyMonday)
	var ticker string
	err := db.Raw(`SELECT DISTINCT ticker FROM price_bars`).Row().Scan(&ticker)
	if !r.OK || r.IdentityPending || !slices.Equal(symbols, []string{"BRK-B"}) || ticker != "BRK.B" || err != nil || legacyCount(t, db, "md_daily_bars") != 2 {
		t.Fatalf("legacy %+v, requested symbols %v, stored ticker %q: %v", r, symbols, ticker, err)
	}
}

func TestLegacyLastDaySplitConflict(t *testing.T) {
	db := dbtest.Migrated(t)
	calls := 0
	ds := legacySources(t, db, func(*http.Request) (int, string) {
		calls++
		if calls == 1 {
			return 200, strings.Replace(legacyChart("NVDA", "EQUITY", false), `"close":[120,123]`, `"close":[120,null]`, 1)
		}
		return 200, legacyChart("NVDA", "EQUITY", true)
	}, func(*http.Request) (int, string) { t.Error("split conflict cannot authorize backup"); return 500, `{}` }, "test-key")
	r := legacyRun(t, db, ds, "NVDA", legacyMonday)
	if r.OK || r.ErrorKind == nil || *r.ErrorKind != string(httpx.Parse) || calls != 2 || r.Attempts == nil || *r.Attempts != 2 ||
		legacyCount(t, db, "price_bars") != 0 || legacyCount(t, db, "md_daily_bars") != 0 || legacyCount(t, db, "md_corporate_actions") != 0 {
		t.Fatalf("conflicting last-day split, chart calls %d: %+v", calls, r)
	}
}

func TestLegacyBackupRetainsYahooIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, yahoo, tiingo string
		priced, conflict    bool
	}{
		{"equivalent_empty", "NMS", "NASDAQ", false, false},
		{"conflicting_empty", "NMS", "NYSE", false, true},
		{"nyse_xngs_prices", "NYQ", "XNGS", true, true},
		{"nyse_xngs_empty", "NYQ", "XNGS", false, true},
		{"nasdaq_xngs_prices", "NMS", "XNGS", true, false},
		{"unmapped_venue_is_conflict", "UNMAPPED", "XNGS", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := dbtest.Migrated(t)
			backupCalls := 0
			ds := legacySources(t, db, func(*http.Request) (int, string) {
				return 200, fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":"NVDA","instrumentType":"EQUITY","exchangeName":%q,"exchangeTimezoneName":"America/New_York","currency":"USD"},"timestamp":[]}],"error":null}}`, tc.yahoo)
			}, func(r *http.Request) (int, string) {
				backupCalls++
				if path.Base(r.URL.Path) == "prices" {
					if tc.priced {
						return 200, legacyTiingoPrices
					}
					return 200, `[]`
				}
				return 200, fmt.Sprintf(`{"ticker":"NVDA","exchangeCode":%q,"startDate":"2024-06-07"}`, tc.tiingo)
			}, "test-key")
			r := legacyRun(t, db, ds, "NVDA", legacyMonday)
			wantKind := httpx.Empty
			if tc.conflict {
				wantKind = httpx.Parse
			}
			wantOK := tc.priced && !tc.conflict
			if r.OK != wantOK || !r.Fallback.Tried || backupCalls != 2 || r.Attempts == nil || *r.Attempts != 3 ||
				r.IdentityPending != tc.conflict || !wantOK && (r.ErrorKind == nil || *r.ErrorKind != string(wantKind)) {
				t.Errorf("backup attempts %d: %+v", backupCalls, r)
			}
			p, err := repository.LoadProfile(db, legacyNVDA)
			wantRows := int64(0)
			if wantOK {
				wantRows = 2
			}
			if err != nil || tc.conflict && p != nil || !tc.conflict && (p == nil || p.Exchange != "NASDAQ" || !wantOK && p.InitialStatus != "pending") ||
				legacyCount(t, db, "price_bars") != wantRows || legacyCount(t, db, "md_daily_bars") != wantRows ||
				(tc.conflict && legacyCount(t, db, "md_corporate_actions") != 0) {
				t.Errorf("profile %+v, err %v", p, err)
			}
		})
	}
}

func TestLegacyFractionalSplitBasisUsesLegacyPrecision(t *testing.T) {
	db := dbtest.Migrated(t)
	chart := strings.Replace(legacyChart("NVDA", "EQUITY", true), `"numerator":10,"denominator":1,"splitRatio":"10:1"`,
		`"numerator":1,"denominator":3,"splitRatio":"1:3"`, 1)
	ds := legacySources(t, db, func(*http.Request) (int, string) { return 200, chart },
		func(*http.Request) (int, string) { t.Error("unexpected Tiingo request"); return 500, `{}` }, "test-key")
	r := legacyRun(t, db, ds, "NVDA", legacyMonday)
	var factor, raw decimal.Decimal
	factorErr := db.Raw(`SELECT split_factor FROM price_bars WHERE price_date=?`, legacyMonday).Row().Scan(&factor)
	rawErr := db.Raw(`SELECT close FROM md_daily_bars WHERE trade_date=?`, legacyFriday).Row().Scan(&raw)
	if !r.OK || factorErr != nil || rawErr != nil || factor.String() != "0.333333" || raw.String() != "40" {
		t.Fatalf("fractional factor %s (%v), raw Friday %s (%v), record %+v", factor, factorErr, raw, rawErr, r)
	}
}

func TestLegacyLastDayValidatesBothProjections(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement string }{
		{"duplicate_quote_without_legacy_row", `"quote":[{`, `"quote":[{},{`},
		{"negative_low_skipped_by_legacy", `"low":[118,120]`, `"low":[118,-1]`},
		{"legitimate_null_close", `"close":[120,123]`, `"close":[120,null]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := dbtest.Migrated(t)
			calls := 0
			ds := legacySources(t, db, func(*http.Request) (int, string) {
				calls++
				chart := legacyChart("NVDA", "EQUITY", false)
				if calls == 1 {
					return 200, strings.Replace(chart, `"close":[120,123]`, `"close":[120,null]`, 1)
				}
				return 200, strings.Replace(chart, tc.old, tc.replacement, 1)
			}, func(*http.Request) (int, string) {
				t.Error("bad or skipped repair cannot authorize Tiingo")
				return 500, `{}`
			}, "test-key")
			r := legacyRun(t, db, ds, "NVDA", legacyMonday)
			repairSkipped := tc.name == "legitimate_null_close"
			wantRows := int64(0)
			if repairSkipped {
				wantRows = 1
			}
			if r.OK != repairSkipped || !repairSkipped && (r.ErrorKind == nil || *r.ErrorKind != string(httpx.Parse)) ||
				calls != 2 || r.Attempts == nil || *r.Attempts != 2 || r.Fallback.Tried ||
				legacyCount(t, db, "price_bars") != wantRows || legacyCount(t, db, "md_daily_bars") != wantRows {
				t.Fatalf("repair result: calls %d, record %+v", calls, r)
			}
		})
	}
}

func TestLegacyInvalidStockRows(t *testing.T) {
	db := dbtest.Migrated(t)
	legacySeedStock(t, db)
	for _, tc := range []struct{ name, old, bad string }{
		{"ohlc", `"low":[118,120]`, `"low":[125,120]`},
		{"volume", `"volume":[1000,1100]`, `"volume":[-1,1100]`},
		{"duplicate_quotes", `"quote":[{`, `"quote":[{},{`},
	} {
		for _, complete := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/complete=%t", tc.name, complete), func(t *testing.T) {
				chart := strings.Replace(legacyChart("NVDA", "EQUITY", true), tc.old, tc.bad, 1)
				if !complete {
					chart = strings.Replace(chart, fmt.Sprintf(`"regularMarketTime":%d`, legacyMonday.Add(14*time.Hour).Unix()), `"regularMarketTime":0`, 1)
				}
				ds := legacySources(t, db, func(*http.Request) (int, string) { return 200, chart },
					func(*http.Request) (int, string) {
						t.Error("invalid stock price cannot authorize backup")
						return 500, `{}`
					}, "test-key")
				rows, err := (collect.Service{Datasources: func() (collect.Datasources, error) { return ds, nil }}).
					BacktestBars(context.Background(), "NVDA", legacyFriday, legacyMonday)
				if kind, _ := httpx.Classify(err); kind != httpx.Parse || len(rows.Rows) != 0 {
					t.Errorf("backtest rows %+v, error %v", rows.Rows, err)
				}
				r := legacyRun(t, db, ds, "NVDA", legacyMonday)
				if r.OK || r.ErrorKind == nil || *r.ErrorKind != string(httpx.Parse) || r.Fallback.Tried ||
					legacyCount(t, db, "price_bars") != 0 || legacyCount(t, db, "md_daily_bars") != 0 {
					t.Errorf("invalid stock collection: %+v", r)
				}
			})
		}
	}
}

func TestLegacyUnverifiedCalendarKeepsPendingProfile(t *testing.T) {
	db := dbtest.Migrated(t)
	chartDay := legacyMonday.AddDate(-2, 0, 0)
	market, err := yahoo.New(yahoo.Options{Foundation: legacyFeed(func(*http.Request) (int, string) {
		stamp := chartDay.Add(14 * time.Hour).Unix()
		return 200, fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":"NVDA","instrumentType":"EQUITY","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","currency":"USD","regularMarketTime":%d},"timestamp":[%d],"indicators":{"quote":[{"open":[119],"high":[122],"low":[118],"close":[120],"volume":[1000]}]}}]}}`, stamp, stamp)
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer market.Close()
	ds := collect.Datasources{LegacyBars: collect.NewLegacyBars(market, collect.LegacyBarsOptions{
		Tiingo:   feed.Options{Now: func() time.Time { return legacyNow }},
		Calendar: security.Calendar{Market: "US", Location: "America/New_York", Close: "16:00", ValidFrom: legacyFriday, ValidTo: legacyMonday},
	})}
	r := legacyRun(t, db, ds, "NVDA", chartDay)
	p, err := repository.LoadProfile(db, legacyNVDA)
	if !r.OK || legacyCount(t, db, "price_bars") != 1 || legacyCount(t, db, "md_daily_bars") != 0 ||
		legacyCount(t, db, "md_corporate_actions") != 0 || err != nil || p == nil || p.InitialStatus != "pending" ||
		!slices.ContainsFunc(p.InitialGaps, func(g security.Gap) bool { return g.Kind == security.GapCalendar }) {
		t.Fatalf("legacy %+v, profile %+v, err %v", r, p, err)
	}
}

func TestLegacyProfileOnlyAndMissingStock(t *testing.T) {
	db := dbtest.Migrated(t)
	for _, tc := range []struct{ symbol, kind string }{{"NVDA", "EQUITY"}, {"MISSING", ""}} {
		t.Run(tc.symbol, func(t *testing.T) {
			ds := legacySources(t, db, func(*http.Request) (int, string) {
				if tc.kind == "" {
					return 200, `{"chart":{"result":null,"error":{"code":"Not Found"}}}`
				}
				body := fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":%q,"instrumentType":%q,"exchangeName":"NMS","exchangeTimezoneName":"America/New_York","currency":"USD"},"timestamp":[]}],"error":null}}`, tc.symbol, tc.kind)
				return 200, body
			}, func(*http.Request) (int, string) { t.Error("no key means no Tiingo"); return 500, `{}` }, "")
			r := legacyRun(t, db, ds, tc.symbol, legacyMonday)
			if r.OK || r.ErrorKind == nil || *r.ErrorKind != string(httpx.Empty) || r.IdentityPending != (tc.kind == "") {
				t.Fatalf("incorrect price/identity status: %+v", r)
			}
			id := legacyNVDA
			id.Code = tc.symbol
			p, err := repository.LoadProfile(db, id)
			if err != nil || (p != nil) != (tc.kind != "") || p != nil && p.InitialStatus != "pending" {
				t.Fatalf("profile: %+v %v", p, err)
			}
		})
	}
	if legacyCount(t, db, "price_bars") != 0 || legacyCount(t, db, "md_daily_bars") != 0 {
		t.Fatal("stored nonexistent prices")
	}
}
