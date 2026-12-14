package yahoo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/wnjoon/go-yfinance/pkg/client"
)

func TestFoundationYahooSplit(t *testing.T) {
	ny := func(d int) time.Time { return time.Date(2024, 6, d, 0, 0, 0, 0, newYork) }
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Query().Get("period2") != strconv.FormatInt(ny(12).Unix(), 10) || r.URL.Path != "/v8/finance/chart/NVDA" {
			t.Errorf("%s", r.URL)
		}
		fmt.Fprintf(w, `{"chart":{"result":[{"meta":{"symbol":"NVDA","currency":"USD","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","instrumentType":"EQUITY","firstTradeDate":917015400,"regularMarketTime":%d},"timestamp":[%d,%d],"indicators":{"quote":[{"open":[120,121],"high":[122,125],"low":[119,120],"close":[120.8,121],"volume":[null,0]}],"adjclose":[{"adjclose":[120.7,120.9]}]},"events":{"splits":{"split":{"date":%d,"numerator":10,"denominator":1,"splitRatio":"10:1"}}}}],"error":null}}`, ny(10).Add(9*time.Hour).Unix(), ny(7).Add(9*time.Hour).Unix(), ny(10).Add(9*time.Hour).Unix(), ny(10).Add(9*time.Hour).Unix())
	}))
	defer server.Close()
	c, err := New(Options{Foundation: feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return ny(11) }}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	result, err := c.Fetch(context.Background(), feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Zone: "America/New_York", Start: ny(7), End: ny(7), Basis: ny(11)})
	if err != nil || calls != 1 || len(result.Attempts) != 1 || len(result.Bars) != 1 || len(result.Actions) != 0 || len(result.TailActions) != 1 || !result.SplitChainComplete {
		t.Fatalf("calls=%d %+v %v", calls, result, err)
	}
	if result.Basis.Format(time.DateOnly) != "2024-06-11" || result.TailActions[0].SplitFactor.String() != "10" || result.Bars[0].PriceBasis != feed.SplitAdjusted || result.Bars[0].Volume != nil {
		t.Fatalf("%+v", result)
	}
}

