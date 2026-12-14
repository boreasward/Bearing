package tiingo

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func TestFoundationFeed(t *testing.T) {
	fixture, err := os.ReadFile("testdata/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	day := func(d int) time.Time { return time.Date(2024, 6, d, 0, 0, 0, 0, time.UTC) }
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Token fixture-key" || strings.Contains(r.URL.String(), "fixture-key") {
			t.Error("token placement")
		}
		switch r.URL.Path {
		case "/tiingo/daily/NVDA":
			fmt.Fprint(w, `{"ticker":"NVDA","name":"NVIDIA","exchangeCode":"NASDAQ","startDate":"1999-01-22","endDate":"2024-06-11"}`)
		case "/tiingo/daily/NVDA/prices":
			if r.URL.Query().Get("startDate") != "2024-06-07" || r.URL.Query().Get("endDate") != "2024-06-11" {
				t.Error(r.URL.RawQuery)
			}
			fmt.Fprint(w, string(fixture))
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	req := feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Zone: "America/New_York", Start: day(7), End: day(7), Basis: day(11)}
	options := feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return day(11).Add(12 * time.Hour) }, Quota: feed.NewQuota(feed.QuotaLimits{})}
	options.Credentials = func() (feed.Credentials, error) { return feed.Credentials{}, nil }
	if _, err := New(options).Fetch(context.Background(), req); err == nil || calls != 0 {
		t.Fatalf("unconfigured attempts=%d err=%v", calls, err)
	}
	options.IsVerifiedStock = func(req feed.Request) bool { return req.Symbol == "NVDA" }
	options.Credentials = func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil }
	result, err := New(options).Fetch(context.Background(), req)
	if err != nil || len(result.Bars) != 1 || len(result.Actions) != 0 || len(result.TailActions) != 1 || !result.SplitChainComplete || len(result.Attempts) != 2 {
		t.Fatalf("%+v %v", result, err)
	}
	b := result.Bars[0]
	if b.PriceBasis != feed.Raw || b.Close.String() != "1208" || b.AdjClose.String() != "120.8" || b.Volume == nil || !b.Volume.IsZero() || b.Turnover != nil {
		t.Fatal(b)
	}
	req.Symbol = "NVDA"
	req.Market = "CN"
	req.Zone = "Asia/Shanghai"
	if _, err := New(options).Fetch(context.Background(), req); err == nil || calls != 2 {
		t.Fatalf("unverified market attempts=%d err=%v", calls, err)
	}
}

func TestFoundationTiingo429(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "60")
		http.Error(w, "echo: fixture-key", 429)
	}))
	defer server.Close()
	options := feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Quota: feed.NewQuota(feed.QuotaLimits{}), Credentials: func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil }}
	req := feed.Request{Symbol: "AAPL", Market: "US", AssetType: "stock", Zone: "America/New_York"}
	_, err := New(options).Lookup(context.Background(), req)
	if kind, status := httpx.Classify(err); kind != httpx.HTTP429 || status != 429 || strings.Contains(err.Error(), "fixture-key") {
		t.Fatalf("%q %d %v", kind, status, err)
	}
	_, err = New(options).Lookup(context.Background(), req)
	if kind, status := httpx.Classify(err); kind != httpx.HTTP429 || status != 0 {
		t.Fatalf("cooldown: %q %d %v", kind, status, err)
	}
}

func TestFoundationTiingoUnconfirmedType(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.HasSuffix(r.URL.Path, "/prices") {
			t.Error("prices requested for unconfirmed instrument")
		}
		fmt.Fprint(w, `{"ticker":"SPY","name":"SPDR S&P 500 ETF Trust","exchangeCode":"NYSE ARCA"}`)
	}))
	defer server.Close()
	opts := feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Quota: feed.NewQuota(feed.QuotaLimits{}), Credentials: func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil }}
	day := time.Date(2024, 6, 7, 0, 0, 0, 0, time.UTC)
	r, err := New(opts).Fetch(context.Background(), feed.Request{Symbol: "SPY", Market: "US", AssetType: "stock", Start: day, End: day})
	if err == nil || calls != 1 || len(r.Attempts) != 1 || len(r.Bars) != 0 {
		t.Fatalf("calls=%d bars=%d err=%v", calls, len(r.Bars), err)
	}
}

