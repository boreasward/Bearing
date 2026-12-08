package backtest

// One backtest over the stored bars: replay the buy signals of every stock of the pool into hypothetical trades, draw
// the control group, label each trade with the market temperature and the industry strength of its day, summarize. A
// run writes only its own run row and trade rows, and only one that ends done is visible to readers.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	domain "github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/reference"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

const (
	noMigration  = "数据库还没有执行迁移 041"
	replayWindow = 320 // the bars a daily check-up reads
)

// Counts are the trade rows of a run.
type Counts struct {
	Signals    int `json:"signals"`
	Controls   int `json:"controls"`
	Unfinished int `json:"unfinished"`
}

// Result is what a run reports; Failed are the stocks of the pool without bars.
type Result struct {
	RunID   int64    `json:"run_id"`
	Status  string   `json:"status"`
	Through string   `json:"through"`
	Counts  Counts   `json:"counts"`
	Failed  []string `json:"failed"`
}

type report struct {
	Failed        []string          `json:"failed"`
	MarketMissing []string          `json:"market_missing"`
	Tickers       []string          `json:"tickers"`
	Errors        map[string]string `json:"errors"`
	Behind        []string          `json:"behind"`
	Counts        Counts            `json:"counts"`
	Reason        string            `json:"reason,omitempty"`
}

func (b Backtest) params() domain.Params {
	bt := b.Config.Backtest
	return domain.Params{Slippage: indicators.FromFloat(bt.Slippage), HoldCap: bt.HoldCap,
		ControlPerYear: bt.ControlPerYear, ControlStopATR: indicators.FromFloat(bt.ControlStopATR),
		ControlSeed: bt.ControlSeed, ValidSessions: b.Config.V3.ValidSessions, Window: replayWindow}
}

// record is what the run row remembers of its inputs: ratios as text, counts and days as they are, and the signal
// parameters with every value as text, which a later reader compares.
func (b Backtest) record(params domain.Params, sp signals.Params, pool Pool, start time.Time) (map[string]any, error) {
	data, err := json.Marshal(sp)
	if err != nil {
		return nil, err
	}
	var values map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.UseNumber()
	if err := decoder.Decode(&values); err != nil {
		return nil, err
	}
	for key, value := range values {
		values[key] = fmt.Sprint(value)
	}
	fixed := func(f float64) string { // format(Decimal(str(f)), "f")
		d := indicators.FromFloat(f)
		return d.StringFixed(max(0, -d.Exponent()))
	}
	bt := b.Config.Backtest
	return map[string]any{
		"start": start.Format(time.DateOnly), "fetch_start": bt.FetchStart, "pool_as_of": pool.AsOf,
		"pool_size": len(pool.Tickers), "min_sample": bt.MinSample, "signals": values,
		"zone_fill": true, // the fill rule: only inside the entry zone; a run without it used the old rule
		"slippage":  fixed(bt.Slippage), "hold_cap": params.HoldCap, "control_per_year": params.ControlPerYear,
		"control_stop_atr": fixed(bt.ControlStopATR), "control_seed": params.ControlSeed,
		"valid_sessions": params.ValidSessions, "window": params.Window,
	}, nil
}

type run struct {
	Backtest
	id      int64
	start   time.Time
	params  domain.Params
	signals signals.Params
	pool    []string
	market  []string
	have    map[string]time.Time
	groups  map[string]*string
	report  report
}

// Run makes one backtest. A pool that cannot be run, too many stocks without bars or failing to replay, or a missing
// benchmark are a Failed error, with the run row, if there is one, marked failed.
func (b Backtest) Run(ctx context.Context, now time.Time) (result Result, err error) {
	sp, err := facts.SignalParams(b.Config)
	if err != nil {
		return result, err
	}
	configured, err := time.Parse(time.DateOnly, b.Config.Backtest.Start)
	if err != nil {
		return result, fmt.Errorf("backtest.start: %w", err)
	}
	r := &run{Backtest: b, params: b.params(), signals: sp, start: reference.FirstSession(configured),
		groups: map[string]*string{}, report: report{Failed: []string{}, MarketMissing: []string{}, Tickers: []string{},
			Errors: map[string]string{}, Behind: []string{}}}
	if err := b.tx(ctx, false, func(conn *gorm.DB) error { return r.open(conn, now) }); err != nil {
		return result, err
	}
	defer func() { // a failure, an interrupt or a crash: the run must not stay running
		if crashed := recover(); crashed != nil {
			r.fail(ctx, fmt.Sprintf("panic: %v", crashed))
			panic(crashed)
		}
		var failed *Failed
		switch {
		case errors.As(err, &failed):
			r.fail(ctx, failed.Reason)
		case err != nil:
			r.fail(ctx, httpx.SanitizeReason(err.Error()))
		}
	}()
	return r.replay(ctx)
}

