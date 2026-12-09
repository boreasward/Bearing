package repository_test

// One disposable schema per test, migrated with the repository's backend/migrations/. Each case writes a batch twice and checks
// what Python's data/repo.py would have done.

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

func open(t *testing.T) *gorm.DB {
	t.Helper()
	conn, _ := dbtest.Schema(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, cfg.MigrationsDir, true); err != nil {
		t.Fatal(err)
	}
	return conn
}

var now = time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }

func day(n int) time.Time { return time.Date(2026, 12, n, 0, 0, 0, 0, time.UTC) }

func at(n int) *time.Time { t := time.Date(2026, 12, n, 15, 0, 0, 0, time.UTC); return &t }

func sp(s string) *string { return &s }

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func eq(t *testing.T, got, want any) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// column reads the first column of every row as text.
func column(t *testing.T, conn *gorm.DB, query string) string {
	t.Helper()
	var out []string
	if err := conn.Raw(query).Scan(&out).Error; err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, " | ")
}

func bar(n int, close, adj string, volume int64) model.Bar {
	return model.Bar{Date: day(n), Open: d("10"), High: d("11"), Low: d("9"), Close: d(close), AdjClose: d(adj),
		Volume: volume, SplitFactor: d("1.000000")}
}

func TestBarsAppendARevisionOnlyWhenValuesDiffer(t *testing.T) {
	conn := open(t)
	store := func(rows ...model.Bar) model.BarCounts {
		return must[model.BarCounts](t)(repository.StoreBars(conn, "nvda", rows, now, "yfinance"))
	}
	eq(t, store(bar(1, "10.5", "100", 5), bar(2, "10.5", "100", 5)), model.BarCounts{Inserted: 2})
	eq(t, store(bar(1, "10.500000", "100.000", 5), bar(2, "10.5", "100", 5)), model.BarCounts{Unchanged: 2})
	eq(t, store(bar(1, "10.5", "100.000100", 5)), model.BarCounts{Unchanged: 1}) // 1e-6 relative: Python's own rule
	eq(t, store(bar(1, "10.5", "100.000101", 5)), model.BarCounts{Inserted: 1})
	eq(t, store(bar(1, "10.6", "100.000101", 5)), model.BarCounts{Inserted: 1})
	eq(t, store(bar(2, "10.5", "100", 6)), model.BarCounts{Inserted: 1})
	eq(t, column(t, conn, `SELECT concat_ws(' ', ticker, price_date, revision, close, adj_close, volume, source)
		FROM price_bars ORDER BY price_date, revision`),
		"NVDA 2026-12-01 1 10.500000 100.000000 5 yfinance | NVDA 2026-12-01 2 10.500000 100.000101 5 yfinance | "+
			"NVDA 2026-12-01 3 10.600000 100.000101 5 yfinance | NVDA 2026-12-02 1 10.500000 100.000000 5 yfinance | "+
			"NVDA 2026-12-02 2 10.500000 100.000000 6 yfinance")

	latest := must[map[string]time.Time](t)(repository.LatestBarDates(conn, []string{"NVDA", "AAPL"}, now))
	eq(t, len(latest), 1)
	eq(t, latest["NVDA"].Format(time.DateOnly), "2026-12-02")
	eq(t, len(must[map[string]time.Time](t)(repository.LatestBarDates(conn, []string{"NVDA"}, now.Add(-time.Hour)))), 0)

	split := bar(3, "5", "5", 10)
	split.SplitFactor = d("2")
	store(split)
	events := must[[]model.Split](t)(repository.SplitEvents(conn, "nvda"))
	eq(t, []any{len(events), events[0].Date.Format(time.DateOnly), events[0].Factor}, []any{1, "2026-12-03", "2"})
	eq(t, len(must[[]time.Time](t)(repository.BarDatesBefore(conn, "nvda", day(3)))), 2)
	oldest := must[*model.Bar](t)(repository.OldestStoredBar(conn, "nvda", []time.Time{day(9), day(2), day(1)}))
	eq(t, []any{oldest.Date.Format(time.DateOnly), oldest.Close, oldest.Volume}, []any{"2026-12-01", "10.6", 5})
	eq(t, must[*model.Bar](t)(repository.OldestStoredBar(conn, "nvda", []time.Time{day(9)})) == nil, true)
}

