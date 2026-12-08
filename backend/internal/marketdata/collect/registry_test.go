package collect_test

// RunAdapter against fake sources: no database, the transaction only counts the stores.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

var (
	session = time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	now     = time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)
)

func deps() collect.Deps {
	return collect.Deps{
		Transaction: func(_ context.Context, fn func(*gorm.DB) error) error { return fn(nil) },
		Sleep:       func(time.Duration) {},
		Clock:       func() time.Time { return now },
	}
}

// script answers a target with the listed error, or with one row.
func script(id string, failures map[string]error, calls *[]string) collect.Source {
	var mu sync.Mutex
	return collect.Source{ID: id, Policy: httpx.Once(), Fetch: func(_ context.Context, r collect.Request) (collect.Output, error) {
		mu.Lock()
		defer mu.Unlock()
		if calls != nil {
			*calls = append(*calls, id+":"+r.Target)
		}
		if err := failures[r.Target]; err != nil {
			return collect.Output{}, err
		}
		return collect.Output{Rows: []string{r.Target}}, nil
	}}
}

func storeOne(_ *gorm.DB, target, source string, _ any, _ time.Time) (collect.Receipt, error) {
	latest := "2026-12-04"
	return collect.Receipt{Inserted: 1, Latest: &latest}, nil
}

func adapter(id string, sources ...collect.Source) collect.Adapter {
	return collect.Adapter{ID: id, Kind: "fetched", Lock: true, Sources: sources, Store: storeOne}
}

func run(t *testing.T, a collect.Adapter, targets []string, change func(*collect.RunOptions)) *collect.Tally {
	t.Helper()
	opts := collect.RunOptions{Scope: "daily", Trigger: "scheduled", Session: session, Now: now, Deps: deps(),
		BackupSources: true}
	if change != nil {
		change(&opts)
	}
	tally, err := collect.RunAdapter(context.Background(), a, targets, opts)
	if err != nil {
		t.Fatal(err)
	}
	return tally
}

// line renders one record: target ok source attempts kind fallback.
func line(r collect.Record) string {
	text := func(p *string) string {
		if p == nil {
			return "-"
		}
		return *p
	}
	n := 0
	if r.Attempts != nil {
		n = *r.Attempts
	}
	return fmt.Sprintf("%s %t %s %d %s %t:%s", r.Target, r.OK, text(r.SourceUsed), n, text(r.ErrorKind),
		r.Fallback.Tried, text(r.Fallback.Reason))
}

func lines(tally *collect.Tally, targets ...string) string {
	var out []string
	for _, target := range targets {
		out = append(out, line(tally.RecordFor(target)))
	}
	return strings.Join(out, "\n")
}

func TestBackupSourceOnlyForFallbackKinds(t *testing.T) {
	var calls []string
	primary := script("yfinance", map[string]error{
		"B": httpx.NewError("no answer", httpx.Empty),
		"C": httpx.NewError("bad shape", httpx.Parse),
		"D": httpx.NewError("still nothing", httpx.Empty),
	}, &calls)
	backup := script("nasdaq", map[string]error{"D": httpx.NewError("unknown", httpx.Empty)}, &calls)
	a := adapter("earnings", primary, backup)

	tally := run(t, a, []string{"A", "B", "A", "C", "D"}, nil)
	want := "A true yfinance 1 - false:-\n" +
		"B true nasdaq 2 - true:no answer\n" +
		"C false - 1 parse false:-\n" +
		"D false - 2 empty true:still nothing"
	if got := lines(tally, "A", "B", "C", "D"); got != want {
		t.Errorf("records:\n%s\nwant:\n%s", got, want)
	}
	// the stored reason is the primary's, the backup's attempt is only counted
	if reason := tally.RecordFor("D").Reason; reason == nil || *reason != "still nothing" {
		t.Errorf("reason: %v", reason)
	}
	wantCalls := "yfinance:A yfinance:B nasdaq:B yfinance:C yfinance:D nasdaq:D"
	if got := strings.Join(calls, " "); got != wantCalls {
		t.Errorf("calls: %s", got)
	}

	calls = nil
	off := run(t, a, []string{"B"}, func(o *collect.RunOptions) { o.BackupSources = false })
	if got := lines(off, "B"); got != "B false - 1 empty false:-" {
		t.Errorf("without backups: %s", got)
	}
	if got := strings.Join(calls, " "); got != "yfinance:B" {
		t.Errorf("calls: %s", got)
	}
	row := off.Row(collect.RowParams{Trigger: "scheduled", Scope: "daily"})
	if row.Detail["scope"] != "daily" || row.Detail["trigger"] != "scheduled" || row.Detail["run_id"] != (*string)(nil) {
		t.Errorf("detail: %v", row.Detail)
	}
}

