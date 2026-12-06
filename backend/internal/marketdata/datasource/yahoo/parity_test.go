//go:build live

// The parity gate against the live service: go test -tags live ./internal/marketdata/datasource/yahoo/... (set
// HTTPS_PROXY if Yahoo needs a proxy). Export the reference again just before running it.
package yahoo_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo/yahooparity"
)

const contracts = "../../../../../contracts/yahoo"

func live(t *testing.T) *yahoo.Client {
	t.Helper()
	client, err := yahoo.New(yahoo.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	return client
}

func date(t *testing.T, text string) time.Time {
	t.Helper()
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func report(t *testing.T, diffs []yahooparity.Diff) {
	t.Helper()
	for i, d := range diffs {
		if i == 20 {
			break
		}
		t.Errorf("%s %s %s: python %s, go %s", d.Ticker, d.Date, d.Field, d.Want, d.Got)
	}
	if len(diffs) > 0 {
		t.Errorf("%d differences in total", len(diffs))
	}
}

func TestParityBars(t *testing.T) {
	client := live(t)
	for _, ticker := range yahooparity.BarTickers {
		t.Run(ticker, func(t *testing.T) {
			ref, err := yahooparity.LoadBars(yahooparity.BarsPath(contracts, ticker))
			if err != nil {
				t.Fatal(err)
			}
			bars, skipped, err := client.DailyBars(context.Background(), ticker, date(t, ref.Start), date(t, ref.End))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d bars, python %d (exported %s)", len(bars), len(ref.Bars), ref.ExportedAt)
			report(t, yahooparity.CompareBars(ref, bars, skipped))
		})
	}
}

func TestParityEarnings(t *testing.T) {
	client := live(t)
	ref, err := yahooparity.LoadEarnings(filepath.Join(contracts, "earnings.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*time.Time{}
	for _, ticker := range yahooparity.Tickers {
		next, err := client.NextEarnings(context.Background(), ticker, date(t, ref.Today))
		if err != nil {
			t.Errorf("%s: %v", ticker, err)
			continue
		}
		got[ticker] = next
		text := "none"
		if next != nil {
			text = next.Format(time.DateOnly)
		}
		t.Logf("%s %s", ticker, text)
	}
	report(t, yahooparity.CompareEarnings(ref, got))
}

func TestParityNews(t *testing.T) {
	client := live(t)
	ref, err := yahooparity.LoadNews(filepath.Join(contracts, "news.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]yahoo.NewsItem{}
	for _, ticker := range yahooparity.Tickers {
		items, err := client.News(context.Background(), ticker, ref.NewsCount)
		if err != nil {
			t.Errorf("%s: %v", ticker, err)
			continue
		}
		got[ticker] = items
	}
	fails, notes := yahooparity.CheckNews(ref, got)
	for _, n := range notes {
		line := fmt.Sprintf("%s: go %d, python %d, shared links %d", n.Ticker, n.Got, n.Reference, n.Shared)
		if n.Shared == 0 {
			line += fmt.Sprintf("\n  python: %q\n  go: %q", n.ReferenceTitles, n.GotTitles)
		}
		t.Log(line)
	}
	report(t, fails)
}

func TestErrorsLive(t *testing.T) {
	client := live(t)
	ctx := context.Background()
	_, _, err := client.DailyBars(ctx, "ZZZZNOTREAL", date(t, "2024-06-03"), date(t, "2024-06-07"))
	t.Logf("invalid symbol: %v", err)
	if !errors.Is(err, yahoo.ErrEmpty) {
		t.Errorf("invalid symbol: %v, want ErrEmpty", err)
	}
	_, _, err = client.DailyBars(ctx, "NVDA", date(t, "2024-06-08"), date(t, "2024-06-09"))
	t.Logf("weekend range: %v", err)
	if !errors.Is(err, yahoo.ErrEmpty) {
		t.Errorf("weekend range: %v, want ErrEmpty", err)
	}
}