func TestNewsKeepsTheFirstSighting(t *testing.T) {
	conn := open(t)
	published := time.Date(2026, 12, 4, 13, 0, 0, 0, time.UTC)
	first := model.NewsItem{Source: "yfinance", Title: "NVDA “beats”", URL: "https://example.test/n", PublishedAt: &published,
		Tickers: []string{"nvda"}}
	undated := model.NewsItem{Source: "yfinance", Title: "t", URL: "https://example.test/u", Publisher: sp("Reuters"),
		Tickers: []string{"NVDA"}}
	counts := must[model.NewsCounts](t)(repository.StoreNews(conn, []model.NewsItem{first, undated}, now))
	eq(t, counts, model.NewsCounts{Inserted: 2})
	again := first
	again.Title, again.Tickers = "retitled", []string{"NVDA", "AMD"}
	counts = must[model.NewsCounts](t)(repository.StoreNews(conn, []model.NewsItem{again}, now.Add(time.Hour)))
	eq(t, counts, model.NewsCounts{Existing: 1})
	eq(t, column(t, conn, `SELECT concat_ws(' ', title, content_hash, fetched_at = '2026-12-07T01:00:00Z') FROM news_items ORDER BY id`),
		"NVDA “beats” e13e39fde45bd8ed5512bdc118d27d03f0b0d020996d26928c9333f9e941d7ff t | "+
			"t 724d372ede6365d20e8bc4b1a09040ff560b5478d27d29e013fd153f8abbe11d t")
	eq(t, column(t, conn, `SELECT ticker FROM news_item_tickers ORDER BY news_item_id, ticker`), "AMD | NVDA | NVDA")

	latest := must[map[string]time.Time](t)(repository.LatestNewsAt(conn, []string{"NVDA", "AMD"}, now))
	eq(t, latest["NVDA"].UTC().Format(time.RFC3339), "2026-12-07T01:00:00Z") // the undated item counts at its fetch
	eq(t, latest["AMD"].UTC().Format(time.RFC3339), "2026-12-04T13:00:00Z")
}

func TestEarningsAppendOnlyWhenTheAnswerChanges(t *testing.T) {
	conn := open(t)
	store := func(row model.Earnings, when time.Time) string {
		saved := must[model.EarningsStored](t)(repository.StoreEarnings(conn, "nvda", row, when, "yfinance"))
		return saved.Status
	}
	known := model.Earnings{Status: "known", Date: at(20)}
	known.Date = &[]time.Time{day(20)}[0]
	eq(t, store(known, now), "inserted")
	eq(t, store(known, now.Add(time.Hour)), "unchanged")
	moved := model.Earnings{Status: "known", Date: &[]time.Time{day(21)}[0]}
	eq(t, store(moved, now.Add(2*time.Hour)), "inserted")
	eq(t, store(model.Earnings{Status: "unknown"}, now.Add(3*time.Hour)), "inserted")
	eq(t, store(model.Earnings{Status: "unknown"}, now.Add(4*time.Hour)), "unchanged")
	latest := must[*model.Earnings](t)(repository.LatestEarnings(conn, "NVDA", now.Add(2*time.Hour)))
	eq(t, []any{latest.Status, latest.Date.Format(time.DateOnly), latest.ID != ""}, []any{"known", "2026-12-21", true})
	eq(t, must[*model.Earnings](t)(repository.LatestEarnings(conn, "NVDA", now.Add(-time.Hour))) == nil, true)
}