func TestInnerAttemptsReplaceTheOuterOne(t *testing.T) {
	a := adapter("earnings", collect.Source{ID: "yfinance", Policy: httpx.Once(),
		Fetch: func(context.Context, collect.Request) (collect.Output, error) {
			return collect.Output{Rows: []string{}, Inner: &collect.Inner{ElapsedMS: 70, Attempts: []httpx.Attempt{
				{N: 1, Kind: httpx.Timeout}, {N: 2, Status: 200}}}}, nil
		}})
	record := run(t, a, []string{"A"}, nil).RecordFor("A")
	if *record.Attempts != 2 || *record.ElapsedMS != 70 || *record.HTTPStatus != 200 {
		t.Errorf("record: %s", line(record))
	}
}

func TestStoreFailureIsFinal(t *testing.T) {
	var calls []string
	a := adapter("earnings", script("yfinance", nil, &calls), script("nasdaq", nil, &calls))
	a.Store = func(*gorm.DB, string, string, any, time.Time) (collect.Receipt, error) {
		return collect.Receipt{}, errors.New("duplicate key value")
	}
	tally := run(t, a, []string{"A"}, nil)
	if got := lines(tally, "A"); got != "A false yfinance 1 other false:-" {
		t.Errorf("record: %s", got)
	}
	if got := strings.Join(calls, " "); got != "yfinance:A" {
		t.Errorf("calls: %s", got)
	}
}

func TestPanicIsThatTargetsFailure(t *testing.T) {
	a := adapter("bars", collect.Source{ID: "yfinance", Policy: httpx.Once(),
		Fetch: func(_ context.Context, r collect.Request) (collect.Output, error) {
			if r.Target == "A" {
				panic("boom")
			}
			return collect.Output{}, nil
		}})
	tally := run(t, a, []string{"A", "B"}, func(o *collect.RunOptions) { o.Workers = 2 })
	if tally.RecordFor("A").OK || !tally.RecordFor("B").OK {
		t.Errorf("records:\n%s", lines(tally, "A", "B"))
	}
}

func TestUnavailableDatabaseStopsTheRun(t *testing.T) {
	for _, workers := range []int{1, 3} {
		o := collect.RunOptions{Deps: deps(), Workers: workers}
		o.Deps.Transaction = func(context.Context, func(*gorm.DB) error) error {
			return &collect.UnavailableError{Reason: "数据库不可达"}
		}
		_, err := collect.RunAdapter(context.Background(), adapter("bars", script("yfinance", nil, nil)),
			[]string{"A", "B", "C", "D"}, o)
		var unavailable *collect.UnavailableError
		if !errors.As(err, &unavailable) {
			t.Errorf("workers %d: err = %v", workers, err)
		}
	}
}