func TestFoundationTiingoChinaIsDisabled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("unverified mainland China ticker reached Tiingo")
		w.WriteHeader(500)
	}))
	defer server.Close()
	opts := feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Quota: feed.NewQuota(feed.QuotaLimits{}), Credentials: func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil }, IsVerifiedStock: func(feed.Request) bool { return true }}
	c := New(opts)
	day := feed.DateField("2025-07-29")
	req := feed.Request{Symbol: "600519", Market: "CN", AssetType: "stock", Zone: "Asia/Shanghai", Start: day, End: day}
	if r, err := c.Fetch(context.Background(), req); err == nil || len(r.Attempts) != 0 {
		t.Fatalf("Fetch attempts=%v err=%v", r.Attempts, err)
	}
	if m, err := c.Lookup(context.Background(), req); err == nil || len(m.Attempts) != 0 {
		t.Fatalf("Lookup attempts=%v err=%v", m.Attempts, err)
	}
}

func TestFoundationTiingoSessionCoverage(t *testing.T) {
	for _, tc := range []struct {
		name                                string
		days                                []int
		end, basis                          int
		closedMonday, wantChain, wantWindow bool
		wantBars                            int
	}{
		{"missing split session", []int{7, 11}, 7, 11, false, false, true, 1},
		{"only tail", []int{11}, 7, 11, false, false, false, 0},
		{"weekend after Friday", []int{7}, 9, 9, false, true, true, 1},
		{"confirmed weekday closure", []int{7, 11}, 11, 11, true, true, true, 2},
		{"window gap", []int{7, 11}, 11, 11, false, false, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			day := func(n int) time.Time { return time.Date(2024, 6, n, 0, 0, 0, 0, time.UTC) }
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasSuffix(r.URL.Path, "/prices") {
					fmt.Fprintf(w, `{"ticker":"NVDA","exchangeCode":"NASDAQ","assetType":"stock","startDate":"1999-01-22","endDate":%q}`, day(tc.days[len(tc.days)-1]).Format(time.DateOnly))
					return
				}
				fmt.Fprint(w, "[")
				for i, n := range tc.days {
					if i > 0 {
						fmt.Fprint(w, ",")
					}
					fmt.Fprintf(w, `{"date":%q,"open":120,"high":122,"low":119,"close":121,"splitFactor":1,"divCash":0}`, day(n).Format(time.DateOnly))
				}
				fmt.Fprint(w, "]")
			}))
			defer server.Close()
			opts := feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Quota: feed.NewQuota(feed.QuotaLimits{}), Now: func() time.Time { return day(tc.basis).Add(16 * time.Hour) }, Credentials: func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil }}
			if tc.closedMonday {
				opts.TradingSession = func(_ feed.Request, d time.Time) (bool, bool) { return false, d.Equal(day(10)) }
			}
			r, err := New(opts).Fetch(context.Background(), feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: day(7), End: day(tc.end), Basis: day(tc.basis)})
			if len(r.Bars) != tc.wantBars || (err != nil) != (tc.wantBars == 0) || r.SplitChainComplete != tc.wantChain || r.ActionsComplete != tc.wantWindow || r.SplitsComplete != tc.wantWindow || r.DividendsComplete != tc.wantWindow {
				t.Fatalf("%+v %v", r, err)
			}
		})
	}
}

func TestFoundationTiingoReloadBetweenRequests(t *testing.T) {
	calls, loads := 0, 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Token fixture-key" {
			t.Error("unexpected credentials")
		}
		fmt.Fprint(w, `{"ticker":"NVDA","assetType":"stock","exchangeCode":"NASDAQ"}`)
	}))
	defer srv.Close()
	opts := feed.Options{BaseURL: srv.URL, Limiter: feed.NewLimiter(0), Quota: feed.NewQuota(feed.QuotaLimits{}), Credentials: func() (feed.Credentials, error) {
		loads++
		if loads == 1 {
			return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil
		}
		return feed.Credentials{}, nil
	}}
	day := feed.DateField("2024-06-07")
	r, err := New(opts).Fetch(context.Background(), feed.Request{Symbol: "NVDA", Market: "US", AssetType: "stock", Start: day, End: day})
	if err == nil || !strings.Contains(err.Error(), "TIINGO_API_KEY is not configured") || calls != 1 || loads != 2 || len(r.Attempts) != 1 {
		t.Fatalf("calls=%d loads=%d attempts=%v err=%v", calls, loads, r.Attempts, err)
	}
}
