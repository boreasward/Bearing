// Package collect runs the data families: it asks each adapter's datasource, stores through the repository and books
// every target into data_fetch_runs (data/registry.py, facts/collect.py).
package collect

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/fred"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// historyDays is how many calendar days a daily fetch covers: MA200 plus look-backs.
const historyDays = 420

// universeStaleDays is how old the range file may be before the run notes it.
const universeStaleDays = 120

// Request is one target's fetch.
type Request struct {
	Target              string
	Session, Start, End time.Time
	Now                 time.Time
	runID               string
	disableBackup       bool
}

// Inner are the attempts of a source that made its own requests under fetch-1; they replace the outer attempt.
type Inner struct {
	Attempts  []httpx.Attempt
	ElapsedMS int
}

// Output is what a source fetched; Rows is the adapter's own type, handed to its Store.
type Output struct {
	Rows  any
	Inner *Inner
}

// Source is one place an adapter can ask.
type Source struct {
	ID         string
	Policy     httpx.Policy
	Fetch      func(context.Context, Request) (Output, error)
	legacyBars bool // bars fetch owns its retry policy and returns the physical attempts with its rows
}

// Receipt is what a store wrote; Latest is ISO text.
type Receipt struct {
	Inserted, Existing int
	Latest             *string
}

// Adapter is one data family: where it is asked and how the answer is stored. The first source is the primary; the
// others are tried only for the primary failures in FallbackKinds (nil = defaultFallbackKinds).
type Adapter struct {
	ID            string
	Table         string
	Kind          string // fetched / manual
	PerTicker     bool
	Lock          bool
	Sources       []Source
	FallbackKinds []httpx.Kind
	Store         storeFunc
}

type storeFunc = func(tx *gorm.DB, target, sourceID string, rows any, now time.Time) (Receipt, error)

var defaultFallbackKinds = []httpx.Kind{httpx.Timeout, httpx.Network, httpx.HTTP5xx, httpx.HTTP429, httpx.Empty}

// UniverseRange is the universe adapter's rows: the hand-maintained ticker list.
type UniverseRange struct {
	Name    string
	AsOf    time.Time
	Source  string
	Tickers []string
}

// Datasources are the outside world the adapters ask.
type Datasources struct {
	Bars       BarSource
	LegacyBars LegacyBarSource
	StoredBars storedBarsReader
	News       NewsSource
	Calendar   CalendarSource
	Nasdaq     NasdaqSource
	Universe   func() (UniverseRange, error)
	// SEC is one source per collection run: its ticker directory and its failure are shared by the SEC families.
	SEC          *sec.Edgar
	SectorGroups func() (groups, overrides map[string]*string, err error)
	Texts        TextSettings
	FRED         *fred.Client
	Sleep        func(time.Duration) // between the retries a source makes itself
}

// Registry is every family in the order of data/registry.py.
func Registry(ds Datasources) []Adapter {
	fetched := func(id, table string, perTicker bool, store storeFunc, sources ...Source) Adapter {
		return Adapter{ID: id, Table: table, Kind: "fetched", PerTicker: perTicker, Lock: true, Store: store,
			Sources: sources}
	}
	return []Adapter{
		fetched("bars", "price_bars", true, storeBars,
			Source{ID: "yfinance", Policy: httpx.Default(), Fetch: fetchBars(ds), legacyBars: ds.LegacyBars != nil}),
		fetched("news", "news_items", true, storeNews,
			Source{ID: "yfinance", Policy: httpx.Default(), Fetch: fetchNews(ds)}),
		fetched("sec_filings", "filings + news_items(sec_8k)", true, storeSECFilings,
			Source{ID: "sec", Policy: httpx.Once(), Fetch: fetchSECFilings(ds)}),
		fetched("earnings", "earnings_dates", true, storeEarnings,
			Source{ID: "yfinance", Policy: httpx.Once(), Fetch: fetchCalendar(ds)},
			Source{ID: "nasdaq", Policy: httpx.Once(), Fetch: fetchNasdaq(ds)}),
		fetched("fred", "macro_observations", false, storeFRED,
			Source{ID: "fred", Policy: httpx.Once(), Fetch: fetchFRED(ds)}),
		{ID: "universe", Table: "config/universes/nasdaq100.json", Kind: "manual", Store: storeUniverse,
			Sources: []Source{{ID: "file", Policy: httpx.Once(), Fetch: fetchUniverse(ds)}}},
		fetched("fundamentals", "us_research_observations(financials)", true, storeFundamentals,
			Source{ID: "sec", Policy: httpx.Once(), Fetch: fetchFundamentals(ds)}),
		fetched("sec_text", "filings + us_research_observations(filings)", true, storeSECText,
			Source{ID: "sec", Policy: httpx.Once(), Fetch: fetchSECText(ds)}),
		fetched("sector", "sector_classifications", true, storeSector,
			Source{ID: "sec", Policy: httpx.Once(), Fetch: fetchSector(ds)}),
	}
}

