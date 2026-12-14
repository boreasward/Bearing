package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	server "github.com/boreasward/Bearing/backend/internal/marketdata"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/handler"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

type indexFeed struct{}

func (indexFeed) Fetch(_ context.Context, req feed.Request) (feed.Result, error) {
	price := feed.Decimal("3000")
	bar := feed.Bar{Date: req.End, Open: price, High: price, Low: price, Close: price, PriceBasis: feed.Raw}
	return feed.Result{
		Metadata: feed.Metadata{Market: req.Market, AssetType: req.AssetType, Symbol: req.Symbol, FirstTrade: req.End},
		Bars:     []feed.Bar{bar}, BarsComplete: true,
	}, nil
}

func TestFoundationHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	conn := dbtest.Migrated(t)
	cfg := config.Config{}
	svc, closeService, err := server.NewService(cfg, func() (config.Assistant, config.Credentials, error) {
		return config.Assistant{}, config.Credentials{}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeService()
	counts := func() [5]int {
		var counts [5]int
		for i, table := range []string{"md_securities", "md_daily_bars", "md_corporate_actions", "price_bars", "data_fetch_runs"} {
			var count int64
			if err := conn.Table(table).Count(&count).Error; err != nil {
				t.Fatal(err)
			}
			counts[i] = int(count)
		}
		return counts
	}
	req := marketdata.FoundationRequest{Families: []string{"md_securities"}, Markets: []string{"HK"},
		IncludeCoreIndices: true, Session: "2025-01-06", Start: "2025-01-06", RunID: "task4-http",
		Trigger: "manual_family", Now: time.Date(2025, 1, 6, 8, 10, 0, 0, time.UTC)}
	offline := httptest.NewServer(server.New(cfg, svc))
	_, err = marketdata.NewFoundation(offline.URL, offline.Client()).CollectFoundation(context.Background(), req)
	offline.Close()
	if !errors.Is(err, marketdata.ErrUnavailable) {
		t.Fatalf("database missing: %v", err)
	}

	svc.Deps = func() (collect.Deps, error) { return collect.NewDeps(conn), nil }
	svc.FoundationSources = func(collect.FoundationConfig) (collect.FoundationSources, error) {
		return collect.FoundationSources{History: map[string]feed.Source{"eastmoney": indexFeed{}}}, nil
	}
	before := counts()
	httpServer := httptest.NewServer(server.New(cfg, svc))
	defer httpServer.Close()
	response, err := marketdata.NewFoundation(httpServer.URL, httpServer.Client()).CollectFoundation(context.Background(), req)
	if err != nil || len(response.Rows) != 2 || response.WriteStatus["written"] != float64(2) || response.WriteStatus["error"] != nil {
		t.Fatalf("%+v %v", response, err)
	}
	if response.Rows[0]["family"] != "md_securities" || response.Rows[1]["family"] != "md_index_bars" || response.Rows[1]["target_count"] != float64(3) {
		t.Fatal(response.Rows)
	}
	want := [5]int{before[0] + 3, before[1] + 3, before[2], before[3], before[4] + 2}
	if got := counts(); got != want {
		t.Fatalf("counts %v, want %v", got, want)
	}
}

func TestFoundationRequest(t *testing.T) {
	engine := gin.New()
	calls := 0
	handler.RegisterFoundation(engine, collect.Service{FoundationRoot: "../../../..", FoundationSources: func(collect.FoundationConfig) (collect.FoundationSources, error) {
		calls++
		return collect.FoundationSources{}, nil
	}, Deps: func() (collect.Deps, error) {
		t.Fatal("invalid request reached database")
		return collect.Deps{}, nil
	}})
	for name, change := range map[string]func(*marketdata.FoundationRequest){
		"empty families":      func(r *marketdata.FoundationRequest) { r.Families = nil },
		"unknown family":      func(r *marketdata.FoundationRequest) { r.Families = []string{"bars"} },
		"market alone":        func(r *marketdata.FoundationRequest) { r.Targets = nil; r.Markets = []string{"US"} },
		"invalid date":        func(r *marketdata.FoundationRequest) { r.Start = "2025-02-30" },
		"inverted range":      func(r *marketdata.FoundationRequest) { r.Start = "2025-01-07" },
		"end after session":   func(r *marketdata.FoundationRequest) { r.End = "2025-01-07" },
		"incompatible family": func(r *marketdata.FoundationRequest) { r.Families = []string{"md_index_bars"} },
		"unsupported type":    func(r *marketdata.FoundationRequest) { r.Targets = []string{"US:etf:SPY"} },
	} {
		t.Run(name, func(t *testing.T) {
			req := marketdata.FoundationRequest{Families: []string{"md_daily_bars"}, Targets: []string{"US:stock:AAPL"}, Session: "2025-01-06", RunID: "test", Trigger: "manual_family", Now: time.Date(2025, 1, 6, 22, 0, 0, 0, time.UTC)}
			change(&req)
			body, err := json.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/internal/foundation/collect", bytes.NewReader(body)).WithContext(context.Background()))
			if recorder.Code != 400 || calls != 0 {
				t.Fatalf("HTTP %d, calls %d: %s", recorder.Code, calls, recorder.Body)
			}
		})
	}
}