func TestFoundationFeed(t *testing.T) {
	req := feed.Request{Symbol: "0005.HK", Market: "HK", AssetType: "stock", Zone: "Asia/Hong_Kong", Start: time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC), End: time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)}
	req.Basis = req.End
	loc, _ := time.LoadLocation(req.Zone)
	response := func(symbol, instrument string) string {
		return fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":%q,"currency":"HKD","exchangeName":"HKG","exchangeTimezoneName":"Asia/Hong_Kong","instrumentType":%q},"timestamp":[%d],"indicators":{"quote":[{"open":[70],"high":[71],"low":[69],"close":[70],"volume":[0]}]}}]}}`, symbol, instrument, time.Date(2025, 1, 2, 1, 0, 0, 0, loc).Unix())
	}
	for _, tc := range []struct {
		symbol, kind string
		ok           bool
	}{{"0005.HK", "EQUITY", true}, {"0006.HK", "EQUITY", false}, {"0005.HK", "ETF", false}} {
		t.Run(tc.symbol+tc.kind, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, response(tc.symbol, tc.kind)) }))
			defer server.Close()
			c, err := New(Options{Foundation: feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return req.Basis }}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			got, err := c.Fetch(context.Background(), req)
			if (err == nil) != tc.ok || len(got.Attempts) != 1 {
				t.Fatalf("%+v %v", got, err)
			}
			if tc.ok && (len(got.Bars) != 1 || got.Bars[0].Date != req.Start || got.Bars[0].AdjClose != nil || got.Bars[0].Volume == nil) {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestFoundationYahooTruncatedChain(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2024, 6, d, 12, 0, 0, 0, newYork) }
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"chart":{"result":[{"meta":{"symbol":"NVDA","currency":"USD","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","instrumentType":"EQUITY","regularMarketTime":%d},"timestamp":[%d],"indicators":{"quote":[{"open":[120],"high":[122],"low":[119],"close":[120.8],"volume":[1]}]}}]}}`, day(11).Unix(), day(7).Unix())
	}))
	defer server.Close()
	c, err := New(Options{Foundation: feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return day(11) }}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r, err := c.Fetch(context.Background(), feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: day(7), End: day(7), Basis: day(7)})
	if err != nil || len(r.Bars) != 1 || !r.BarsComplete || r.SplitChainComplete || r.ActionsComplete || !r.Basis.Equal(feed.Date(day(11))) || len(r.Gaps) < 2 {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestFoundationYahooHongKongPlaceholder(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Hong_Kong")
	if err != nil {
		t.Fatal(err)
	}
	stamp := func(date string) int64 {
		d := feed.DateField(date)
		return time.Date(d.Year(), d.Month(), d.Day(), 9, 30, 0, 0, loc).Unix()
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"chart":{"result":[{"meta":{"symbol":"0700.HK","currency":"HKD","exchangeName":"HKG","exchangeTimezoneName":"Asia/Hong_Kong","instrumentType":"EQUITY","regularMarketTime":%d},"timestamp":[%d,%d,%d],"indicators":{"quote":[{"open":[419,419.79999,416],"high":[419,419.79999,425],"low":[419,419.79999,413.6],"close":[419,419.79999,416],"volume":[1200,0,20733037]}]}}]}}`, stamp("2025-01-02"), stamp("2024-12-30"), stamp("2024-12-31"), stamp("2025-01-02"))
	}))
	defer server.Close()
	c, err := New(Options{Foundation: feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return time.Unix(stamp("2025-01-02"), 0) }}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	from, to := feed.DateField("2024-12-30"), feed.DateField("2025-01-02")
	r, err := c.Fetch(context.Background(), feed.Request{Symbol: "0700.HK", Market: "HK", AssetType: "stock", Start: from, End: to})
	if err != nil || r.BarsComplete || !r.SplitChainComplete || len(r.Bars) != 2 || !r.Bars[0].Date.Equal(from) || !r.Bars[1].Date.Equal(to) || r.Bars[1].Close.String() != "416" {
		t.Fatalf("%+v %v", r, err)
	}
	if len(r.Gaps) == 0 || r.Gaps[0].Kind != "bars" || !r.Gaps[0].Start.Equal(feed.DateField("2024-12-31")) {
		t.Fatalf("missing half-day gap: %+v", r.Gaps)
	}
	bar := r.Gaps[0].ObservedBar
	if bar == nil || bar.Close.String() != "419.79999" || !bar.Volume.IsZero() {
		t.Fatalf("missing rejected source observation: %+v", bar)
	}
}

