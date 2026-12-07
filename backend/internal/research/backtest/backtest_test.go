package backtest_test

// The backtest against the Python one (contracts/scenarios/backtest.*): the same stored bars give the same pool, the
// same run row and the same trades. Fetching goes through a stand-in for marketdata.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	domain "github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/research/backtest"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
)

type call struct {
	Now      time.Time           `json:"now"`
	Config   json.RawMessage     `json:"config"`
	PoolFile json.RawMessage     `json:"pool_file"`
	Market   []string            `json:"market"`
	Tables   map[string][]string `json:"tables"`
}

type want struct {
	Pool          json.RawMessage `json:"pool"`
	FetchTargets  []string        `json:"fetch_targets"`
	SectorTargets []string        `json:"sector_targets"`
	Result        json.RawMessage `json:"result"`
	Error         *string         `json:"error"`
	Progress      []string        `json:"progress"`
	Runs          []string        `json:"runs"`
	Trades        []string        `json:"trade_rows"`
}

func scenario(t *testing.T, name string) (call, want) {
	t.Helper()
	c := golden.Named(t, golden.LoadContract(t, "scenarios"), name)
	var in struct {
		Calls []call `json:"calls"`
	}
	c.Decode(t, &in)
	var out struct {
		Calls []want `json:"calls"`
	}
	if err := json.Unmarshal(c.Output, &out); err != nil {
		t.Fatal(err)
	}
	return in.Calls[0], out.Calls[0]
}