func TestMacroAppendsARevisionForANewValue(t *testing.T) {
	conn := open(t)
	store := func(rows ...model.Macro) model.BarCounts {
		return must[model.BarCounts](t)(repository.StoreMacro(conn, "DGS10", rows, now))
	}
	eq(t, store(model.Macro{Date: day(1), Value: d("4.10")}), model.BarCounts{Inserted: 1})
	eq(t, store(model.Macro{Date: day(1), Value: d("4.100000")}), model.BarCounts{Unchanged: 1})
	eq(t, store(model.Macro{Date: day(1), Value: d("4.2")}, model.Macro{Date: day(2), Value: d("4.3")}), model.BarCounts{Inserted: 2})
	eq(t, column(t, conn, `SELECT concat_ws(' ', obs_date, value) FROM macro_observations ORDER BY id`),
		"2026-12-01 4.100000 | 2026-12-01 4.200000 | 2026-12-02 4.300000")
	latest := must[map[string]time.Time](t)(repository.LatestMacroDates(conn, []string{"DGS10", "T10Y2Y"}, now))
	eq(t, []any{len(latest), latest["DGS10"].Format(time.DateOnly)}, []any{1, "2026-12-02"})
}

func filing(accession string) model.FilingText {
	return model.FilingText{Form: "10-Q", FilingDate: day(3), AccessionNumber: accession, PrimaryDocument: "a.htm",
		Path: "/data/" + accession, EdgarURL: "https://example.test/" + accession, AcceptedAt: at(3),
		Items: []string{"2.02", `9.01,"x"`}, Downloaded: true,
		Analysis: map[string]any{"kind": "quarterly", "sources": []any{
			map[string]any{"url": "https://example.test/doc", "sha256": "abc", "path": "/data/a.htm"}}}}
}

func TestFilingTextsIndexOnceAndKeepOneObservation(t *testing.T) {
	conn := open(t)
	store := func(f model.FilingText) model.ObservationCounts {
		return must[model.ObservationCounts](t)(repository.StoreFilingTexts(conn, "nvda", []model.FilingText{f}, now))
	}
	counts := store(filing("0001-26-1"))
	eq(t, []any{counts.Inserted, counts.Existing, counts.DownloadedDocuments, counts.Latest.UTC().Format(time.RFC3339)},
		[]any{1, 0, 1, "2026-12-03T15:00:00Z"})
	again := filing("0001-26-1")
	again.Downloaded = false
	counts = store(again)
	eq(t, []any{counts.Inserted, counts.Existing, counts.DownloadedDocuments}, []any{0, 1, 0})
	eq(t, column(t, conn, `SELECT concat_ws(' ', ticker, form, array_to_string(items, ';')) FROM filings`),
		`NVDA 10-Q 2.02;9.01,"x"`)
	eq(t, column(t, conn, `SELECT concat_ws(' ', security_id, dataset, natural_key, source_hash, payload->>'filing_date',
		payload->'snapshots'->0->>'snapshot_path', payload->'limitations') FROM us_research_observations`),
		"US:stock:NVDA filings 0001-26-1 abc 2026-12-03 /data/a.htm []")

	paths := must[map[string]string](t)(repository.IndexedFilingPaths(conn, "NVDA"))
	eq(t, paths["0001-26-1"], "/data/0001-26-1")
	sources := must[map[string][]any](t)(repository.FilingAnalysisSources(conn, "NVDA"))
	eq(t, len(sources["0001-26-1"]), 1)
	dates := must[map[string]time.Time](t)(repository.LatestTextFilingDates(conn, []string{"NVDA"}, now))
	eq(t, dates["NVDA"].UTC().Format(time.RFC3339), "2026-12-03T15:00:00Z")
	filingDates := must[map[string]time.Time](t)(repository.LatestFilingDates(conn, []string{"NVDA"}, time.Now()))
	eq(t, filingDates["NVDA"].Format(time.DateOnly), "2026-12-03")

	unknown := filing("0001-26-2")
	unknown.AcceptedAt, unknown.Items = nil, nil
	store(unknown)
	eq(t, column(t, conn, `SELECT payload->'limitations'->>0 FROM us_research_observations WHERE natural_key = '0001-26-2'`),
		"SEC接受时间未知；不以申报日推定披露时刻")
	filled := must[int64](t)(repository.FillFilingAcceptance(conn, []model.FilingMeta{
		{AccessionNumber: "0001-26-2", AcceptedAt: at(4), Items: []string{"8.01"}},
		{AccessionNumber: "0001-26-1", AcceptedAt: at(9), Items: []string{"other"}},
		{AccessionNumber: "0001-26-2"}, {AcceptedAt: at(4)},
	}))
	eq(t, filled, 1)
	eq(t, column(t, conn, `SELECT concat_ws(' ', accession_number, to_char(accepted_at AT TIME ZONE 'UTC', 'DD'),
		array_to_string(items, ';')) FROM filings ORDER BY accession_number`),
		`0001-26-1 03 2.02;9.01,"x" | 0001-26-2 04 8.01`)
}

