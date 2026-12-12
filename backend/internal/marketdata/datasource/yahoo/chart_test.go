package yahoo

import (
	"context"
	"errors"
	"net/url"
	"testing"

	"github.com/wnjoon/go-yfinance/pkg/client"
)

func answering(status int, body string) getter {
	return func(string, url.Values) (*client.Response, error) {
		return &client.Response{StatusCode: status, Body: body}, nil
	}
}

func TestChartRequestAsksWhatGoYfinanceAsked(t *testing.T) {
	var asked string
	var params url.Values
	source := &liveSource{get: func(rawURL string, p url.Values) (*client.Response, error) {
		asked, params = rawURL, p
		return &client.Response{StatusCode: 200, Body: `{"chart":{"result":[{"meta":{},"indicators":{}}],"error":null}}`}, nil
	}}
	_, _, err := (&Client{source: source}).DailyBars(context.Background(), "nvda", day("2024-06-03"), day("2024-06-07"))
	if !errors.Is(err, ErrEmpty) {
		t.Fatalf("err = %v, want ErrEmpty for an answer without timestamps", err)
	}
	if asked != "https://query2.finance.yahoo.com/v8/finance/chart/NVDA" {
		t.Errorf("url = %s", asked)
	}
	want := "events=div%2Csplits%2CcapitalGains&includePrePost=false&interval=1d&period1=1717387200&period2=1717819200"
	if params.Encode() != want {
		t.Errorf("params = %s, want %s", params.Encode(), want)
	}
}

func TestChartFailuresKeepTheirKind(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"rate limited", 429, "Too Many Requests", ErrRateLimited},
		{"unknown symbol", 404, `{"chart":{"result":null,"error":{"code":"Not Found","description":"No data"}}}`, ErrEmpty},
		{"chart error", 200, `{"chart":{"result":null,"error":{"code":"Not Found","description":"No data"}}}`, ErrEmpty},
		{"no result", 200, `{"chart":{"result":[],"error":null}}`, ErrEmpty},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			source := &liveSource{get: answering(c.status, c.body)}
			_, _, err := (&Client{source: source}).DailyBars(context.Background(), "NVDA", day("2024-06-03"), day("2024-06-07"))
			if !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
		})
	}
}
