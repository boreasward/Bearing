// Package backtest is the backtest job (facts/backtest_data.py, facts/backtest.py): the stock pool, the bars into the
// backtest's own table, the sector classification of the new stocks, and one replay over the stored bars. These are a
// manual command's work, not the daily job's. The replay arithmetic is domain/backtest.
package backtest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	domain "github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

const (
	// PoolFile is the stock pool, relative to the repository root.
	PoolFile  = "config/universes/backtest.json"
	benchmark = "SPY"
)

// Failed: the command could not produce a result; the message says why.
type Failed struct{ Reason string }

func (e *Failed) Error() string { return e.Reason }

// Backtest is what the two commands need from outside.
type Backtest struct {
	DB         *gorm.DB
	Marketdata marketdata.Client
	Config     config.Assistant
	PoolPath   string
	// Market lists the stocks the historical market temperature and industry strength are read from (the Nasdaq 100
	// file).
	Market   func() ([]string, error)
	Progress func(line string)
	// Replay makes one stock's signal trades; nil is domain.TickerTrades.
	Replay func(bars []indicators.Bar, ticker string, p signals.Params, params domain.Params,
		start *time.Time) ([]domain.TradeRow, error)
}

func (b Backtest) say(format string, args ...any) {
	if b.Progress != nil {
		b.Progress(fmt.Sprintf(format, args...))
	}
}

func (b Backtest) tx(ctx context.Context, readOnly bool, fn func(*gorm.DB) error) error {
	return facts.Transaction(ctx, b.DB, readOnly, fn)
}

// Pool is the stocks of a run and the pool file's date.
type Pool struct {
	AsOf    string   `json:"as_of"`
	Tickers []string `json:"tickers"`
}

type poolFile struct {
	asOf    string
	tickers []string
	classes [][]string
}

func (b Backtest) readPoolFile() (poolFile, error) {
	var raw struct {
		AsOf    *string    `json:"as_of"`
		Tickers []string   `json:"tickers"`
		Classes [][]string `json:"share_classes"`
	}
	data, err := os.ReadFile(b.PoolPath)
	if err == nil {
		err = json.Unmarshal(data, &raw)
	}
	if err == nil && (raw.AsOf == nil || raw.Tickers == nil) {
		err = errors.New("as_of and tickers are required")
	}
	if err != nil {
		return poolFile{}, &Failed{Reason: fmt.Sprintf("cannot read the backtest pool file %s: %v", b.PoolPath, err)}
	}
	clean := func(list []string) []string {
		out := make([]string, len(list))
		for i, item := range list {
			out[i] = strings.ToUpper(strings.TrimSpace(item))
		}
		return out
	}
	out := poolFile{asOf: *raw.AsOf, tickers: clean(raw.Tickers)}
	for _, group := range raw.Classes {
		out.classes = append(out.classes, clean(group))
	}
	return out, nil
}

// Pool is the file's tickers plus the current watchlist and holdings, without the benchmark and the sector ETFs,
// ascending. Of every share_classes group only one ticker stays: the one watched or held, otherwise the one the file
// lists.
func (b Backtest) Pool(conn *gorm.DB) (Pool, error) {
	listed, err := b.readPoolFile()
	if err != nil {
		return Pool{}, err
	}
	targets, err := facts.CollectionTargets(conn, b.Config) // the daily job's own reading of watchlist and holdings
	if err != nil {
		return Pool{}, err
	}
	wanted, chosen := map[string]bool{}, map[string]bool{}
	for _, ticker := range append(append([]string{}, targets.Pool...), targets.Holdings...) {
		wanted[ticker], chosen[ticker] = true, true
	}
	for _, ticker := range listed.tickers {
		chosen[ticker] = true
	}
	for _, group := range listed.classes {
		var present, preferred, inFile []string
		for _, ticker := range group {
			if !chosen[ticker] {
				continue
			}
			present = append(present, ticker)
			if wanted[ticker] {
				preferred = append(preferred, ticker)
			}
			if slices.Contains(listed.tickers, ticker) {
				inFile = append(inFile, ticker)
			}
		}
		if len(present) < 2 {
			continue
		}
		slices.Sort(preferred)
		keep := present[0]
		switch {
		case len(preferred) > 0:
			keep = preferred[0]
		case len(inFile) > 0:
			keep = inFile[0]
		}
		for _, ticker := range present {
			if ticker != keep {
				delete(chosen, ticker)
			}
		}
	}
	delete(chosen, benchmark)
	for _, etf := range b.Config.V3.SectorETFs {
		delete(chosen, etf)
	}
	out := Pool{AsOf: listed.asOf, Tickers: []string{}}
	for ticker := range chosen {
		out.Tickers = append(out.Tickers, ticker)
	}
	slices.Sort(out.Tickers)
	return out, nil
}

