package marketdata

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	client "github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

type foundationHistoryFixture func(context.Context, feed.Request) (feed.Result, error)

func (f foundationHistoryFixture) Fetch(ctx context.Context, req feed.Request) (feed.Result, error) {
	return f(ctx, req)
}

type foundationDirectoryFixture func(context.Context, feed.Request) (feed.Metadata, error)

func (f foundationDirectoryFixture) Lookup(ctx context.Context, req feed.Request) (feed.Metadata, error) {
	return f(ctx, req)
}

func TestFoundationEndToEnd(t *testing.T) {
	const root = "../../.."
	conn := dbtest.Migrated(t)
	cfg, err := collect.LoadFoundationConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 12, 1, 0, 0, 0, time.UTC)
	request := client.FoundationRequest{
		Families: []string{"md_securities"}, Targets: []string{"CN:stock:600519.SH", "HK:stock:0700.HK", "HK:stock:00700.HK", "US:stock:AAPL"},
		IncludeCoreIndices: true, Session: "2026-12-11", Now: now, RunID: "foundation-1", Trigger: "manual_batch", VerifyBackup: true,
	}
	end := feed.DateField(request.Session)
	start := end.AddDate(0, 0, -420)
	metadata := func(req feed.Request) feed.Metadata {
		_, currency, _ := req.Identity()
		return feed.Metadata{Symbol: req.Symbol, Market: req.Market, AssetType: req.AssetType,
			Currency: currency, Exchange: map[string]string{"US": "NASDAQ", "CN": "SSE", "HK": "HKEX"}[req.Market],
			Name: "Foundation fixture", ListedDate: feed.DateField("2000-01-01")}
	}
	stage := 0
	pageTwoAvailable := false
	var calls []feed.Request
	directory := foundationDirectoryFixture(func(_ context.Context, req feed.Request) (feed.Metadata, error) {
		m := metadata(req)
		if stage == 2 {
			m.Name = "Refreshed fixture"
		}
		return m, nil
	})
	history := foundationHistoryFixture(func(_ context.Context, req feed.Request) (feed.Result, error) {
		calls = append(calls, req)
		result := feed.Result{Metadata: metadata(req), BarsComplete: true, ActionsComplete: true}
		for day := req.Start; !day.After(req.End); day = day.AddDate(0, 0, 1) {
			if trading, known := cfg.Calendars[req.Market].IsTradingDay(day); !known || !trading {
				continue
			}
			if req.Market == "HK" && req.AssetType == "stock" && day.Equal(end) && !pageTwoAvailable {
				result.BarsComplete = false
				result.Gap(security.GapPagination, day, day, "page two unavailable")
				continue
			}
			price := feed.Decimal("100")
			result.Bars = append(result.Bars, feed.Bar{Date: day, Open: price, High: price, Low: price, Close: price,
				Volume: feed.Decimal("1000"), VolumeUnit: feed.Shares, PriceBasis: feed.Raw})
			if req.AssetType == "stock" && day.Equal(feed.DateField("2026-12-10")) {
				result.Actions = append(result.Actions, feed.Action{Date: day, SplitFactor: feed.Decimal("2")})
			}
		}
		return result, nil
	})
	run := func() client.CollectResponse {
		t.Helper()
		deps := collect.NewDeps(conn)
		deps.Clock = func() time.Time { return request.Now }
		deps.Sleep = func(time.Duration) {}
		service := collect.Service{FoundationRoot: root, Deps: func() (collect.Deps, error) { return deps, nil },
			FoundationSources: func(collect.FoundationConfig) (collect.FoundationSources, error) {
				return collect.FoundationSources{
					Directories: map[string]feed.Directory{"sec": directory, "eastmoney": directory},
					History:     map[string]feed.Source{"eastmoney": history, "yfinance": history},
				}, nil
			}}
		server := httptest.NewServer(New(config.Config{}, service))
		defer server.Close()
		out, err := client.NewFoundation(server.URL, server.Client()).CollectFoundation(context.Background(), request)
		if err != nil || out.WriteStatus["error"] != nil || out.WriteStatus["written"] != float64(len(out.Rows)) || len(out.Rows) == 0 {
			t.Fatalf("%s ledger write: rows=%d status=%v error=%v", request.RunID, len(out.Rows), out.WriteStatus, err)
		}
		return out
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := conn.Raw(query, args...).Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	first := run()
	profiles := count("SELECT count(*) FROM md_securities")
	indices := count("SELECT count(*) FROM md_securities WHERE asset_type='index'")
	partial := count("SELECT count(*) FROM md_securities WHERE initial_status='partial'")
	legacyWrites := count("SELECT count(*) FROM price_bars")
	if profiles != 16 || indices != 13 || partial != 1 || legacyWrites != 0 {
		t.Fatal(profiles, indices, partial, legacyWrites)
	}
	const hk = "HK:stock:00700.HK"
	if count("SELECT count(*) FROM md_securities WHERE security_id=? AND initial_status='partial' AND initial_gaps::text LIKE '%2026-12-11%'", hk) != 1 ||
		count("SELECT count(*) FROM md_daily_bars WHERE security_id=? AND trade_date=?", hk, request.Session) != 0 ||
		count("SELECT count(*) FROM md_securities WHERE initial_start=? AND initial_end=?", start, end) != 16 || len(first.Rows) != 3 ||
		count("SELECT count(*) FROM data_fetch_runs WHERE run_id=? AND family='md_daily_bars' AND status='partial' AND target_count=3", request.RunID) != 1 ||
		count("SELECT count(*) FROM data_fetch_runs WHERE run_id=? AND family='md_index_bars' AND status='success' AND target_count=13", request.RunID) != 1 {
		t.Fatal("first run lost the missing page or requested bounds")
	}
	for _, call := range calls {
		if !call.Start.Equal(start) || !call.End.Equal(end) {
			t.Fatalf("unexpected initial history request: %+v", call)
		}
	}
	barsAfterFirst := count("SELECT count(*) FROM md_daily_bars")
	t.Logf("first run profiles=%d indices=%d partial=%d legacy_writes=%d bars=%d", profiles, indices, partial, legacyWrites, barsAfterFirst)

	stage, calls = 1, nil
	pageTwoAvailable = true
	request.RunID, request.Now = "foundation-2", now.Add(time.Hour)
	second := run()
	completeAfterRetry := count("SELECT count(*) FROM md_securities WHERE initial_status='complete'")
	if completeAfterRetry != 16 {
		t.Fatalf("resume after missing page: complete=%d want=16", completeAfterRetry)
	}
	if len(calls) == 0 || len(second.Rows) != 2 || count("SELECT count(*) FROM md_daily_bars") != barsAfterFirst+1 ||
		count(`SELECT count(*) FROM data_fetch_runs WHERE run_id=? AND family='md_daily_bars' AND status='success'
			AND detail->'parity'->'HK:stock:00700.HK'->0->>'status'='match'`, request.RunID) != 1 {
		t.Fatal("resume must persist only the missing daily bar")
	}
	for _, call := range calls {
		if call.Market != "HK" || call.AssetType != "stock" || !call.Start.Equal(end) || !call.End.Equal(end) {
			t.Fatalf("resume fetched outside the missing page: %+v", call)
		}
	}
	for _, market := range []string{"CN", "HK", "US"} {
		sessions := 0
		for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
			trading, known := cfg.Calendars[market].IsTradingDay(day)
			if !known {
				t.Fatalf("unknown fixture date for %s: %v", market, day)
			}
			if trading {
				sessions++
			}
		}
		if got, want := count("SELECT count(*) FROM md_daily_bars b JOIN md_securities s USING (security_id) WHERE market=?", market), sessions*count("SELECT count(*) FROM md_securities WHERE market=?", market); got != want {
			t.Fatalf("%s persisted %d bars, want %d", market, got, want)
		}
	}
	if count("SELECT count(*) FROM md_corporate_actions") != 3 ||
		count("SELECT count(*) FROM md_corporate_actions a JOIN md_securities s USING (security_id) WHERE s.asset_type='index'") != 0 {
		t.Fatal("unexpected corporate action coverage")
	}

	stage, calls = 2, nil
	request.RunID, request.Now = "foundation-3", now.Add(2*time.Hour)
	third := run()
	thirdHistoryCalls := len(calls)
	duplicateRevisions := count("SELECT (SELECT count(*) FROM md_daily_bars WHERE revision>1)+(SELECT count(*) FROM md_corporate_actions WHERE revision>1)")
	if completeAfterRetry != 16 || duplicateRevisions != 0 || thirdHistoryCalls != 0 {
		t.Fatalf("resume: complete=%d duplicate revisions=%d third history calls=%d", completeAfterRetry, duplicateRevisions, thirdHistoryCalls)
	}
	if len(third.Rows) != 1 || third.Rows[0]["family"] != "md_securities" ||
		count("SELECT count(*) FROM md_securities WHERE coalesce(name_zh,name_en)='Refreshed fixture'") != 3 ||
		count("SELECT count(*) FROM price_bars") != 0 || count("SELECT count(*) FROM data_fetch_runs WHERE run_id IN ('foundation-1','foundation-2','foundation-3')") != 6 {
		t.Fatal("profile-only refresh did not persist the expected profiles and ledger")
	}
	t.Logf("complete_after_retry=%d repaired_bars=1 duplicate_revisions=%d third_history_calls=%d ledger_rows=6", completeAfterRetry, duplicateRevisions, thirdHistoryCalls)
}
