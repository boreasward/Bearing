package collect

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// DailyFamilies run in this order; ExtraFamilies are the backfill of newly found tickers.
var (
	DailyFamilies = []string{"universe", "bars", "earnings", "sector", "fred", "news", "sec_filings", "fundamentals"}
	ExtraFamilies = []string{"news", "sec_filings", "fundamentals"}
)

var (
	yahooFamilies = []string{"bars", "news", "earnings"}
	secFamilies   = []string{"sec_filings", "fundamentals", "sector"}
)

// companyTickersTarget is the SEC ticker directory: without it no ticker of sec_filings can be resolved.
const companyTickersTarget = "sec:company_tickers"

// Settings are the pool sizes of the families.
type Settings struct{ CollectWorkers, SecWorkers int }

// Workers is a family's pool size.
func (s Settings) Workers(family string) int {
	switch {
	case slices.Contains(yahooFamilies, family):
		return s.CollectWorkers
	case slices.Contains(secFamilies, family):
		return s.SecWorkers
	}
	return 1
}

// WholeCallTarget is the target whose failure fails the whole family, or "".
func WholeCallTarget(family string) string {
	if family == "sec_filings" {
		return companyTickersTarget
	}
	return ""
}

// Run identifies one collection pass. Session is the trading day, Now the cutoff and fetched_at of what is stored.
type Run struct {
	Session, Now   time.Time
	RunID, Trigger string
}

// WriteStatus says what happened to the fetch-run rows; a failure is reported, never raised.
type WriteStatus struct {
	Written int     `json:"written"`
	Error   *string `json:"error"`
}

// Collector runs the families.
type Collector struct {
	Adapters []Adapter
	Deps     Deps
	Settings Settings
}

func (c Collector) adapter(family string) (Adapter, error) {
	for _, a := range c.Adapters {
		if a.ID == family {
			return a, nil
		}
	}
	return Adapter{}, fmt.Errorf("未知数据族：%s", family)
}

func (c Collector) lock(ctx context.Context, families []string) (func(), error) {
	var locked []string
	for _, family := range families {
		a, err := c.adapter(family)
		if err != nil {
			return nil, err
		}
		if a.Kind == "fetched" && a.Lock {
			locked = append(locked, a.ID)
		}
	}
	return c.Deps.Lock(ctx, locked)
}

// runFamily is one family's RunAdapter; anything but an unready database is the family's own failure.
func (c Collector) runFamily(ctx context.Context, family string, targets []string, run Run, scope string, tally *Tally,
	observe func(string, string, any, Receipt)) (err error) {
	defer func() {
		if panicked := recover(); panicked != nil {
			tally.Fail(wholeCall, fmt.Errorf("panic: %v", panicked), Booking{})
		}
	}()
	a, err := c.adapter(family)
	if err != nil {
		return err
	}
	_, err = RunAdapter(ctx, a, targets, RunOptions{Scope: scope, Trigger: run.Trigger, RunID: &run.RunID,
		Session: run.Session, Now: run.Now, Deps: c.Deps, BackupSources: true, Tally: tally, Observe: observe,
		WholeCallTarget: WholeCallTarget(family), Workers: c.Settings.Workers(family)})
	return err
}

// write freezes the tallies into rows and appends them.
func (c Collector) write(ctx context.Context, tallies []*Tally, run Run, scope string, started time.Time) (
	[]model.FetchRun, WriteStatus) {
	rows := make([]model.FetchRun, 0, len(tallies))
	for _, tally := range tallies {
		rows = append(rows, tally.Row(RowParams{Trigger: run.Trigger, RunID: &run.RunID, Scope: scope,
			Session: run.Session, StartedAt: started, FinishedAt: c.Deps.Clock()}))
	}
	written, err := c.Deps.WriteRuns(ctx, rows)
	if err != nil {
		reason := httpx.SanitizeReason(err.Error())
		return rows, WriteStatus{Error: &reason}
	}
	return written, WriteStatus{Written: len(written)}
}

// CollectDaily runs every daily family once, one data_fetch_runs row each. The universe family runs first and its
// members become the wide families' targets; when it could not be had the range file itself is the fallback.
func (c Collector) CollectDaily(ctx context.Context, run Run, facts TargetFacts) ([]model.FetchRun, WriteStatus, error) {
	return c.CollectFamilies(ctx, run, DailyFamilies, facts)
}

// CollectFamilies is a daily-scope pass over the named families in the given order.
func (c Collector) CollectFamilies(ctx context.Context, run Run, families []string, facts TargetFacts) (
	[]model.FetchRun, WriteStatus, error) {
	if err := c.Deps.Ready(ctx); err != nil {
		return nil, WriteStatus{}, err
	}
	started := c.Deps.Clock()
	release, err := c.lock(ctx, families)
	if err != nil {
		return nil, WriteStatus{}, err
	}
	tallies, err := c.daily(ctx, run, families, facts)
	release()
	if err != nil {
		return nil, WriteStatus{}, err
	}
	rows, status := c.write(ctx, tallies, run, "daily", started)
	return rows, status, nil
}

func (c Collector) daily(ctx context.Context, run Run, families []string, facts TargetFacts) ([]*Tally, error) {
	var tallies []*Tally
	var members []string
	observe := func(_, _ string, rows any, _ Receipt) {
		if u, ok := rows.(UniverseRange); ok {
			members = slices.Clone(u.Tickers)
		}
	}
	fallback := func() {
		if len(members) == 0 && c.Deps.LoadUniverse != nil {
			if u, err := c.Deps.LoadUniverse(); err == nil {
				members = u.Tickers
			}
		}
	}
	if !slices.Contains(families, "universe") {
		fallback()
	}
	for _, family := range families {
		tally := NewTally(family, "v3")
		tallies = append(tallies, tally)
		targets, err := Targets(family, "daily", nil, &facts, members)
		if err != nil {
			tally.Fail(wholeCall, err, Booking{})
			continue
		}
		tally.SetTargets(targets)
		var seen func(string, string, any, Receipt)
		if family == "universe" {
			seen = observe
		}
		if err := c.runFamily(ctx, family, targets, run, "daily", tally, seen); err != nil {
			return nil, err
		}
		if family == "universe" {
			fallback()
		}
	}
	return tallies, nil
}

// CollectExtra runs the named families for exactly these tickers; empty input runs nothing.
func (c Collector) CollectExtra(ctx context.Context, run Run, tickers, families []string) (
	[]model.FetchRun, WriteStatus, error) {
	if len(tickers) == 0 {
		return []model.FetchRun{}, WriteStatus{}, nil
	}
	if err := c.Deps.Ready(ctx); err != nil {
		return nil, WriteStatus{}, err
	}
	started := c.Deps.Clock()
	release, err := c.lock(ctx, families)
	if err != nil {
		return nil, WriteStatus{}, err
	}
	defer release()
	var tallies []*Tally
	for _, family := range families {
		tally := NewTally(family, "v3")
		tallies = append(tallies, tally)
		targets, err := Targets(family, "screen_new_members", tickers, nil, nil)
		if err != nil {
			tally.Fail(wholeCall, err, Booking{})
			continue
		}
		tally.SetTargets(targets)
		if err := c.runFamily(ctx, family, targets, run, "screen_new_members", tally, nil); err != nil {
			return nil, WriteStatus{}, err
		}
	}
	rows, status := c.write(ctx, tallies, run, "screen_new_members", started)
	return rows, status, nil
}