// RunOptions are one RunAdapter call's circumstances.
type RunOptions struct {
	Scope, Trigger string
	RunID          *string
	Session, Now   time.Time
	Deps           Deps
	BackupSources  bool
	// Tally to book into; nil makes a new one.
	Tally *Tally
	// Observe sees each stored target before it is booked.
	Observe func(target, sourceID string, rows any, receipt Receipt)
	// A target's final failure naming this target means nothing of the family can be resolved: it is booked once as
	// the whole-call '*' and the rest is not attempted.
	WholeCallTarget string
	// Workers > 1 fetches several targets at once; booking stays in input order.
	Workers int
}

type outcome struct {
	target    string
	ok        bool
	rows      any
	receipt   Receipt
	attempts  []httpx.Attempt
	elapsedMS int
	source    string
	fallback  Fallback
	failure   error
	whole     bool
	abort     error // the database is not ready: the run stops, nothing is booked
}

// RunAdapter fetches and stores targets through the adapter's sources. It returns an error only when the database is
// not ready; everything else is booked per target.
func RunAdapter(ctx context.Context, adapter Adapter, targets []string, o RunOptions) (*Tally, error) {
	targets = unique(targets)
	tally := o.Tally
	if tally == nil {
		tally = NewTally(adapter.ID, "daily", targets...)
	}
	tally.SetTargets(targets)
	tally.Detail["scope"], tally.Detail["trigger"], tally.Detail["run_id"] = o.Scope, o.Trigger, o.RunID
	if adapter.ID == "fred" && o.Deps.FREDAPIKey == "" {
		const missing = "FRED_API_KEY 未配置"
		zero := 0
		for _, target := range targets {
			tally.Fail(target, httpx.NewError(missing, httpx.Other), Booking{Rows: &zero})
		}
		tally.Skip(missing)
		return tally, nil
	}

	book := func(out outcome) bool {
		zero := 0
		booking := Booking{Rows: &zero, Source: out.source, Fallback: &out.fallback}
		if rows, ok := out.rows.(BarRows); ok {
			booking.IdentityPending = rows.IdentityPending
			booking.ActionsSkippedOnBackup = rows.ActionsSkippedOnBackup
		}
		if out.ok {
			if u, isRange := out.rows.(UniverseRange); isRange && adapter.ID == "universe" {
				tally.Detail["name"], tally.Detail["as_of"] = u.Name, u.AsOf.Format(time.DateOnly)
				tally.Detail["tickers"] = len(u.Tickers)
				tally.Detail["stale"] = o.Session.Sub(u.AsOf) > universeStaleDays*24*time.Hour
			}
			if o.Observe != nil {
				o.Observe(out.target, out.source, out.rows, out.receipt)
			}
			booking.Rows, booking.Latest = &out.receipt.Inserted, out.receipt.Latest
			tally.OK(out.target, out.attempts, out.elapsedMS, booking)
			return true
		}
		if out.whole {
			tally.Fail(wholeCall, out.failure, Booking{Rows: &zero})
			return false
		}
		tally.Fail(out.target, out.failure, booking)
		return true
	}

	if o.Workers <= 1 {
		for _, target := range targets {
			out := fetchOne(ctx, adapter, target, o)
			if out.abort != nil {
				return tally, out.abort
			}
			if !book(out) {
				break
			}
		}
		return tally, nil
	}

	results := make([]chan outcome, len(targets))
	for i := range results {
		results[i] = make(chan outcome, 1)
	}
	var stop atomic.Bool
	var running sync.WaitGroup
	slots := make(chan struct{}, o.Workers)
	running.Add(1)
	go func() {
		defer running.Done()
		for i, target := range targets {
			slots <- struct{}{}
			if stop.Load() {
				return
			}
			running.Add(1)
			go func() {
				defer running.Done()
				out := fetchOne(ctx, adapter, target, o)
				// no further target is started once the family is known to be unreachable
				if out.whole || out.abort != nil {
					stop.Store(true)
				}
				results[i] <- out
				<-slots
			}()
		}
	}()
	defer running.Wait() // started fetches finish; their results are not booked
	for i := range targets {
		out := <-results[i]
		if out.abort != nil {
			stop.Store(true)
			return tally, out.abort
		}
		if !book(out) {
			stop.Store(true)
			break
		}
	}
	return tally, nil
}

