package feed

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func TestFoundationTransport(t *testing.T) {
	var leaked atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked.Store(r.Header.Get("Authorization") != "")
		t.Error("cross-origin redirect followed")
	}))
	defer other.Close()
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Token fixture-key" || strings.Contains(r.URL.String(), "fixture-key") {
			t.Error("token placement")
		}
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer vendor.Close()
	transport := NewTransport("fixture", false, Options{Limiter: NewLimiter(0)})
	var result Result
	_, err := transport.GetJSON(context.Background(), &result, vendor.URL, nil, map[string]string{"Authorization": "Token fixture-key"}, nil)
	if err == nil || leaked.Load() || len(result.Attempts) != 1 || result.Attempts[0].Status != 302 {
		t.Fatalf("attempts=%+v err=%v", result.Attempts, err)
	}
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid:3128")
	t.Setenv("NO_PROXY", "")
	for _, tc := range []struct {
		proxy     string
		wantProxy bool
	}{{"", false}, {"http://cn-proxy.invalid:3128", true}} {
		e := NewTransport("fixture", true, Options{Credentials: func() (Credentials, error) { return Credentials{CNSourceProxy: tc.proxy}, nil }})
		c, err := e.httpClient(Credentials{CNSourceProxy: tc.proxy})
		if err != nil {
			t.Fatal(err)
		}
		p := c.Transport.(*http.Transport).Proxy
		if (p != nil) != tc.wantProxy {
			t.Fatalf("domestic proxy enabled=%t", p != nil)
		}
	}
}

func TestFoundationQuota(t *testing.T) {
	now := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	quota := NewQuota(QuotaLimits{})
	var sent atomic.Int32
	vendor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sent.Add(1); fmt.Fprint(w, `{}`) }))
	defer vendor.Close()
	opts := Options{Now: func() time.Time { return now }, Limiter: NewLimiter(0)}
	var wg sync.WaitGroup
	for n := 0; n < 51; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var result Result
			_, err := NewTransport("tiingo", false, opts).GetJSON(context.Background(), &result, vendor.URL, nil, nil, quota.Gate("AAPL"))
			if err != nil {
				var fetch *httpx.Error
				if !errors.As(err, &fetch) || fetch.Kind != httpx.HTTP429 || len(result.Attempts) != 0 {
					t.Errorf("quota: %v %+v", err, result.Attempts)
				}
			}
		}()
	}
	wg.Wait()
	if sent.Load() != 50 {
		t.Fatalf("sent=%d", sent.Load())
	}
	now = now.Add(time.Hour)
	if err := quota.Gate("NVDA").Allow(now); err != nil {
		t.Fatal(err)
	}
	quota.Gate("NVDA").RateLimited(now, time.Minute)
	if err := quota.Gate("AAPL").Allow(now.Add(time.Second)); err == nil {
		t.Fatal("429 did not cool down another target")
	}
	if err := quota.Gate("AAPL").Allow(now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func TestFoundationQuotaDailyAndMonthly(t *testing.T) {
	now := time.Date(2025, 1, 31, 21, 0, 0, 0, time.UTC)
	q := NewQuota(QuotaLimits{Hourly: 4, Daily: 3, MonthlySymbols: 2})
	for _, symbol := range []string{"AAPL", "NVDA", "aapl"} {
		if err := q.Gate(symbol).Allow(now); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Gate("NVDA").Allow(now.Add(3 * time.Hour)); err == nil {
		t.Fatal("midnight reset rolling day budget")
	}
	for _, symbol := range []string{"AAPL", "NVDA"} {
		if err := q.Gate(symbol).Allow(now.Add(24 * time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Gate("MSFT").Allow(now.Add(24 * time.Hour)); err == nil {
		t.Fatal("monthly distinct symbols not capped")
	}
	if err := q.Gate("MSFT").Allow(now.Add(31 * 24 * time.Hour)); err != nil {
		t.Fatal(err)
	}
}

func TestFoundationTransportCredentialSnapshot(t *testing.T) {
	var sent atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sent.Add(1)
		if r.Header.Get("Authorization") != "Token fixture-rotated" {
			t.Error("stale transport credentials")
		}
		fmt.Fprint(w, `{}`)
	}))
	defer server.Close()
	loads := 0
	options := Options{Limiter: NewLimiter(0), Credentials: func() (Credentials, error) {
		loads++
		if loads == 1 {
			return Credentials{}, nil
		}
		return Credentials{TiingoAPIKey: "fixture-rotated"}, nil
	}}
	get := NewTransport("fixture", false, options)
	budget := NewQuota(QuotaLimits{Hourly: 1}).Gate("AAPL")
	headers := func(c Credentials) (map[string]string, error) {
		if c.TiingoAPIKey == "" {
			return nil, httpx.NewError("no configured key", httpx.Other)
		}
		return map[string]string{"Authorization": "Token " + c.TiingoAPIKey}, nil
	}
	var result Result
	if _, err := get.GetJSONWithCredentials(context.Background(), &result, server.URL, nil, headers, budget); err == nil || loads != 1 || sent.Load() != 0 || len(result.Attempts) != 0 {
		t.Fatalf("loads=%d sent=%d attempts=%v err=%v", loads, sent.Load(), result.Attempts, err)
	}
	if _, err := get.GetJSONWithCredentials(context.Background(), &result, server.URL, nil, headers, budget); err != nil || loads != 2 || sent.Load() != 1 || len(result.Attempts) != 1 || result.Attempts[0].Status != 200 {
		t.Fatalf("loads=%d sent=%d attempts=%v err=%v", loads, sent.Load(), result.Attempts, err)
	}
}
