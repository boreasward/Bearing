package facts

// The facts job (facts/job.py): collect (optional), the market and industry compute, the plan review and the check-up
// of every watchlist stock and holding in one transaction, the draft brief, the stored run with its check-ups and the
// draft file. A missing benchmark, or a database that has not run migration 040, writes the error run and brief.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	ledgers "github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/regime"
	"github.com/boreasward/Bearing/backend/internal/domain/rules"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	platformdb "github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

const (
	requiredMigration = "040_v3_5_watch_checkup.sql" // the watchlist, check-up and signal tables and the three targets
	noMigrationText   = "数据库还没有执行迁移 040，今天不出简报"
	inputBars         = 300
	macroLimit        = 60
	broadBenchmark    = "QQQ" // the rules' benchmark, besides SPY
)

// Unavailable: the database or its schema is not ready. It is never shown as an empty result.
type Unavailable struct{ Reason string }

func (e *Unavailable) Error() string { return e.Reason }

// Job is what one facts run needs from outside.
type Job struct {
	DB             *gorm.DB
	Marketdata     marketdata.Client
	Config         config.Assistant
	BriefsDir      string
	UniversePath   string // the range file
	FREDConfigured bool
	Clock          func() time.Time // wall time of the run row
}

// Change is one plan event the review wrote, as the command prints it.
type Change struct {
	ID        int64           `json:"id"`
	PlanID    int64           `json:"plan_id"`
	Session   indicators.Date `json:"session"`
	Event     string          `json:"event"`
	Reason    string          `json:"reason"`
	Before    any             `json:"before"`
	After     any             `json:"after"`
	Source    string          `json:"source"`
	Refs      any             `json:"refs"`
	CreatedAt string          `json:"created_at"`
}

// ReviewResult is the plan review as the command prints it.
type ReviewResult struct {
	Changes   []Change      `json:"changes"`
	Unchecked []string      `json:"unchecked"`
	Errors    []ReviewError `json:"errors"`
}

// Result is what a run reports.
type Result struct {
	RunID     string          `json:"run_id"`
	Session   indicators.Date `json:"session"`
	Status    string          `json:"status"`
	Error     *string         `json:"error"`
	Checkups  int             `json:"checkups"`
	Signals   int             `json:"signals"`
	Review    ReviewResult    `json:"review"`
	DraftPath string          `json:"draft_path"`
}

func emptyReview() ReviewResult {
	return ReviewResult{Changes: []Change{}, Unchecked: []string{}, Errors: []ReviewError{}}
}

func reviewResult(review Review) ReviewResult {
	out := ReviewResult{Changes: []Change{}, Unchecked: review.Unchecked, Errors: review.Errors}
	for _, e := range review.Changes {
		out.Changes = append(out.Changes, Change{ID: e.ID, PlanID: e.PlanID, Session: indicators.Date(e.Session),
			Event: e.Event, Reason: e.Reason, Before: e.Before, After: e.After, Source: e.Source, Refs: e.Refs,
			CreatedAt: basis.InstantOf(e.CreatedAt).String()})
	}
	return out
}

// tx runs fn in one transaction after checking that the workbench tables are there. A failure on a connection that
// no longer answers is an unavailable database.
func (j Job) tx(ctx context.Context, readOnly bool, fn func(*gorm.DB) error) error {
	return Transaction(ctx, j.DB, readOnly, fn)
}

// Transaction is core/tx.py's _tx and read_only_tx.
func Transaction(ctx context.Context, db *gorm.DB, readOnly bool, fn func(*gorm.DB) error) error {
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		missing, err := platformdb.MissingWorkbenchTables(tx)
		if err != nil {
			return err
		}
		if len(missing) > 0 {
			return &Unavailable{Reason: "工作台数据表未就绪（需执行迁移 002、011、016、017、018）：" + strings.Join(missing, ", ")}
		}
		return fn(tx)
	}, &sql.TxOptions{ReadOnly: readOnly})
	var unavailable *Unavailable
	if err == nil || errors.As(err, &unavailable) || ctx.Err() != nil {
		return err
	}
	pool, poolErr := db.DB()
	if poolErr == nil {
		ping, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		poolErr = pool.PingContext(ping)
	}
	if poolErr != nil {
		return &Unavailable{Reason: "数据库不可达"}
	}
	return err
}

// NewRunID is facts.collect.new_run_id, for a collection asked outside the daily job.
func NewRunID(now time.Time) (string, error) { return newRunID(now) }

// newRunID is 'v3-YYYYMMDDHHMMSS-<8 hex>'; the tail keeps two runs of the same moment apart.
func newRunID(now time.Time) (string, error) {
	tail := make([]byte, 4)
	if _, err := rand.Read(tail); err != nil {
		return "", err
	}
	return "v3-" + now.Format("20060102150405") + "-" + hex.EncodeToString(tail), nil
}

// inputs are everything the market compute needs, cut off at the run's moment: the bars of the range file and the
// watchlist (they feed the market temperature and the industry strength only), the sector groups and the macro series.
type inputs struct {
	market regime.Inputs
	qqq    []indicators.Bar
	groups map[string]*string
}

