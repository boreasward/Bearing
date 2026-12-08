//go:build live

// The low-concurrency run before batch collection:
// HTTPS_PROXY=... go test -tags live -run TestLowConcurrencyLoad ./internal/marketdata/datasource/yahoo/ -v -count=1
package yahoo_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
)

var stressTickers = []string{
	"AAPL", "MSFT", "NVDA", "AMZN", "GOOGL", "META", "TSLA", "AVGO", "KO", "ARM",
	"JPM", "V", "UNH", "XOM", "LLY", "COST", "HD", "PG", "ORCL", "CRM",
	"AMD", "ADBE", "NFLX", "PEP", "MRK", "CSCO", "QCOM", "TXN", "INTC", "IBM",
}

// One client, as a collection run uses it: month-long daily bars and the earnings calendar of every ticker, four at a
// time. It reports counts; only a rate limit or a majority of failures fails it.
func TestLowConcurrencyLoad(t *testing.T) {
	client := live(t)
	const workers = 4
	end := time.Now().UTC()
	start := end.AddDate(0, -1, 0)

	var mu sync.Mutex
	succeeded, failed, limited := 0, 0, 0
	record := func(what string, err error) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, yahoo.ErrRateLimited):
			limited++
			t.Log(what, err)
		default:
			failed++
			t.Log(what, err)
		}
	}
	queue := make(chan string)
	var wait sync.WaitGroup
	began := time.Now()
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for ticker := range queue {
				_, _, err := client.DailyBars(context.Background(), ticker, start, end)
				record(ticker+" bars", err)
				_, err = client.NextEarnings(context.Background(), ticker, end)
				record(ticker+" earnings", err)
			}
		}()
	}
	for _, ticker := range stressTickers {
		queue <- ticker
	}
	close(queue)
	wait.Wait()

	t.Logf("tickers=%d requests=%d workers=%d elapsed=%.1fs succeeded=%d failed=%d rate_limited=%d",
		len(stressTickers), 2*len(stressTickers), workers, time.Since(began).Seconds(), succeeded, failed, limited)
	if limited > 0 || failed > succeeded {
		t.Errorf("rate limited %d, failed %d of %d", limited, failed, 2*len(stressTickers))
	}
}
