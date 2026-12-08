package yahoo

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wnjoon/go-yfinance/pkg/client"
)

// chartCase is testdata/chart_nulls.json: one raw chart answer and what it was asked for.
type chartCase struct {
	Ticker, Start, End string
	Answer             json.RawMessage
}

// pythonBars is what scripts/contracts/yahoo_chart.py made of the same answer with the live collector's code.
type pythonBars struct {
	Bars []struct {
		Date, Open, High, Low, Close string
		AdjClose                     string `json:"adj_close"`
		Volume                       int64
		SplitFactor                  string `json:"split_factor"`
	}
	Skipped []string
}

func readJSON(t *testing.T, path string, into any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, into); err != nil {
		t.Fatal(err)
	}
}

func answering(status int, body string) getter {
	return func(string, url.Values) (*client.Response, error) {
		return &client.Response{StatusCode: status, Body: body}, nil
	}
}

func TestChartAnswerIsReadLikePython(t *testing.T) {
	var in chartCase
	var want pythonBars
	readJSON(t, "testdata/chart_nulls.json", &in)
	readJSON(t, "testdata/chart_nulls.python.json", &want)

	source := &liveSource{get: answering(200, string(in.Answer))}
	bars, skipped, err := (&Client{source: source}).DailyBars(context.Background(), in.Ticker, day(in.Start), day(in.End))
	if err != nil {
		t.Fatal(err)
	}

	var got, wanted []string
	for _, b := range bars {
		got = append(got, strings.Join([]string{b.Date.Format(time.DateOnly), b.Open.StringFixed(6),
			b.High.StringFixed(6), b.Low.StringFixed(6), b.Close.StringFixed(6), b.AdjClose.StringFixed(6),
			b.SplitFactor.StringFixed(6)}, " "))
	}
	for _, b := range want.Bars {
		wanted = append(wanted, strings.Join([]string{b.Date, b.Open, b.High, b.Low, b.Close, b.AdjClose, b.SplitFactor}, " "))
	}
	if !slices.Equal(got, wanted) {
		t.Errorf("bars:\n go     %q\n python %q", got, wanted)
	}
	for i := range min(len(bars), len(want.Bars)) {
		if bars[i].Volume != want.Bars[i].Volume {
			t.Errorf("%s volume: go %d, python %d", want.Bars[i].Date, bars[i].Volume, want.Bars[i].Volume)
		}
	}
	var days []string
	for _, d := range skipped {
		days = append(days, d.Format(time.DateOnly))
	}
	if !slices.Equal(days, want.Skipped) {
		t.Errorf("skipped: go %v, python %v", days, want.Skipped)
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