// open checks the tables, reads the pool and what is stored, and starts the run row.
func (r *run) open(conn *gorm.DB, now time.Time) error {
	ready, err := repository.BacktestTablesReady(conn)
	if err != nil {
		return err
	}
	if !ready {
		return &Failed{Reason: noMigration}
	}
	pool, err := r.Pool(conn)
	if err != nil {
		return err
	}
	if r.market, err = r.Backtest.market(); err != nil {
		return err
	}
	r.pool = pool.Tickers
	if r.have, err = repository.BacktestTickers(conn); err != nil {
		return err
	}
	both := append(append([]string{}, r.pool...), r.market...)
	slices.Sort(both)
	sectors, err := repository.Sectors(conn, slices.Compact(both), now)
	if err != nil {
		return err
	}
	for ticker, sector := range sectors {
		r.groups[ticker] = sector.Group
	}
	record, err := r.record(r.params, r.signals, pool, r.start)
	if err != nil {
		return err
	}
	r.id, err = repository.StartBacktestRun(conn, record)
	return err
}

// fail marks the run failed. Its own trouble is said, not returned, so it cannot hide the error that got here.
func (r *run) fail(ctx context.Context, reason string) {
	r.report.Reason = reason
	err := r.tx(context.WithoutCancel(ctx), false, func(conn *gorm.DB) error {
		return repository.FinishBacktestRun(conn, r.id, "failed", nil, nil, r.report)
	})
	if err != nil {
		r.say("回测运行 %d 无法标记为失败：%s", r.id, httpx.SanitizeReason(err.Error()))
	}
}

func (b Backtest) bars(conn *gorm.DB, ticker string) ([]indicators.Bar, error) {
	rows, err := repository.BacktestBars(conn, ticker)
	if err != nil {
		return nil, err
	}
	out := make([]indicators.Bar, len(rows))
	for i, row := range rows {
		out[i] = indicators.Bar{Date: row.Date, Open: row.Open, High: row.High, Low: row.Low, Close: row.Close,
			AdjClose: row.AdjClose, Volume: row.Volume}
	}
	return out, nil
}

// ticker replays one stock and stores its trades; a panic is that stock's error.
func (r *run) ticker(ctx context.Context, ticker string, regimes map[time.Time]string,
	tiers map[time.Time]map[string]string) (found, drawn []domain.TradeRow, last time.Time, err error) {
	defer func() {
		if crashed := recover(); crashed != nil {
			err = fmt.Errorf("%v", crashed)
		}
	}()
	var bars []indicators.Bar
	if err = r.tx(ctx, true, func(conn *gorm.DB) (err error) {
		bars, err = r.bars(conn, ticker)
		return err
	}); err != nil {
		return
	}
	if len(bars) == 0 {
		err = errors.New("没有日线")
		return
	}
	last = bars[len(bars)-1].Date
	replay := r.Replay
	if replay == nil {
		replay = domain.TickerTrades
	}
	if found, err = replay(bars, ticker, r.signals, r.params, &r.start); err != nil {
		return
	}
	days := map[time.Time]bool{}
	for _, row := range found {
		days[row.Session.T()] = true
	}
	if drawn, err = domain.ControlTrades(bars, ticker, days, r.signals, r.params, &r.start); err != nil {
		return
	}
	industry := r.groups[ticker]
	label := func(rows []domain.TradeRow) {
		for i := range rows {
			day := rows[i].Session.T()
			if regime, ok := regimes[day]; ok {
				rows[i].Regime = &regime
			}
			rows[i].Industry = industry
			if industry != nil {
				if tier, ok := tiers[day][*industry]; ok {
					rows[i].IndustryTier = &tier
				}
			}
		}
	}
	label(found)
	label(drawn)
	err = r.tx(ctx, false, func(conn *gorm.DB) error {
		_, err := repository.AddTrades(conn, r.id, append(append([]domain.TradeRow{}, found...), drawn...))
		return err
	})
	return
}

// through is the last bar date most stocks share, the latest of the tied ones.
func through(last []time.Time) time.Time {
	counts := map[time.Time]int{}
	for _, day := range last {
		counts[day]++
	}
	var best time.Time
	for day, n := range counts {
		if n > counts[best] || (n == counts[best] && day.After(best)) {
			best = day
		}
	}
	return best
}

func percent(share float64) string { return strconv.Itoa(int(math.RoundToEven(share*100))) + "%" }

