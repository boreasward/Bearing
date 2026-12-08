package yahoo

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/wnjoon/go-yfinance/pkg/client"
)

const calendarAnswer = `{"quoteSummary":{"result":[{"calendarEvents":{"earnings":{"earningsDate":[1798329600,{"raw":1790121600}]}}}],"error":null}}`

// Every request goes through one authenticated getter, so one cookie and crumb serve them all and concurrent calls
// cannot overwrite each other's cookie on the shared HTTP client.
func TestEveryRequestSharesOneAuthentication(t *testing.T) {
	var made atomic.Int32
	var mu sync.Mutex
	var asked []string
	live := newLiveSource(nil, func(*client.Client) getter {
		made.Add(1)
		return func(rawURL string, _ url.Values) (*client.Response, error) {
			mu.Lock()
			asked = append(asked, rawURL)
			mu.Unlock()
			if strings.Contains(rawURL, "quoteSummary") {
				return &client.Response{StatusCode: 200, Body: calendarAnswer}, nil
			}
			return &client.Response{StatusCode: 200, Body: `{"chart":{"result":[{"meta":{},"timestamp":[1717421400],` +
				`"indicators":{"quote":[{"open":[1],"high":[1],"low":[1],"close":[1],"volume":[1]}]}}]}}`}, nil
		}
	})
	c := &Client{source: live}

	var wait sync.WaitGroup
	for range 8 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			if _, _, err := c.DailyBars(context.Background(), "NVDA", day("2024-06-03"), day("2024-06-03")); err != nil {
				t.Error(err)
			}
			if _, err := c.NextEarnings(context.Background(), "NVDA", day("2026-01-01")); err != nil {
				t.Error(err)
			}
		}()
	}
	wait.Wait()

	if made.Load() != 1 {
		t.Errorf("authentication was set up %d times, want once", made.Load())
	}
	if len(asked) != 16 {
		t.Errorf("%d requests went through it, want 16", len(asked))
	}
}

func TestCalendarAnswerGivesTheEarliestDate(t *testing.T) {
	var asked string
	var params url.Values
	c := &Client{source: &liveSource{get: func(rawURL string, p url.Values) (*client.Response, error) {
		asked, params = rawURL, p
		return &client.Response{StatusCode: 200, Body: calendarAnswer}, nil
	}}}
	next, err := c.NextEarnings(context.Background(), "nvda", day("2026-01-01"))
	if err != nil || next == nil || next.Unix() != day("2026-09-23").Unix() {
		t.Fatalf("next = %v, %v; want 2026-09-23", next, err)
	}
	if asked != "https://query2.finance.yahoo.com/v10/finance/quoteSummary/NVDA" || params.Get("modules") != "calendarEvents" ||
		params.Get("formatted") != "false" || params.Get("lang") == "" || params.Get("region") == "" {
		t.Errorf("asked %s %s", asked, params.Encode())
	}
}

func TestCalendarFailuresKeepTheirKind(t *testing.T) {
	for _, c := range []struct {
		status int
		body   string
		want   error
	}{{429, "slow down", ErrRateLimited}, {500, "oops", nil}, {200, `{"quoteSummary":{"result":[{}]}}`, nil}} {
		client := &Client{source: &liveSource{get: answering(c.status, c.body)}}
		next, err := client.NextEarnings(context.Background(), "NVDA", day("2026-01-01"))
		if err == nil || next != nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("status %d: next %v err %v", c.status, next, err)
		}
	}
}