func TestFoundationYahooSharedAuthenticatedChart(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2024, 6, d, 12, 0, 0, 0, newYork) }
	for _, kind := range []string{"EQUITY", "ETF", ""} {
		t.Run("instrument="+kind, func(t *testing.T) {
			calls := 0
			body := fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":"NVDA","currency":"USD","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","instrumentType":%q,"regularMarketTime":%d},"timestamp":[%d,%d],"indicators":{"quote":[{"open":[120,121],"high":[122,125],"low":[119,120],"close":[120.8,121],"volume":[0,1]}]},"events":{"splits":{"s":{"date":%d,"numerator":10,"denominator":1}},"capitalGains":{"g":{"date":%d,"amount":1.25}}}}]}}`, kind, day(10).Unix(), day(7).Unix(), day(10).Unix(), day(10).Unix(), day(7).Unix())
			authCalls := 0
			live := &liveSource{
				crumb: func() (string, error) { authCalls++; return "fixture-crumb", nil },
				chartGet: func(address string, params url.Values) (*client.Response, error) {
					calls++
					if address != chartURL+"NVDA" || params.Get("period2") != strconv.FormatInt(midnight(day(11), newYork).Unix(), 10) || params.Get("crumb") != "fixture-crumb" {
						t.Errorf("unexpected authenticated chart request %s %v", address, params)
					}
					return &client.Response{StatusCode: 200, Body: body}, nil
				},
			}
			c := &Client{source: live, foundationOptions: feed.Options{Now: func() time.Time { return day(10) }, Limiter: feed.NewLimiter(0)}}
			req := feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: day(7), End: day(7)}
			r, legacy, err := c.FetchWithLegacy(context.Background(), req)
			if authCalls != 1 || calls != 1 || len(r.Attempts) != 1 || legacy.Err != nil || len(legacy.Bars) != 1 || legacy.Bars[0].Close.String() != "120.8" || !legacy.Bars[0].AdjClose.Equal(legacy.Bars[0].Close) || len(legacy.Skipped) != 0 {
				t.Fatalf("calls=%d foundation=%+v legacy=%+v err=%v", calls, r, legacy, err)
			}
			raw, parseErr := parseChart("NVDA", body)
			if parseErr != nil || len(raw) != 2 || raw[0].CapitalGains != 1.25 || legacy.Bars[0].Volume != raw[0].Volume {
				t.Fatalf("raw=%+v legacy=%+v err=%v", raw, legacy, parseErr)
			}
			previous := legacy.Bars[0]
			if !previous.Date.Equal(feed.Date(day(7))) || previous.Open.String() != "120" || previous.High.String() != "122" || previous.Low.String() != "119" || previous.SplitFactor.String() != "1" {
				t.Fatalf("legacy projection changed: %+v", previous)
			}
			if kind != "EQUITY" {
				if err == nil || len(r.Bars) != 0 || r.Metadata.AssetType != "" {
					t.Fatalf("unproven stock leaked: %+v %v", r, err)
				}
				return
			}
			if err != nil || len(r.Bars) != 1 || r.Bars[0].AdjClose != nil || len(r.Actions) != 0 || len(r.TailActions) != 1 || !r.SplitChainComplete {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
}

func TestFoundationYahooAuthenticatedFailureAttempt(t *testing.T) {
	for _, status := range []int{429, 503} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			calls := 0
			live := &liveSource{crumb: func() (string, error) { return "fixture-crumb", nil }, chartGet: func(_ string, q url.Values) (*client.Response, error) {
				calls++
				if q.Get("crumb") != "fixture-crumb" {
					t.Error("missing crumb")
				}
				return &client.Response{StatusCode: status, Body: "private fixture-crumb"}, nil
			}}
			c := &Client{source: live, foundationOptions: feed.Options{Limiter: feed.NewLimiter(0)}}
			d := feed.DateField("2024-06-07")
			r, old, err := c.FetchWithLegacy(context.Background(), feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: d, End: d})
			if err == nil || old.Err == nil || calls != 1 || len(r.Attempts) != 1 || r.Attempts[0].Status != status || r.Attempts[0].Kind != httpx.KindForStatus(status) || strings.Contains(err.Error(), "fixture-crumb") {
				t.Fatalf("%+v %+v %v", r, old, err)
			}
		})
	}
}