// fetchOne asks one target's sources and stores the answer; it never touches the tally.
func fetchOne(ctx context.Context, adapter Adapter, target string, o RunOptions) (out outcome) {
	out = outcome{target: target}
	var attempts []httpx.Attempt
	elapsed := 0
	defer func() {
		if panicked := recover(); panicked != nil {
			out.ok, out.failure = false, fmt.Errorf("panic: %v", panicked)
		}
		if out.ok || out.abort != nil {
			return
		}
		var unavailable *UnavailableError
		if errors.As(out.failure, &unavailable) {
			out.abort = out.failure
			return
		}
		kind, status := httpx.Classify(out.failure)
		var named *httpx.Error
		out.whole = o.WholeCallTarget != "" && errors.As(out.failure, &named) && named.Target == o.WholeCallTarget
		total := elapsed
		out.failure = &httpx.Error{Message: out.failure.Error(), Kind: kind, Status: status, Attempts: attempts,
			Target: target, TotalMS: &total}
	}()

	kinds := adapter.FallbackKinds
	if kinds == nil {
		kinds = defaultFallbackKinds
	}
	request := Request{Target: target, Session: o.Session, Start: o.Session.AddDate(0, 0, -historyDays), End: o.Session,
		Now: o.Now, disableBackup: !o.BackupSources}
	if o.RunID != nil {
		request.runID = *o.RunID
	}
	var primary *httpx.Error
	for index, source := range adapter.Sources {
		if index > 0 {
			if !o.BackupSources || primary == nil || !slices.Contains(kinds, primary.Kind) {
				break
			}
			reason := httpx.SanitizeReason(primary.Message)
			out.fallback = Fallback{Tried: true, Reason: &reason}
		}
		var fetchErr error
		if source.legacyBars {
			answer, err := source.Fetch(ctx, request)
			rows := answer.Rows.(BarRows)
			attempts, elapsed = rows.Attempts, rows.ElapsedMS
			out.source, out.rows, out.fallback = rows.Source, rows, rows.Fallback
			fetchErr = err
			if err != nil && rows.Foundation == nil {
				out.failure = err
				return out
			}
		} else {
			fetched, err := httpx.Fetch(ctx, target, func() (Output, error) { return source.Fetch(ctx, request) },
				source.Policy, o.Deps.Sleep)
			if err != nil {
				var failure *httpx.Error
				if !errors.As(err, &failure) {
					out.failure = err
					return out
				}
				attempts = appendFrom(attempts, failure.Attempts, source.ID)
				elapsed += failure.ElapsedMS()
				if primary == nil {
					primary = failure
				}
				continue
			}
			answered, answeredMS := fetched.Attempts, fetched.ElapsedMS
			if inner := fetched.Value.Inner; inner != nil {
				answered, answeredMS = inner.Attempts, inner.ElapsedMS
			}
			attempts = appendFrom(attempts, answered, source.ID)
			elapsed += answeredMS
			out.source, out.rows = source.ID, fetched.Value.Rows
		}
		// A storage failure is final. A profile-only write still leaves the bars fetch failed.
		err := o.Deps.Transaction(ctx, func(tx *gorm.DB) error {
			var err error
			out.receipt, err = adapter.Store(tx, target, out.source, out.rows, o.Now)
			return err
		})
		if err != nil {
			out.failure = err
			return out
		}
		if fetchErr != nil {
			out.failure = fetchErr
			return out
		}
		out.ok, out.attempts, out.elapsedMS = true, attempts, elapsed
		return out
	}
	if primary != nil {
		out.failure = primary
	} else {
		out.failure = httpx.NewError("adapter has no sources", httpx.Other)
	}
	return out
}

func appendFrom(to, from []httpx.Attempt, source string) []httpx.Attempt {
	for _, attempt := range from {
		attempt.Source = source
		to = append(to, attempt)
	}
	return to
}

func unique(items []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, item := range items {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}