func (b Backtest) market() ([]string, error) {
	tickers, err := b.Market()
	if err != nil {
		return nil, &Failed{Reason: fmt.Sprintf("cannot read the Nasdaq 100 file: %v", err)}
	}
	return tickers, nil
}

// SectorTargets are the stocks that need a sector classification: the pool and the market stocks, ascending (the
// benchmark has none).
func (b Backtest) SectorTargets(pool Pool) ([]string, error) {
	market, err := b.market()
	if err != nil {
		return nil, err
	}
	out := append(append([]string{}, pool.Tickers...), market...)
	slices.Sort(out)
	return slices.DeleteFunc(slices.Compact(out), func(t string) bool { return t == benchmark }), nil
}

// FetchTargets is what a fetch gets bars for: the benchmark first (industry strength reads it), then the pool and the
// market stocks, which may be missing from a pool that kept another share class.
func (b Backtest) FetchTargets(pool Pool) ([]string, error) {
	rest, err := b.SectorTargets(pool)
	return append([]string{benchmark}, rest...), err
}

// Reasons are the failures in the order the stocks were tried.
type Reasons []struct{ Ticker, Reason string }

// MarshalJSON writes {ticker: reason} in that order.
func (r Reasons) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	out.WriteByte('{')
	for i, failure := range r {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := encoder.Encode(failure.Ticker); err != nil {
			return nil, err
		}
		out.WriteByte(':')
		if err := encoder.Encode(failure.Reason); err != nil {
			return nil, err
		}
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func (r *Reasons) add(ticker, reason string) {
	*r = append(*r, struct{ Ticker, Reason string }{ticker, reason})
}

// BarsResult is what a fetch stored and what it could not.
type BarsResult struct {
	Fetched []string `json:"fetched"`
	Failed  Reasons  `json:"failed"`
}

// fromMarketdata says whether a failed call ends the whole command; otherwise it is one stock's failure.
func fromMarketdata(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, marketdata.ErrUnavailable):
		return &facts.Unavailable{Reason: err.Error()}
	case errors.Is(err, marketdata.ErrUnreachable):
		return &Failed{Reason: "marketdata 不可达"}
	}
	return nil
}

func upperUnique(tickers []string) []string {
	var out []string
	for _, ticker := range tickers {
		if ticker = strings.ToUpper(ticker); !slices.Contains(out, ticker) {
			out = append(out, ticker)
		}
	}
	return out
}

func storedBars(answer marketdata.BarsResponse) ([]repository.BacktestBar, error) {
	out := make([]repository.BacktestBar, len(answer.Bars))
	for i, bar := range answer.Bars {
		day, err := time.Parse(time.DateOnly, bar.Date)
		if err != nil {
			return nil, fmt.Errorf("bar date %q: %w", bar.Date, err)
		}
		out[i] = repository.BacktestBar{Date: day, Open: decimal.Decimal(bar.Open), High: decimal.Decimal(bar.High),
			Low: decimal.Decimal(bar.Low), Close: decimal.Decimal(bar.Close), AdjClose: decimal.Decimal(bar.AdjClose),
			Volume: bar.Volume}
	}
	return out, nil
}