func (j Job) loadInputs(conn *gorm.DB, session, now time.Time) (inputs, error) {
	in := inputs{market: regime.Inputs{Session: session, PoolBars: map[string][]indicators.Bar{},
		MacroStatus: map[string]string{}}, groups: map[string]*string{}}
	var stocks []string
	if found, err := universe.Load(j.UniversePath); err == nil { // an unreadable range file leaves the watchlist
		stocks = append(stocks, found.Tickers...)
	}
	pool, err := watchPool(conn)
	if err != nil {
		return in, err
	}
	stocks = append(stocks, pool...)
	slices.Sort(stocks)
	stocks = slices.DeleteFunc(slices.Compact(stocks), func(ticker string) bool {
		return ticker == benchmark || slices.Contains(j.Config.V3.SectorETFs, ticker)
	})
	barsOf := func(ticker string) ([]indicators.Bar, error) {
		return repository.Bars(conn, ticker, session, now, inputBars)
	}
	sectors, err := repository.Sectors(conn, stocks, now)
	if err != nil {
		return in, err
	}
	for _, etf := range j.Config.V3.SectorETFs {
		bars, err := barsOf(etf)
		if err != nil {
			return in, err
		}
		in.market.ETFs = append(in.market.ETFs, regime.ETF{Symbol: etf, Bars: bars})
		if etf == broadBenchmark {
			in.qqq = bars
		}
	}
	for _, ticker := range stocks {
		if in.market.PoolBars[ticker], err = barsOf(ticker); err != nil {
			return in, err
		}
		in.groups[ticker] = sectors[ticker].Group
	}
	if in.market.SPY, err = barsOf(benchmark); err != nil {
		return in, err
	}
	status := "not_configured"
	if j.FREDConfigured {
		status = "ok"
	}
	for _, series := range MacroSeries {
		rows, err := repository.Macro(conn, series, session, now, macroLimit)
		if err != nil {
			return in, err
		}
		observations := make([]indicators.MacroObservation, len(rows))
		for i, row := range rows {
			observations[i] = indicators.MacroObservation{ObsDate: row.Date, Value: row.Value}
		}
		in.market.Macro = append(in.market.Macro, regime.MacroSeries{ID: series, Rows: observations})
		in.market.MacroStatus[series] = status
	}
	return in, nil
}

// benchmarkMissing says why SPY or QQQ cannot be used for the session, "" when both can.
func benchmarkMissing(in inputs) string {
	if reason := rules.Precondition(in.market.SPY, in.market.Session); reason != "" {
		return benchmark + ": " + reason
	}
	if reason := rules.Precondition(in.qqq, in.market.Session); reason != "" {
		return broadBenchmark + ": " + reason
	}
	return ""
}

// hasHoldings: with any open position the error brief starts by saying the stops could not be checked.
func hasHoldings(conn *gorm.DB, now time.Time) (bool, error) {
	trades, err := repository.Trades(conn, "")
	if err != nil {
		return false, err
	}
	for ticker, rows := range byTicker(trades) {
		splits, err := splitsOf(conn, ticker, now)
		if err != nil {
			return false, err
		}
		book, err := ledgers.Build(execTrades(rows), splits)
		var broken *ledgers.PositionError
		if errors.As(err, &broken) {
			continue
		}
		if err != nil {
			return false, err
		}
		if book.Position != nil {
			return true, nil
		}
	}
	return false, nil
}