func (r *run) replay(ctx context.Context) (Result, error) {
	limit := r.Config.Backtest.MaxFetchFailure
	if len(r.pool) == 0 {
		return Result{}, &Failed{Reason: "股票池是空的"}
	}
	var present []string
	for _, ticker := range r.pool {
		if _, ok := r.have[ticker]; ok {
			present = append(present, ticker)
		} else {
			r.report.Failed = append(r.report.Failed, ticker)
		}
	}
	for _, ticker := range r.market {
		if _, ok := r.have[ticker]; !ok {
			r.report.MarketMissing = append(r.report.MarketMissing, ticker) // left out of the market inputs
		}
	}
	slices.Sort(r.report.MarketMissing)
	if float64(len(r.report.Failed))/float64(len(r.pool)) > limit {
		return Result{}, &Failed{Reason: fmt.Sprintf("%d 只股票里有 %d 只没有回测日线，超过 %s；先重新补数据（多半是代理的问题）",
			len(r.pool), len(r.report.Failed), percent(limit))}
	}
	if _, ok := r.have[benchmark]; !ok {
		return Result{}, &Failed{Reason: "没有 " + benchmark + " 的回测日线，行业强弱算不了；先补数据"}
	}

	r.say("读取历史市场环境与行业强弱所需的日线（%d 只纳指 100 成分股）", len(r.market))
	market := map[string][]indicators.Bar{}
	var spy []indicators.Bar
	if err := r.tx(ctx, true, func(conn *gorm.DB) (err error) {
		for _, ticker := range r.market {
			if _, ok := r.have[ticker]; !ok {
				continue
			}
			if market[ticker], err = r.bars(conn, ticker); err != nil {
				return err
			}
		}
		spy, err = r.bars(conn, benchmark)
		return err
	}); err != nil {
		return Result{}, err
	}
	var days []time.Time
	for _, bars := range market {
		for _, bar := range bars {
			days = append(days, bar.Date)
		}
	}
	for _, bar := range spy {
		days = append(days, bar.Date)
	}
	slices.SortFunc(days, time.Time.Compare)
	days = slices.DeleteFunc(slices.CompactFunc(days, time.Time.Equal), func(d time.Time) bool { return d.Before(r.start) })
	groups := map[string]*string{}
	for _, ticker := range r.market {
		groups[ticker] = r.groups[ticker]
	}
	regimes := domain.RegimeByDay(market, days)
	tiers := domain.IndustryTiersByDay(market, spy, groups, days, r.Config.V3.MinGroup)

	var found, drawn []domain.TradeRow
	var last []time.Time
	lastOf := map[string]time.Time{}
	for i, ticker := range present {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		trades, controls, day, err := r.ticker(ctx, ticker, regimes, tiers)
		if !day.IsZero() {
			last = append(last, day)
		}
		var unavailable *facts.Unavailable
		if errors.As(err, &unavailable) || ctx.Err() != nil {
			return Result{}, cmp.Or(ctx.Err(), err)
		}
		if err != nil { // one stock's trouble is reported, not fatal, until there are too many
			r.report.Errors[ticker] = httpx.SanitizeReason(err.Error())
			r.say("[%d/%d] %s 出错：%s", i+1, len(present), ticker, r.report.Errors[ticker])
			continue
		}
		found, drawn = append(found, trades...), append(drawn, controls...)
		r.report.Tickers = append(r.report.Tickers, ticker) // present is sorted
		lastOf[ticker] = day
		r.say("[%d/%d] %s 信号 %d 对照 %d", i+1, len(present), ticker, len(trades), len(controls))
	}
	if float64(len(r.report.Errors))/float64(len(r.pool)) > limit {
		bad := make([]string, 0, len(r.report.Errors))
		for ticker := range r.report.Errors {
			bad = append(bad, ticker)
		}
		slices.Sort(bad)
		return Result{}, &Failed{Reason: fmt.Sprintf("%d 只股票里有 %d 只重放出错，超过 %s：%s", len(r.pool),
			len(r.report.Errors), percent(limit), strings.Join(bad[:min(len(bad), 10)], "、"))}
	}
	if len(last) == 0 {
		return Result{}, &Failed{Reason: "没有一只股票重放成功"}
	}

	end := through(last)
	for ticker, day := range lastOf {
		if day.Before(end) {
			r.report.Behind = append(r.report.Behind, ticker) // replayed on what they have
		}
	}
	slices.Sort(r.report.Behind)
	r.report.Counts = Counts{Signals: len(found), Controls: len(drawn)}
	for _, row := range found {
		if row.Status == "unfinished" {
			r.report.Counts.Unfinished++
		}
	}
	summary := domain.Summarize(found, drawn, r.Config.Backtest.MinSample)
	if err := r.tx(ctx, false, func(conn *gorm.DB) error {
		return repository.FinishBacktestRun(conn, r.id, "done", &end, summary, r.report)
	}); err != nil {
		return Result{}, err
	}
	return Result{RunID: r.id, Status: "done", Through: end.Format(time.DateOnly), Counts: r.report.Counts,
		Failed: r.report.Failed}, nil
}