func TestSectorClassifications(t *testing.T) {
	conn := open(t)
	id := must[int64](t)(repository.InsertSector(conn, model.Sector{Ticker: "nvda", SIC: sp("3674"), Group: sp("电子"),
		Source: "sec", FetchedAt: now}))
	eq(t, id > 0, true)
	must[int64](t)(repository.InsertSector(conn, model.Sector{Ticker: "nvda", Source: "sec", FetchedAt: now.Add(time.Hour)}))
	got := must[map[string]model.Sector](t)(repository.LatestSectors(conn, []string{"nvda", "amd"}, now))
	eq(t, []any{len(got), *got["NVDA"].SIC, *got["NVDA"].Group, got["NVDA"].SICDescription == nil},
		[]any{1, "3674", "电子", true})
	got = must[map[string]model.Sector](t)(repository.LatestSectors(conn, []string{"NVDA"}, now.Add(time.Hour)))
	eq(t, got["NVDA"].SIC == nil, true)
}

func observation(value any, hash string) model.Observation {
	return model.Observation{NaturalKey: "k", DisclosedAt: "2026-10-01", SourceURL: sp("https://example.test/a"),
		SourceHash: sp(hash), Payload: map[string]any{"id": "adapter-hash", "metric": "revenue", "value": value,
			"unit": "USD", "end": "2026-09-30", "source_url": "https://example.test/a", "source_hash": hash,
			"collected_at": "2026-10-01T00:00:00+00:00", "conflicts": []any{map[string]any{"value": 1.5, "source_hash": "zz"}}}}
}

func TestObservationsKeepEconomicRevisions(t *testing.T) {
	conn := open(t)
	store := func(row model.Observation, when time.Time) model.ObservationCounts {
		return must[model.ObservationCounts](t)(repository.StoreObservationRows(conn, "US:stock:NVDA", "financials",
			[]model.Observation{row}, when))
	}
	first := store(observation(1500000000, "h1"), now)
	eq(t, []any{first.Inserted, first.Existing, first.Latest.UTC().Format(time.RFC3339)}, []any{1, 0, "2026-10-01T00:00:00Z"})
	// The same content hash Python computes, so either implementation recognises the other's rows.
	eq(t, column(t, conn, `SELECT concat_ws(' ', content_hash, revision) FROM us_research_observations`),
		"15253e001007b6be3095f89ba37b4044cf9003e0fd85179f3b5b5ecd9246521b "+
			"9b3baf28f70354e27e4c8aac4e0e3e6eb09d530ee4e5aa9b79076f5daa9f273c")
	later := store(observation(1500000000, "h2"), now.Add(time.Hour)) // acquisition metadata only
	eq(t, []int{later.Inserted, later.Existing}, []int{0, 1})
	eq(t, column(t, conn, `SELECT concat_ws(' ', source_hash, payload ? 'id', last_seen_at > first_seen_at)
		FROM us_research_observations`), "h1 f t")
	changed := store(observation(1600000000, "h3"), now.Add(2*time.Hour))
	eq(t, []int{changed.Inserted, changed.Existing}, []int{1, 0})
	eq(t, column(t, conn, `SELECT count(*) FROM us_research_observations`), "2")

	dates := must[map[string]time.Time](t)(repository.LatestObservationDates(conn, []string{"NVDA"}, "financials", now))
	eq(t, dates["NVDA"].UTC().Format(time.RFC3339), "2026-10-01T00:00:00Z")

	undated := observation(1500000000, "h1")
	undated.DisclosedAt, undated.NaturalKey = nil, "undated"
	eq(t, store(undated, now).Latest == nil, true)
	eq(t, column(t, conn, `SELECT content_hash FROM us_research_observations WHERE natural_key = 'undated'`),
		"2b1fa27356ae0c92df7d5ecd27a110200b287d0df275735937ef21d843800ccb")

	guidance := model.Observation{NaturalKey: "g", Payload: map[string]any{"text": "x", "source_url": "u",
		"collected_at": "c", "revision": "r"}}
	must[model.ObservationCounts](t)(repository.StoreObservationRows(conn, "US:stock:NVDA", "guidance",
		[]model.Observation{guidance}, now))
	eq(t, column(t, conn, `SELECT content_hash FROM us_research_observations WHERE dataset = 'guidance'`),
		"03f5c320933c577f0b468bb6b7b59bb185fa48f97b06eec15fa8c1ab50efe67a")
}

