package csindex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func TestFoundationFeed(t *testing.T) {
	fixture, err := os.ReadFile("testdata/history.json")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("indexCode") != "000300" || r.URL.Query().Get("startDate") != "20240201" || r.URL.Query().Get("endDate") != "20240229" {
			t.Error(r.URL)
		}
		fmt.Fprint(w, string(fixture))
	}))
	defer server.Close()
	start := time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2024, 2, 29, 0, 0, 0, 0, time.UTC)
	request := feed.Request{Symbol: "000300", Market: "CN", Zone: "Asia/Shanghai", AssetType: "index", Start: start, End: end, Basis: end}
	got, err := New(feed.Options{BaseURL: server.URL, Limiter: feed.NewLimiter(0), Now: func() time.Time { return end }}).Fetch(context.Background(), request)
	if err != nil || len(got.Bars) != 1 || got.Bars[0].Date != start || got.Bars[0].PriceBasis != feed.Raw || len(got.Attempts) == 0 {
		t.Fatalf("%+v %v", got, err)
	}
	if got.Bars[0].Close.String() != "3210" || !got.ActionsComplete {
		t.Fatalf("%+v", got)
	}
}

func TestFoundationEmptyHistoryPage(t *testing.T) {
	from := feed.DateField("2024-01-01")
	for _, tc := range []struct {
		name                     string
		first, second            bool
		span, wantBars, wantGaps int
	}{
		{"first page empty", false, true, 90 + 5, 1, 1},
		{"last page empty", true, false, 90 + 5, 1, 1},
		{"both pages empty", false, false, 90 + 5, 0, 2},
		{"single short closure window", false, false, 2, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := from
			if tc.span == 2 {
				start = feed.DateField("2024-02-10")
			}
			end := start.AddDate(0, 0, tc.span-1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				date := r.URL.Query().Get("startDate")
				rows := "[]"
				if tc.first && date == start.Format("20060102") || tc.second && date != start.Format("20060102") {
					rows = fmt.Sprintf(`[{"indexCode":"000300","tradeDate":%q,"open":3200,"close":3210,"high":3220,"low":3190}]`, date)
				}
				fmt.Fprintf(w, `{"code":"200","data":%s}`, rows)
			}))
			defer srv.Close()
			r, err := New(feed.Options{BaseURL: srv.URL, Limiter: feed.NewLimiter(0)}).Fetch(context.Background(), feed.Request{Symbol: "000300", Market: "CN", AssetType: "index", Start: start, End: end})
			if len(r.Bars) != tc.wantBars || r.BarsComplete || len(r.Gaps) != tc.wantGaps || (err != nil) != (tc.wantBars == 0) {
				t.Fatalf("%+v %v", r, err)
			}
			if tc.wantBars == 0 {
				if kind, _ := httpx.Classify(err); kind != httpx.Empty {
					t.Fatalf("wrong kind %s", kind)
				}
			}
			for _, gap := range r.Gaps {
				if gap.Kind != "bars" || gap.Start.Before(start) || gap.End.After(end) || gap.End.Before(gap.Start) {
					t.Fatalf("%+v", gap)
				}
			}
			if !tc.first && !r.Gaps[0].Start.Equal(start) || !tc.second && tc.span > 90 && !r.Gaps[len(r.Gaps)-1].End.Equal(end) {
				t.Fatalf("incorrect page scope: %+v", r.Gaps)
			}
		})
	}
}