func TestFoundationYahooCancelsWhileChartInFlight(t *testing.T) {
	for _, deadline := range []bool{false, true} {
		name := "caller cancellation"
		if deadline {
			name = "deadline"
		}
		t.Run(name, func(t *testing.T) {
			day := time.Date(2024, 6, 7, 12, 0, 0, 0, newYork)
			opts := feed.Options{Limiter: feed.NewLimiter(0), Now: func() time.Time { return day }}
			occupied, hold := make(chan struct{}), make(chan struct{})
			defer close(hold)
			go func() {
				_ = opts.RunLimited(context.Background(), "yfinance", func() error { close(occupied); <-hold; return nil })
			}()
			<-occupied
			started, release := make(chan struct{}), make(chan struct{}, 1)
			defer func() {
				select {
				case release <- struct{}{}:
				default:
				}
			}()
			var calls atomic.Int32
			body := fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":"NVDA","currency":"USD","exchangeName":"NMS","exchangeTimezoneName":"America/New_York","instrumentType":"EQUITY","regularMarketTime":%d},"timestamp":[%d],"indicators":{"quote":[{"open":[120],"high":[122],"low":[119],"close":[121],"volume":[100]}]}}]}}`, day.Unix(), day.Unix())
			live := &liveSource{crumb: func() (string, error) { return "fixture-crumb", nil }, chartGet: func(_ string, _ url.Values) (*client.Response, error) {
				if calls.Add(1) == 1 {
					close(started)
					<-release
				}
				return &client.Response{StatusCode: 200, Body: body}, nil
			}}
			c := &Client{source: live, foundationOptions: opts}
			req := feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: day, End: day}
			ctx, cancel := context.WithCancel(context.Background())
			expect := context.Canceled
			if deadline {
				cancel()
				ctx, cancel = context.WithTimeout(context.Background(), 500*time.Millisecond)
				expect = context.DeadlineExceeded
			}
			defer cancel()
			type outcome struct {
				result feed.Result
				legacy LegacyHistory
				err    error
			}
			done := make(chan outcome, 1)
			go func() { r, legacy, e := c.FetchWithLegacy(ctx, req); done <- outcome{r, legacy, e} }()
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("chart GET did not start")
			}
			if !deadline {
				cancel()
			}
			var got outcome
			select {
			case got = <-done:
			case <-time.After(time.Second):
				t.Fatal("caller still waiting for the blocked Chart GET")
			}
			if !errors.Is(got.err, expect) || !errors.Is(got.legacy.Err, expect) || len(got.result.Bars) != 0 || len(got.legacy.Bars) != 0 {
				t.Fatalf("%+v", got)
			}
			if len(got.result.Attempts) != 1 {
				t.Fatalf("missing actual attempt: %+v", got.result.Attempts)
			}
			attempt := got.result.Attempts[0]
			kind, _ := httpx.Classify(expect)
			if attempt.N != 1 || attempt.Source != "yfinance" || attempt.Status != 0 || attempt.Kind != kind {
				t.Fatalf("%+v", attempt)
			}
			waiting, stopWaiting := context.WithTimeout(context.Background(), 60*time.Millisecond)
			defer stopWaiting()
			if err := opts.RunLimited(waiting, "yfinance", func() error { t.Error("canceled GET released its slot before exiting"); return nil }); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("slot wait: %v", err)
			}
			release <- struct{}{}
			available, stopAvailable := context.WithTimeout(context.Background(), time.Second)
			defer stopAvailable()
			if err := opts.RunLimited(available, "yfinance", func() error { return nil }); err != nil {
				t.Fatalf("completed GET did not release slot: %v", err)
			}
			if calls.Load() != 1 || got.result.Attempts[0] != attempt {
				t.Fatalf("late response changed attempt or retried: %d %+v", calls.Load(), got.result.Attempts)
			}
		})
	}
}

func TestFoundationYahooCancelsDuringChartAuthentication(t *testing.T) {
	entered, unblock := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	})
	var requests atomic.Int32
	live := &liveSource{
		crumb: func() (string, error) { close(entered); <-unblock; return "fixture-crumb", nil },
		chartGet: func(_ string, _ url.Values) (*client.Response, error) {
			requests.Add(1)
			return &client.Response{StatusCode: 200}, nil
		},
	}
	day := feed.DateField("2024-06-07")
	c := &Client{source: live, foundationOptions: feed.Options{Limiter: feed.NewLimiter(0)}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		r, err := c.Fetch(ctx, feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: day, End: day})
		if len(r.Attempts) != 0 || len(r.Bars) != 0 {
			done <- fmt.Errorf("authentication fabricated a chart result: %+v", r)
			return
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("authentication did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("fetch: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("caller still waiting for authentication")
	}
	close(unblock)
	available, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	if err := c.foundationOptions.RunLimited(available, "yfinance", func() error { return nil }); err != nil {
		t.Fatalf("authentication slot not released: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatal("chart sent during canceled authentication")
	}
}