func TestCollectionStateKeepsTheLastSuccess(t *testing.T) {
	conn := open(t)
	save := func(state model.CollectionState) {
		if err := repository.SaveCollectionState(conn, "US:stock:NVDA", "financials", state, now); err != nil {
			t.Fatal(err)
		}
	}
	read := `SELECT concat_ws(' ', status, row_count, coalesce(error, '-'), details, last_success_details,
		succeeded_at IS NOT NULL) FROM us_research_collection_state`
	save(model.CollectionState{Status: "ready", Count: 7, Details: map[string]any{"a": 1}})
	eq(t, column(t, conn, read), `ready 7 - {"a": 1} {"a": 1} t`)
	save(model.CollectionState{Status: "failed", Error: sp("boom"), Details: map[string]any{"b": 2}})
	eq(t, column(t, conn, read), `failed 7 boom {"b": 2} {"a": 1} t`)
}

func TestInsertFetchRunWritesEveryColumn(t *testing.T) {
	conn := open(t)
	row := model.FetchRun{Family: "bars", Job: "daily", Trigger: "scheduled", RunID: sp("r1"), Scope: "ticker",
		Ticker: sp("NVDA"), Session: &[]time.Time{day(4)}[0], Status: "partial", TargetCount: 2, OKCount: 1,
		Failures: []model.Failure{{Target: "AMD", Reason: "empty <x>"}}, Detail: map[string]any{"policy": "fetch-1"},
		StartedAt: now, FinishedAt: now.Add(time.Minute)}
	saved := must[model.FetchRun](t)(repository.InsertFetchRun(conn, row))
	eq(t, []any{saved.ID > 0, !saved.CreatedAt.IsZero(), saved.Family}, []any{true, true, "bars"})
	eq(t, column(t, conn, `SELECT concat_ws(' ', family, job, trigger, run_id, scope, ticker, session, status, target_count,
		ok_count, failures, detail, finished_at - started_at) FROM data_fetch_runs`),
		`bars daily scheduled r1 ticker NVDA 2026-12-04 partial 2 1 [{"reason": "empty <x>", "target": "AMD"}] `+
			`{"policy": "fetch-1"} 00:01:00`)
	empty := must[model.FetchRun](t)(repository.InsertFetchRun(conn, model.FetchRun{Family: "fred", Job: "daily",
		Trigger: "manual_batch", Scope: "family", Status: "skipped", StartedAt: now, FinishedAt: now}))
	eq(t, column(t, conn, fmt.Sprintf(`SELECT concat_ws(' ', failures, detail, run_id IS NULL, session IS NULL)
		FROM data_fetch_runs WHERE id = %d`, empty.ID)), `[] {} t t`)
}