func (j Job) writeDraft(session time.Time, draft string) (string, error) {
	path := filepath.Join(j.BriefsDir, session.Format(time.DateOnly)+".draft.md")
	if err := os.MkdirAll(j.BriefsDir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(draft), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

type run struct {
	id, trigger             string
	session, now, startedAt time.Time
}

func (r run) row(job Job, status string, message *string, draft string) model.Run {
	finished := job.Clock()
	return model.Run{RunID: r.id, Session: r.session, Trigger: r.trigger, Status: status, Error: message,
		DraftMD: draft, StartedAt: r.startedAt, FinishedAt: finished}
}

// errorRun is a run that produced no facts: the error run row and the reason-only brief.
func (j Job) errorRun(ctx context.Context, r run, message string) (Result, error) {
	var holdings bool
	if err := j.tx(ctx, true, func(conn *gorm.DB) (err error) {
		holdings, err = hasHoldings(conn, r.now)
		return err
	}); err != nil {
		return Result{}, err
	}
	draft := brief.RenderError(r.session, r.now.In(shanghai), message, holdings)
	if err := j.tx(ctx, false, func(conn *gorm.DB) error {
		_, err := repository.InsertRun(conn, r.row(j, "error", &message, draft), repository.RunBodies{})
		return err
	}); err != nil {
		return Result{}, err
	}
	path, err := j.writeDraft(r.session, draft)
	return Result{RunID: r.id, Session: indicators.Date(r.session), Status: "error", Error: &message,
		Review: emptyReview(), DraftPath: path}, err
}

// openBuySignals are the stocks with a buy signal that still has no outcome, sorted.
func openBuySignals(rows []model.Signal) []string {
	var out []string
	for _, row := range rows {
		if row.Outcome == nil && slices.Contains(signals.BuyKinds, row.Kind) {
			out = append(out, row.Ticker)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Run is one facts run at now (the cutoff of everything it reads), for the latest session closed by then.
func (j Job) Run(ctx context.Context, now time.Time, trigger string, collect bool) (Result, error) {
	now = now.Truncate(time.Microsecond) // as the database keeps times
	id, err := newRunID(now)
	if err != nil {
		return Result{}, err
	}
	r := run{id: id, trigger: trigger, session: calendar.LatestClosedSession(now), now: now, startedAt: j.Clock()}

	var migrated bool
	if err := j.tx(ctx, true, func(conn *gorm.DB) (err error) {
		migrated, err = repository.MigrationRecorded(conn, requiredMigration)
		return err
	}); err != nil {
		return Result{}, err
	}
	if !migrated { // the code is ahead of the database: fail loudly, without computing on old tables or collecting
		return j.errorRun(ctx, r, noMigrationText)
	}

	var fetched []marketdata.FetchRun
	if collect {
		var targets marketdata.TargetFacts
		if err := j.tx(ctx, true, func(conn *gorm.DB) (err error) {
			targets, err = CollectionTargets(conn, j.Config)
			return err
		}); err != nil {
			return Result{}, err
		}
		request := j.request(dailyFamilies, "daily", trigger, id, r.session, now)
		request.Facts = &targets
		if fetched, err = j.collect(ctx, request); err != nil {
			return Result{}, err
		}
	}

	var in inputs
	if err := j.tx(ctx, true, func(conn *gorm.DB) (err error) {
		in, err = j.loadInputs(conn, r.session, now)
		return err
	}); err != nil {
		return Result{}, err
	}
	if reason := benchmarkMissing(in); reason != "" {
		return j.errorRun(ctx, r, "基准日线缺失："+reason)
	}
	market := MarketView(in.market)
	industry := IndustryStrength(in.market.PoolBars, in.market.SPY, in.groups, r.session, j.Config.V3.MinGroup)

	// the plan review, the check-up and signals of every target and the returns of earlier signals, in one transaction
	asOf := AsOf{Session: r.session, Cutoff: now, Config: j.Config}
	var review Review
	var checkups []Checkup
	var recorded []model.Signal
	if err := j.tx(ctx, false, func(conn *gorm.DB) (err error) {
		if review, err = ReviewPlans(conn, asOf); err != nil {
			return fmt.Errorf("plan review: %w", err)
		}
		if checkups, err = BuildCheckups(conn, asOf, industry); err != nil {
			return fmt.Errorf("check-ups: %w", err)
		}
		if recorded, err = RecordSignals(conn, asOf, checkups); err != nil {
			return fmt.Errorf("signals: %w", err)
		}
		_, err = FillReturns(conn, asOf)
		return err
	}); err != nil {
		return Result{}, err
	}
	if checkups == nil {
		checkups = []Checkup{} // none today, not "read the stored ones"
	}
	// the stocks with a buy signal still open get news, filings and fundamentals for the second confirmation
	if tickers := openBuySignals(recorded); collect && len(tickers) > 0 {
		request := j.request(extraFamilies, "screen_new_members", trigger, id, r.session, now)
		request.Explicit = tickers
		extra, err := j.collect(ctx, request)
		if err != nil {
			return Result{}, err
		}
		fetched = append(fetched, extra...)
	}
	coverage, err := Coverage(fetched, &r.session)
	if err != nil {
		return Result{}, err
	}

	var view brief.View
	if err := j.tx(ctx, true, func(conn *gorm.DB) (err error) {
		view, err = BriefView(conn, asOf, RunFacts{Market: market, Coverage: coverage, Checkups: checkups})
		return err
	}); err != nil {
		return Result{}, err
	}
	draft := brief.Render(view, false)
	holdings := []map[string]any{}
	for _, row := range view.Holdings {
		holdings = append(holdings, row.Record())
	}
	rows := make([]repository.NewCheckup, len(checkups))
	for i, row := range checkups {
		rows[i] = repository.NewCheckup{Session: r.session, Ticker: row.Ticker, Role: row.Role, Status: row.Status,
			Trend: row.Trend, Body: row}
	}
	if err := j.tx(ctx, false, func(conn *gorm.DB) error {
		if _, err := repository.InsertRun(conn, r.row(j, "ok", nil, draft), repository.RunBodies{Market: market,
			Factors: map[string]any{"industry": industry}, Coverage: coverage, Holdings: holdings}); err != nil {
			return err
		}
		_, err := repository.InsertCheckups(conn, id, rows)
		return err
	}); err != nil {
		return Result{}, err
	}
	path, err := j.writeDraft(r.session, draft)
	return Result{RunID: id, Session: indicators.Date(r.session), Status: "ok", Checkups: len(checkups),
		Signals: len(recorded), Review: reviewResult(review), DraftPath: path}, err
}