func file(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// setup is a backtest over the case's rows; lines collects what it prints.
func setup(t *testing.T, in call, lines *[]string) backtest.Backtest {
	t.Helper()
	conn := dbtest.Migrated(t)
	dbtest.LoadRows(t, conn, in.Tables)
	cfg, err := config.LoadAssistant(file(t, "assistant.json", in.Config))
	if err != nil {
		t.Fatal(err)
	}
	return backtest.Backtest{DB: conn, Config: cfg, PoolPath: file(t, "backtest.json", in.PoolFile),
		Market:   func() ([]string, error) { return in.Market, nil },
		Progress: func(line string) { *lines = append(*lines, line) }}
}

func rows(t *testing.T, conn *gorm.DB, query string) []string {
	t.Helper()
	out := []string{}
	if err := conn.Raw(query).Scan(&out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

func same(t *testing.T, label string, want, got []byte) {
	t.Helper()
	diffs, err := golden.Compare(want, got)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	for i, diff := range diffs {
		if i == 10 {
			t.Errorf("%s: %d differences in total", label, len(diffs))
			break
		}
		t.Errorf("%s: %s", label, diff)
	}
}

func sameRows(t *testing.T, label string, want, got []string) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s: want %d rows, got %d", label, len(want), len(got))
	}
	for i := range want {
		same(t, label, []byte(want[i]), []byte(got[i]))
		if t.Failed() {
			return
		}
	}
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRunMatchesPython(t *testing.T) {
	for _, name := range []string{"backtest.run", "backtest.too_many_missing", "backtest.no_benchmark"} {
		t.Run(name, func(t *testing.T) {
			in, out := scenario(t, name)
			var lines []string
			b := setup(t, in, &lines)
			var pool backtest.Pool
			if err := facts.Transaction(context.Background(), b.DB, true, func(conn *gorm.DB) (err error) {
				pool, err = b.Pool(conn)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			same(t, "pool", out.Pool, encode(t, pool))
			targets, err := b.FetchTargets(pool)
			if err != nil || !slices.Equal(targets, out.FetchTargets) {
				t.Errorf("fetch targets %v %v", targets, err)
			}
			if got, err := b.SectorTargets(pool); err != nil || !slices.Equal(got, out.SectorTargets) {
				t.Errorf("sector targets %v %v", got, err)
			}

			result, err := b.Run(context.Background(), in.Now)
			if out.Error != nil {
				var failed *backtest.Failed
				if !errors.As(err, &failed) || err.Error() != *out.Error {
					t.Fatalf("err = %v, want %s", err, *out.Error)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				same(t, "result", out.Result, encode(t, result))
			}
			if !slices.Equal(lines, out.Progress) {
				t.Errorf("progress:\n got %q\nwant %q", lines, out.Progress)
			}
			sameRows(t, "runs", out.Runs, rows(t, b.DB,
				"SELECT (to_jsonb(t) - '{started_at,finished_at}'::text[])::text FROM v3_backtest_runs t ORDER BY id"))
			sameRows(t, "trades", out.Trades,
				rows(t, b.DB, "SELECT to_jsonb(t)::text FROM v3_backtest_trades t ORDER BY id"))
		})
	}
}

func TestRunBeforeMigration041(t *testing.T) {
	var lines []string
	in, _ := scenario(t, "backtest.run")
	in.Tables = nil
	b := setup(t, in, &lines)
	b.DB = dbtest.MigratedBefore(t, "041")
	var failed *backtest.Failed
	if _, err := b.Run(context.Background(), in.Now); !errors.As(err, &failed) || err.Error() != "数据库还没有执行迁移 041" {
		t.Errorf("err = %v", err)
	}
}

func TestOneBadStockIsReportedAndTooManyFailTheRun(t *testing.T) {
	in, _ := scenario(t, "backtest.run")
	broken := func(bad ...string) func([]indicators.Bar, string, signals.Params, domain.Params,
		*time.Time) ([]domain.TradeRow, error) {
		return func(bars []indicators.Bar, ticker string, p signals.Params, params domain.Params,
			start *time.Time) ([]domain.TradeRow, error) {
			switch {
			case slices.Contains(bad, ticker) && ticker == "TAA":
				panic("boom")
			case slices.Contains(bad, ticker):
				return nil, errors.New("boom")
			}
			return domain.TickerTrades(bars, ticker, p, params, start)
		}
	}

	var lines []string
	b := setup(t, in, &lines)
	b.Replay = broken("TBB")
	result, err := b.Run(context.Background(), in.Now)
	if err != nil || result.Status != "done" || !slices.Contains(lines, "[2/3] TBB 出错：boom") {
		t.Fatal(result, err, lines)
	}
	var report string
	if err := b.DB.Raw("SELECT report::text FROM v3_backtest_runs").Scan(&report).Error; err != nil ||
		!strings.Contains(report, `"errors": {"TBB": "boom"}`) || !strings.Contains(report, `"tickers": ["TAA", "TDD"]`) {
		t.Errorf("%s %v", report, err)
	}

	b = setup(t, in, &lines)
	b.Replay = broken("TAA", "TBB")
	var failed *backtest.Failed
	_, err = b.Run(context.Background(), in.Now)
	if !errors.As(err, &failed) || err.Error() != "4 只股票里有 2 只重放出错，超过 30%：TAA、TBB" {
		t.Fatalf("err = %v", err)
	}
	var status, reason string
	if err := b.DB.Raw("SELECT status, report->>'reason' FROM v3_backtest_runs").Row().Scan(&status, &reason); err != nil ||
		status != "failed" || reason != failed.Error() {
		t.Errorf("%s %s %v", status, reason, err)
	}
}

func TestAnInterruptedRunIsNotLeftRunning(t *testing.T) {
	in, _ := scenario(t, "backtest.run")
	var lines []string
	b := setup(t, in, &lines)
	ctx, cancel := context.WithCancel(context.Background())
	b.Progress = func(line string) {
		if strings.HasPrefix(line, "[1/") {
			cancel()
		}
	}
	if _, err := b.Run(ctx, in.Now); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if got := rows(t, b.DB, "SELECT status FROM v3_backtest_runs"); !slices.Equal(got, []string{"failed"}) {
		t.Errorf("runs %v", got)
	}
}

type fakeMarketdata struct {
	bars    func(marketdata.BarsRequest) (marketdata.BarsResponse, error)
	sectors func(marketdata.SectorsRequest) (marketdata.SectorsResponse, error)
	asked   []string
}

func (f *fakeMarketdata) Collect(context.Context, marketdata.CollectRequest) (marketdata.CollectResponse, error) {
	return marketdata.CollectResponse{}, errors.New("the backtest does not collect")
}

func (f *fakeMarketdata) BacktestBars(_ context.Context, req marketdata.BarsRequest) (marketdata.BarsResponse, error) {
	f.asked = append(f.asked, req.Ticker+" "+req.Start+" "+req.End)
	return f.bars(req)
}

func (f *fakeMarketdata) BacktestSectors(_ context.Context, req marketdata.SectorsRequest) (marketdata.SectorsResponse, error) {
	f.asked = append(f.asked, req.Tickers...)
	return f.sectors(req)
}

func someBars(day string) marketdata.BarsResponse {
	price := indicators.Dec(decimal.RequireFromString("101.500000"))
	return marketdata.BarsResponse{Bars: []marketdata.Bar{{Date: day, Open: price, High: price, Low: price, Close: price,
		AdjClose: indicators.Dec(decimal.RequireFromString("99.12345678")), Volume: 42,
		SplitFactor: indicators.Dec(decimal.New(1, 0))}}}
}

func TestFetchBars(t *testing.T) {
	in, _ := scenario(t, "backtest.run")
	in.Tables = nil
	var lines []string
	b := setup(t, in, &lines)
	client := &fakeMarketdata{bars: func(req marketdata.BarsRequest) (marketdata.BarsResponse, error) {
		switch req.Ticker {
		case "TAA":
			return marketdata.BarsResponse{}, &marketdata.Error{Status: 502, Kind: marketdata.KindFetchFailed,
				Message: "no usable bars for TAA"}
		case "SPY":
			return marketdata.BarsResponse{}, &marketdata.Error{Status: 502, Kind: marketdata.KindFetchFailed,
				Message: "Yahoo 超时"}
		}
		return someBars("2026-11-19"), nil
	}}
	b.Marketdata = client

	got, err := b.FetchBars(context.Background(), []string{"SPY", "taa", "TBB", "TBB"}, in.Now, false)
	if err != nil {
		t.Fatal(err)
	}
	// one ticker's failure is its own line; the failures keep the order the stocks were tried in
	if want := `{"fetched":["TBB"],"failed":{"SPY":"Yahoo 超时","TAA":"no usable bars for TAA"}}`; string(encode(t, got)) != want {
		t.Errorf("result %s", encode(t, got))
	}
	if want := []string{"[1/3] SPY 失败：Yahoo 超时", "[2/3] TAA 失败：no usable bars for TAA", "[3/3] TBB 1 根日线"}; !slices.Equal(lines, want) {
		t.Errorf("progress %q", lines)
	}
	if want := "SPY 2014-07-01 2026-11-20"; client.asked[0] != want {
		t.Errorf("asked %q", client.asked[0])
	}
	stored := rows(t, b.DB, "SELECT concat_ws(' ', ticker, price_date, close, adj_close, volume, "+
		"fetched_at AT TIME ZONE 'UTC') FROM v3_backtest_bars")
	if want := []string{"TBB 2026-11-19 101.500000 99.12345678 42 2026-11-20 22:30:00"}; !slices.Equal(stored, want) {
		t.Errorf("stored %q", stored)
	}

	// only the stocks without bars
	client.asked, lines = nil, nil
	if _, err := b.FetchBars(context.Background(), []string{"TBB", "TCC"}, in.Now, true); err != nil ||
		len(client.asked) != 1 || !strings.HasPrefix(client.asked[0], "TCC ") {
		t.Errorf("%v %v", client.asked, err)
	}

	// marketdata not running stops the command instead of failing six hundred stocks one by one
	client.bars = func(marketdata.BarsRequest) (marketdata.BarsResponse, error) {
		return marketdata.BarsResponse{}, marketdata.ErrUnreachable
	}
	var failed *backtest.Failed
	if _, err := b.FetchBars(context.Background(), []string{"TDD", "SPY"}, in.Now, false); !errors.As(err, &failed) ||
		err.Error() != "marketdata 不可达" {
		t.Errorf("err = %v", err)
	}
	client.bars = func(marketdata.BarsRequest) (marketdata.BarsResponse, error) {
		return marketdata.BarsResponse{}, &marketdata.Error{Status: 503, Kind: marketdata.KindDatabaseUnavailable,
			Message: "数据库不可达"}
	}
	var unavailable *facts.Unavailable
	if _, err := b.FetchBars(context.Background(), []string{"TDD"}, in.Now, false); !errors.As(err, &unavailable) {
		t.Errorf("err = %v", err)
	}
}

func TestFillSectors(t *testing.T) {
	in, _ := scenario(t, "backtest.run")
	var lines []string
	b := setup(t, in, &lines)
	client := &fakeMarketdata{sectors: func(marketdata.SectorsRequest) (marketdata.SectorsResponse, error) {
		return marketdata.SectorsResponse{Added: []string{"NEWA", "NEWC"}, Groups: map[string]string{"NEWA": "半导体"},
			Failed: map[string]string{"NEWB": "SEC 没有这个代码"}}, nil
	}}
	b.Marketdata = client
	got, err := b.FillSectors(context.Background(), []string{"NEWA", "TAA", "newb", "NEWC", "NEWA"}, in.Now)
	if err != nil {
		t.Fatal(err)
	}
	// stocks that already have a classification are left alone
	if want := []string{"NEWA", "NEWB", "NEWC"}; !slices.Equal(client.asked, want) {
		t.Errorf("asked %v", client.asked)
	}
	if want := `{"added":["NEWA","NEWC"],"failed":{"NEWB":"SEC 没有这个代码"}}`; string(encode(t, got)) != want {
		t.Errorf("result %s", encode(t, got))
	}
	if want := []string{"[1/3] NEWA 行业分类 半导体", "[2/3] NEWB 行业分类失败：SEC 没有这个代码", "[3/3] NEWC 行业分类 未分类"}; !slices.Equal(lines, want) {
		t.Errorf("progress %q", lines)
	}

	client.asked = nil
	if got, err := b.FillSectors(context.Background(), []string{"TAA"}, in.Now); err != nil || client.asked != nil ||
		string(encode(t, got)) != `{"added":[],"failed":{}}` {
		t.Errorf("%v %s %v", client.asked, encode(t, got), err)
	}
}

func TestPoolFileProblemsAreAReason(t *testing.T) {
	in, _ := scenario(t, "backtest.run")
	var lines []string
	b := setup(t, in, &lines)
	b.PoolPath = filepath.Join(t.TempDir(), "absent.json")
	var failed *backtest.Failed
	if _, err := b.Run(context.Background(), in.Now); !errors.As(err, &failed) ||
		!strings.HasPrefix(err.Error(), "cannot read the backtest pool file "+b.PoolPath+": ") {
		t.Errorf("err = %v", err)
	}
}
