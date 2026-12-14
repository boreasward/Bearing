package sec

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
)

func TestFoundationFeed(t *testing.T) {
	fixture, err := os.ReadFile("testdata/company_tickers.json")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	evidenceDir := t.TempDir()
	e := New(Options{EvidenceDir: evidenceDir, UserAgent: "fixture contact@example.test", Transport: foundationRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != companyTickersURL {
			t.Error(r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(fixture))), Header: make(http.Header), Request: r}, nil
	})})
	req := feed.Request{Symbol: "AAPL", Market: "US", AssetType: "stock", Zone: "America/New_York"}
	first, err := e.Lookup(context.Background(), req)
	if err != nil || first.Name != "Apple Inc." || first.Exchange != "" || first.AssetType != "" || len(first.Attempts) != 1 {
		t.Fatalf("%+v %v", first, err)
	}
	second, err := e.Lookup(context.Background(), req)
	if err != nil || calls != 1 || len(second.Attempts) != 0 {
		t.Fatalf("%+v calls=%d %v", second, calls, err)
	}
	files, err := os.ReadDir(evidenceDir)
	if err != nil || len(files) != 0 {
		t.Fatalf("foundation lookup wrote evidence: %v %v", files, err)
	}
	var trace Trace
	ciks, err := e.companyTickers(context.Background(), &trace)
	if err != nil || ciks["AAPL"] != 320193 || calls != 1 || len(trace.Outcomes) != 0 {
		t.Fatalf("legacy SEC directory did not reuse the lookup, ciks=%v calls=%d err=%v", ciks, calls, err)
	}
}

type foundationRoundTrip func(*http.Request) (*http.Response, error)

func (f foundationRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
