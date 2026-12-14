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
