package collect_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func service(ds collect.Datasources, d func() (collect.Deps, error)) collect.Service {
	return collect.Service{Datasources: func() (collect.Datasources, error) { return ds, nil }, Deps: d,
		Settings: collect.Settings{CollectWorkers: 2, SecWorkers: 2}}
}

func TestServiceWithoutADatabase(t *testing.T) {
	gone := &collect.UnavailableError{Reason: "未配置数据库"}
	s := service(collect.Datasources{}, func() (collect.Deps, error) { return collect.Deps{}, gone })
	_, _, err := s.Collect(context.Background(), collect.Run{}, "daily", []string{"bars"}, collect.TargetFacts{}, nil)
	if !errors.Is(err, gone) {
		t.Errorf("collect: %v", err)
	}
	if _, err := s.BacktestSectors(context.Background(), []string{"NVDA"}, now); !errors.Is(err, gone) {
		t.Errorf("sectors: %v", err)
	}
}

// The named families run in the given order; a daily pass without the universe family has no wide members.
func TestServiceCollectsTheNamedFamilies(t *testing.T) {
	seen := &recorder{targets: map[string][]string{}}
	var written []model.FetchRun
	d := collector(seen, nil, &written).Deps
	s := service(collect.Datasources{}, func() (collect.Deps, error) { return d, nil })
	s.Adapters = func(collect.Datasources) []collect.Adapter { return fakes(seen, nil) }
	rows, status, err := s.Collect(context.Background(), daily(), "daily", []string{"news", "bars"}, facts(), nil)
	if err != nil || len(rows) != 2 || rows[0].Family != "news" || rows[1].Family != "bars" || status.Written != 2 ||
		rows[0].Scope != "daily" || slices.Contains(seen.targets["bars"], "FILE") {
		t.Errorf("daily: %+v %+v %v %v", rows, status, err, seen.targets)
	}
	rows, _, err = s.Collect(context.Background(), daily(), "screen_new_members", []string{"news"},
		collect.TargetFacts{}, []string{"AMD"})
	if err != nil || len(rows) != 1 || rows[0].Scope != "screen_new_members" || rows[0].TargetCount != 1 {
		t.Errorf("extra: %+v %v", rows, err)
	}
	var invalid *collect.InvalidError
	for _, c := range [][2]string{{"daily", "nonsense"}, {"weekly", "bars"}} {
		_, _, err := s.Collect(context.Background(), daily(), c[0], []string{c[1]}, facts(), nil)
		if !errors.As(err, &invalid) {
			t.Errorf("%v: %v", c, err)
		}
	}
}

// oneAnswer gives the same bars to every window.
type oneAnswer struct {
	days  []string
	calls *int
}

func (o oneAnswer) DailyBars(_ context.Context, ticker string, _, _ time.Time) ([]yahoo.Bar, []time.Time, error) {
	*o.calls++
	if len(o.days) == 0 {
		return nil, nil, fmt.Errorf("daily bars of %s: %w", ticker, yahoo.ErrEmpty)
	}
	var out []yahoo.Bar
	for _, day := range o.days {
		six := decimal.RequireFromString("1.500000")
		out = append(out, yahoo.Bar{Date: date(day), Open: six, High: six, Low: six, Close: six, AdjClose: six,
			Volume: 5, SplitFactor: decimal.NewFromInt(1)})
	}
	return out, nil, nil
}

func TestServiceBacktestBars(t *testing.T) {
	start, end := date("2026-12-01"), date("2026-12-04")
	calls := 0
	bars := oneAnswer{days: []string{"2026-12-03", "2026-12-04"}, calls: &calls}
	got, err := service(collect.Datasources{Bars: bars, Sleep: func(time.Duration) {}}, nil).
		BacktestBars(context.Background(), "NVDA", start, end)
	if err != nil || len(got.Rows) != 2 || calls != 1 {
		t.Errorf("%+v %v", got, err)
	}
	calls = 0
	_, err = service(collect.Datasources{Bars: oneAnswer{calls: &calls}, Sleep: func(time.Duration) {}}, nil).
		BacktestBars(context.Background(), "NVDA", start, end)
	// an empty answer is a failure (and fetch-1 does not retry it), never stored as no bars
	if err == nil || calls != 1 {
		t.Errorf("empty: %v after %d calls", err, calls)
	}
}

func TestLegacyBacktestFailureCarriesAllAttempts(t *testing.T) {
	db := disposable(t)
	legacySeedStock(t, db)
	ds := legacySources(t, db, func(*http.Request) (int, string) { return 503, `{}` },
		func(*http.Request) (int, string) { return 401, `{}` }, "test-key")
	_, err := service(ds, nil).BacktestBars(context.Background(), "nvda", legacyFriday, legacyFriday)
	var failure *httpx.Error
	if !errors.As(err, &failure) || failure.Status != 401 || len(failure.Attempts) != 4 {
		t.Fatalf("expected the three Yahoo attempts and the failed Tiingo request: %+v", failure)
	}
	for i, attempt := range failure.Attempts {
		wantSource, wantStatus := "yfinance", 503
		if i == 3 {
			wantSource, wantStatus = "tiingo", 401
		}
		if attempt.N != i+1 || attempt.Source != wantSource || attempt.Status != wantStatus {
			t.Errorf("attempt %d: %+v", i, attempt)
		}
	}
}

// Only unclassified stocks are asked; a failure leaves the stock unclassified and the others go on.
func TestServiceBacktestSectors(t *testing.T) {
	conn := disposable(t)
	d := collect.NewDeps(conn)
	if err := conn.Exec(`INSERT INTO sector_classifications (ticker, sic, "group", source, fetched_at) ` +
		`VALUES ('KNOWN', '3674', 'x', 'sec', now() - interval '1 day')`).Error; err != nil {
		t.Fatal(err)
	}
	var asked []string
	source := sec.New(sec.Options{EvidenceDir: t.TempDir(), UserAgent: "fixture-agent @", Throttle: time.Nanosecond,
		Sleep: func(time.Duration) {}, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			asked = append(asked, r.URL.Path)
			body, status := `{"sic": "3674", "sicDescription": "Semiconductors"}`, 200
			if strings.Contains(r.URL.Path, "company_tickers") {
				body = `{"0": {"cik_str": 2000, "ticker": "SNDK"}}`
			}
			return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
		})})
	group := "电子"
	s := service(collect.Datasources{SEC: source, SectorGroups: func() (map[string]*string, map[string]*string, error) {
		return map[string]*string{"36": &group}, nil, nil
	}}, func() (collect.Deps, error) { return d, nil })
	got, err := s.BacktestSectors(context.Background(), []string{"sndk", "KNOWN", "NOPE", "SNDK"}, time.Now())
	if err != nil || len(got.Added) != 1 || got.Added[0] != "SNDK" || got.Groups["SNDK"] != "电子" ||
		got.Failed["NOPE"] != "SEC 未找到 NOPE 的 CIK" || len(asked) != 2 {
		t.Errorf("%+v %v, asked %v", got, err, asked)
	}
}