func TestWorkersBookInInputOrderAndStopAtTheWholeCallFailure(t *testing.T) {
	var mu sync.Mutex
	started := map[string]bool{}
	release := make(chan struct{})
	a := adapter("sec_filings", collect.Source{ID: "sec", Policy: httpx.Once(),
		Fetch: func(_ context.Context, r collect.Request) (collect.Output, error) {
			mu.Lock()
			started[r.Target] = true
			mu.Unlock()
			switch r.Target {
			case "A":
				<-release // finishes last, is booked first
			case "B":
				close(release)
			case "C":
				return collect.Output{}, &httpx.Error{Message: "directory down", Kind: httpx.HTTP5xx, Status: 503,
					Target: "sec:company_tickers", Attempts: []httpx.Attempt{{N: 1, Kind: httpx.HTTP5xx, Status: 503}}}
			case "D", "E", "F", "G", "H":
				// slower than C, or the other worker could be through all of them before C has returned at all
				time.Sleep(50 * time.Millisecond)
			}
			return collect.Output{Rows: []string{r.Target}}, nil
		}})
	// a Fetch error keeps the target it names, so the whole-call failure is recognised
	var booked []string
	tally := run(t, a, []string{"A", "B", "C", "D", "E", "F", "G", "H"}, func(o *collect.RunOptions) {
		o.Workers = 2
		o.WholeCallTarget = "sec:company_tickers"
		o.Observe = func(target, source string, _ any, receipt collect.Receipt) {
			booked = append(booked, target+"/"+source)
		}
	})
	if got := strings.Join(booked, " "); got != "A/sec B/sec" {
		t.Errorf("booked: %s", got)
	}
	row := tally.Row(collect.RowParams{Trigger: "scheduled", Scope: "daily"})
	if row.OKCount != 2 || row.TargetCount != 8 || row.Status != "partial" {
		t.Errorf("row: %d/%d %s", row.OKCount, row.TargetCount, row.Status)
	}
	if got := fmt.Sprint(row.Failures); got != "[{* directory down}]" {
		t.Errorf("failures: %s", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if started["H"] {
		t.Error("targets after the whole-call failure must not all be started")
	}
}

func TestUniverseRunNotesTheRange(t *testing.T) {
	a := adapter("universe", collect.Source{ID: "file", Policy: httpx.Once(),
		Fetch: func(context.Context, collect.Request) (collect.Output, error) {
			return collect.Output{Rows: collect.UniverseRange{Name: "nasdaq100", AsOf: session.AddDate(0, 0, -121),
				Tickers: []string{"AAPL", "MSFT"}}}, nil
		}})
	detail := run(t, a, []string{"nasdaq100"}, nil).Detail
	want := "nasdaq100 2026-08-05 2 true"
	if got := fmt.Sprint(detail["name"], " ", detail["as_of"], " ", detail["tickers"], " ", detail["stale"]); got != want {
		t.Errorf("detail: %s, want %s", got, want)
	}
}

func TestFredWithoutKeyIsSkipped(t *testing.T) {
	var calls []string
	tally := run(t, adapter("fred", script("fred", nil, &calls)), []string{"BAMLH0A0HYM2", "T10Y2Y"}, nil)
	row := tally.Row(collect.RowParams{Trigger: "scheduled", Scope: "daily"})
	if row.Status != "skipped" || row.Detail["reason"] != "FRED_API_KEY 未配置" || len(calls) != 0 {
		t.Errorf("row: %s %v calls %v", row.Status, row.Detail["reason"], calls)
	}
	if got := lines(tally, "T10Y2Y"); got != "T10Y2Y false - 0 other false:-" {
		t.Errorf("record: %s", got)
	}
	with := run(t, adapter("fred", script("fred", nil, &calls)), []string{"T10Y2Y"},
		func(o *collect.RunOptions) { o.Deps.FREDAPIKey = "k" })
	if !with.RecordFor("T10Y2Y").OK {
		t.Error("with a key it fetches")
	}
}

func TestRegistryOrderAndFlags(t *testing.T) {
	var ids, locked []string
	for _, a := range collect.Registry(collect.Datasources{}) {
		ids = append(ids, a.ID)
		if a.Kind == "fetched" && a.Lock {
			locked = append(locked, a.ID)
		}
	}
	want := "bars news sec_filings earnings fred universe fundamentals sec_text sector"
	if got := strings.Join(ids, " "); got != want {
		t.Errorf("order: %s", got)
	}
	if got := strings.Join(locked, " "); got != strings.Replace(want, " universe", "", 1) {
		t.Errorf("locked: %s", got)
	}
}