// FetchBars gets each stock's whole history (backtest.fetch_start to the latest closed session) through marketdata and
// replaces its stored backtest bars, one transaction per stock. A failed fetch stores nothing, so the bars already
// there stay. onlyMissing skips the stocks that have bars (to continue after an interruption).
func (b Backtest) FetchBars(ctx context.Context, tickers []string, now time.Time, onlyMissing bool) (BarsResult, error) {
	out := BarsResult{Fetched: []string{}, Failed: Reasons{}}
	end := calendar.LatestClosedSession(now).Format(time.DateOnly)
	todo := upperUnique(tickers)
	if onlyMissing {
		var have map[string]time.Time
		if err := b.tx(ctx, true, func(conn *gorm.DB) (err error) {
			have, err = repository.BacktestTickers(conn)
			return err
		}); err != nil {
			return out, err
		}
		todo = slices.DeleteFunc(todo, func(t string) bool { _, found := have[t]; return found })
	}
	for i, ticker := range todo {
		answer, err := b.Marketdata.BacktestBars(ctx, marketdata.BarsRequest{Ticker: ticker,
			Start: b.Config.Backtest.FetchStart, End: end})
		if err != nil {
			if fatal := fromMarketdata(ctx, err); fatal != nil {
				return out, fatal
			}
		}
		var bars []repository.BacktestBar
		if err == nil {
			bars, err = storedBars(answer)
		}
		if err == nil {
			err = b.tx(ctx, false, func(conn *gorm.DB) error { return repository.ReplaceBars(conn, ticker, bars, now) })
		}
		var unavailable *facts.Unavailable
		if errors.As(err, &unavailable) || ctx.Err() != nil {
			return out, err
		}
		if err != nil {
			reason := httpx.SanitizeReason(err.Error())
			out.Failed.add(ticker, reason)
			b.say("[%d/%d] %s 失败：%s", i+1, len(todo), ticker, reason)
			continue
		}
		out.Fetched = append(out.Fetched, ticker)
		b.say("[%d/%d] %s %d 根日线", i+1, len(todo), ticker, len(bars))
	}
	return out, nil
}

// SectorsResult is the classifications appended and the stocks left unclassified.
type SectorsResult struct {
	Added  []string `json:"added"`
	Failed Reasons  `json:"failed"`
}

// FillSectors asks marketdata to classify the stocks that have no classification yet, in one request so the SEC
// ticker table is read once; the progress lines therefore come when it answers.
func (b Backtest) FillSectors(ctx context.Context, tickers []string, now time.Time) (SectorsResult, error) {
	out := SectorsResult{Added: []string{}, Failed: Reasons{}}
	wanted := upperUnique(tickers)
	var todo []string
	if err := b.tx(ctx, true, func(conn *gorm.DB) error {
		known, err := repository.Sectors(conn, wanted, now)
		for _, ticker := range wanted {
			if _, found := known[ticker]; !found {
				todo = append(todo, ticker)
			}
		}
		return err
	}); err != nil || len(todo) == 0 {
		return out, err
	}
	answer, err := b.Marketdata.BacktestSectors(ctx, marketdata.SectorsRequest{Tickers: todo, Now: now})
	if err != nil {
		if fatal := fromMarketdata(ctx, err); fatal != nil {
			return out, fatal
		}
		return out, &Failed{Reason: "行业分类失败：" + httpx.SanitizeReason(err.Error())}
	}
	for i, ticker := range todo {
		if reason, failed := answer.Failed[ticker]; failed {
			out.Failed.add(ticker, reason)
			b.say("[%d/%d] %s 行业分类失败：%s", i+1, len(todo), ticker, reason)
			continue
		}
		if !slices.Contains(answer.Added, ticker) {
			continue // classified meanwhile
		}
		out.Added = append(out.Added, ticker)
		group := answer.Groups[ticker]
		if group == "" {
			group = "未分类"
		}
		b.say("[%d/%d] %s 行业分类 %s", i+1, len(todo), ticker, group)
	}
	return out, nil
}
