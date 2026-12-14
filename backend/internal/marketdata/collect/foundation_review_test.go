package collect

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/tiingo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func reviewFoundationService(conn *gorm.DB, sources FoundationSources) Service {
	deps := NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	return Service{FoundationRoot: "../../../..", Deps: func() (Deps, error) { return deps, nil }, FoundationSources: func(FoundationConfig) (FoundationSources, error) {
		return sources, nil
	}}
}

func reviewFoundationProfile(t *testing.T, conn *gorm.DB, id string) model.Profile {
	t.Helper()
	parsed, err := security.ParseID(id)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := repository.LoadProfile(conn, parsed)
	if err != nil || profile == nil {
		t.Fatalf("profile %s: %+v %v", id, profile, err)
	}
	return *profile
}

func reviewFoundationSeed(t *testing.T, conn *gorm.DB, batch model.Batch) {
	t.Helper()
	if err := conn.Transaction(func(tx *gorm.DB) error {
		_, err := repository.StoreFoundation(tx, batch)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func reviewFoundationBatch(t *testing.T, securityID, start, end string) model.Batch {
	t.Helper()
	id, err := security.ParseID(securityID)
	if err != nil {
		t.Fatal(err)
	}
	from, through := foundationDay(start), foundationDay(end)
	profile := model.Profile{ID: id, Exchange: "NASDAQ", Currency: "USD", Source: "sec", Status: "delisted",
		ListedDate: &from, FetchedAt: through.Add(23 * time.Hour), Progress: model.Progress{InitialStart: &from, InitialEnd: &through}}
	switch id.Market {
	case "CN":
		profile.Currency, profile.Exchange = "CNY", "SSE"
	case "HK":
		profile.Currency, profile.Exchange = "HKD", "HKEX"
	}
	if id.AssetType == security.AssetIndex {
		profile.Exchange = "INDEX"
	}
	return model.Batch{Profile: profile, Source: "yfinance", FetchedAt: profile.FetchedAt}
}

func reviewFoundationCollect(t *testing.T, service Service, input FoundationInput) []model.FetchRun {
	t.Helper()
	rows, status, err := service.CollectFoundation(context.Background(), input)
	if err != nil || status.Error != nil || status.Written != len(rows) {
		t.Fatalf("rows=%+v write=%+v err=%v", rows, status, err)
	}
	return rows
}

func TestFoundationIndexVolumeAsReported(t *testing.T) {
	conn := dbtest.Migrated(t)
	for _, id := range []string{"CN:stock:600519.SH", "CN:index:000300.SH", "HK:index:HSI"} {
		reviewFoundationSeed(t, conn, reviewFoundationBatch(t, id, "2025-01-06", "2025-01-06"))
	}
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"eastmoney": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		bar := foundationTestBar(req.End, "100")
		bar.Volume, bar.VolumeUnit = feed.Decimal("123"), feed.Lots
		if req.Market == "HK" {
			bar.Volume, bar.VolumeUnit = nil, ""
		}
		return feed.Result{Metadata: foundationTestMetadata(req), Bars: []feed.Bar{bar}, BarsComplete: true, ActionsComplete: true}, nil
	})}})
	in := foundationTestInput("CN:stock:600519.SH")
	in.Targets = append(in.Targets, "CN:index:000300.SH", "HK:index:HSI")
	reviewFoundationCollect(t, svc, in)
	for id, want := range map[string]int64{"CN:stock:600519.SH": 12300, "CN:index:000300.SH": 123, "HK:index:HSI": 0} {
		var found []int64
		if err := conn.Table("md_daily_bars").Where("security_id = ?", id).Pluck("volume", &found).Error; err != nil || !reflect.DeepEqual(found, []int64{want}) {
			t.Errorf("%s volumes %v, want %d: %v", id, found, want, err)
		}
	}
}

func TestFoundationMultiWindowValidationIsAtomic(t *testing.T) {
	conn := dbtest.Migrated(t)
	for _, tt := range []struct{ symbol, invalid string }{{"AAPL", "bad_price"}, {"NVDA", "wrong_type"}} {
		t.Run(tt.invalid, func(t *testing.T) {
			id := "US:stock:" + tt.symbol
			seed := reviewFoundationBatch(t, id, "2025-01-02", "2025-01-03")
			seed.Span = security.Span{Start: *seed.Profile.InitialStart, End: *seed.Profile.InitialStart}
			seed.BarsComplete, seed.ActionsComplete = true, true
			reviewFoundationSeed(t, conn, seed)
			var windows []string
			svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, r feed.Request) (feed.Result, error) {
				if r.Symbol == tt.symbol {
					windows = append(windows, r.Start.Format(time.DateOnly)+"/"+r.End.Format(time.DateOnly))
				}
				bar := foundationTestBar(r.End, "100")
				meta := foundationTestMetadata(r)
				if r.Symbol != tt.symbol {
					meta.ListedDate = r.End
				}
				if r.Symbol == tt.symbol && r.End.Equal(foundationDay("2025-01-06")) {
					if tt.invalid == "bad_price" {
						bar.Low = feed.Decimal("101")
					} else {
						meta.AssetType = "etf"
					}
				}
				return feed.Result{Metadata: meta, Bars: []feed.Bar{bar}, BarsComplete: true, ActionsComplete: true}, nil
			})}})
			in := foundationTestInput(id)
			in.Families = []string{"md_daily_bars"}
			rows := reviewFoundationCollect(t, svc, in)
			if len(rows) != 2 || rows[1].OKCount != 0 || rows[1].Status != "failed" || len(rows[1].Failures) != 1 {
				t.Errorf("history should fail after validation: %+v", rows)
			}
			if !reflect.DeepEqual(windows, []string{"2025-01-03/2025-01-03", "2025-01-06/2025-01-06"}) {
				t.Fatal(windows)
			}
			var count int64
			if err := conn.Table("md_daily_bars").Where("security_id = ?", id).Count(&count).Error; err != nil || count != 0 {
				t.Errorf("first window escaped rollback: %d %v", count, err)
			}
			if got := reviewFoundationProfile(t, conn, id); !got.FetchedAt.Equal(seed.Profile.FetchedAt) {
				t.Errorf("failed validation refreshed profile: %+v", got)
			}
			in.Targets = append(in.Targets, "US:stock:MSFT")
			in.RunID += "-with-peer"
			rows = reviewFoundationCollect(t, svc, in)
			if rows[1].OKCount != 1 || rows[1].Status != "partial" || len(rows[1].Failures) != 1 || rows[1].Failures[0].Target != id {
				t.Errorf("invalid target interfered with its valid peer: %+v", rows[1])
			}
			var countPeer int64
			if err := conn.Table("md_daily_bars").Where("security_id = ?", "US:stock:MSFT").Count(&countPeer).Error; err != nil || countPeer == 0 {
				t.Errorf("valid peer did not commit: %d %v", countPeer, err)
			}
		})
	}
}

func TestFoundationRawBarsIgnoreTailSplitGap(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	seed := reviewFoundationBatch(t, id, "2025-01-06", "2025-01-06")
	reviewFoundationSeed(t, conn, seed)
	raw := foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		basis := req.End.AddDate(0, 0, 1)
		return feed.Result{Metadata: foundationTestMetadata(req), Basis: basis, Bars: []feed.Bar{foundationTestBar(req.End, "100")},
			BarsComplete: true, ActionsComplete: true, SplitsComplete: true, DividendsComplete: true,
			Gaps: []feed.Gap{{Start: req.Start, End: basis, Kind: "splits", Reason: "tail split chain incomplete"},
				{Start: basis, End: basis, Kind: "tail_actions", Reason: "tail events incomplete"}}}, nil
	})
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": raw, "tiingo": raw}})
	in := foundationTestInput(id)
	in.VerifyBackup = true
	rows := reviewFoundationCollect(t, svc, in)
	profile := reviewFoundationProfile(t, conn, id)
	if profile.InitialStatus != "complete" || len(profile.InitialGaps) != 0 {
		t.Errorf("tail blocked window coverage: %+v", profile.Progress)
	}
	parity, err := json.Marshal(rows[1].Detail["parity"])
	if err != nil || !strings.Contains(string(parity), `"status":"match"`) || !strings.Contains(fmt.Sprint(rows[1].Detail), "tail split chain incomplete") {
		t.Errorf("tail affected parity or lost diagnostics: %s %v %+v", parity, err, rows[1].Detail)
	}
}

func TestFoundationProviderStartCannotHideMissingHistory(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	seed := reviewFoundationBatch(t, id, "2025-01-02", "2025-01-03")
	reviewFoundationSeed(t, conn, seed)
	start, end := *seed.Profile.InitialStart, *seed.Profile.InitialEnd
	in := foundationTestInput(id)
	in.Start, in.End = "2025-01-02", "2025-01-03"
	backup := foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		meta := foundationTestMetadata(req)
		meta.ListedDate, meta.FirstTrade = time.Time{}, end
		return feed.Result{Metadata: meta, Bars: []feed.Bar{foundationTestBar(end, "101")}, BarsComplete: true, ActionsComplete: true,
			Gaps: []feed.Gap{{Kind: "actions", Start: req.Start, End: start, Reason: "Tiingo EOD does not establish event coverage before its available history"}}}, nil
	})
	reviewFoundationCollect(t, reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"tiingo": backup}}), in)
	p := reviewFoundationProfile(t, conn, id)
	if p.InitialStatus != "partial" || !p.ListedDate.Equal(start) || !p.InitialStart.Equal(start) || !p.InitialEnd.Equal(end) {
		t.Errorf("provider availability moved verified bounds: %+v", p)
	}
	for _, kind := range []string{security.GapBars, security.GapActions} {
		found := false
		for _, g := range p.InitialGaps {
			found = found || g.Kind == kind && feed.InWindow(start, g.Span.Start, g.Span.End)
		}
		if !found {
			t.Errorf("missing %s checkpoint for %s: %+v", kind, start, p.InitialGaps)
		}
	}
	for _, w := range p.CoverageWatermarks {
		if feed.InWindow(start, w.Span.Start, w.Span.End) {
			t.Errorf("unobserved date got a watermark: %+v", w)
		}
	}
	late := foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		if !req.Start.Equal(start) || !req.End.Equal(start) {
			t.Errorf("recovery request shifted: %s..%s", req.Start, req.End)
		}
		return feed.Result{Metadata: foundationTestMetadata(req), Bars: []feed.Bar{foundationTestBar(start, "100")}, BarsComplete: true, ActionsComplete: true}, nil
	})
	in.Now = in.Now.Add(-24 * time.Hour)
	in.RunID += "-late"
	reviewFoundationCollect(t, reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": late}}), in)
	p = reviewFoundationProfile(t, conn, id)
	if p.InitialStatus != "complete" || !p.ListedDate.Equal(start) || !p.InitialEnd.Equal(end) {
		t.Errorf("late retry did not finalize original range: %+v", p)
	}
}

func TestFoundationFailedProfileRefreshPreservesEvidence(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	seed := reviewFoundationBatch(t, id, "2025-01-03", "2025-01-03")
	seed.Span = security.Span{Start: *seed.Profile.InitialStart, End: *seed.Profile.InitialEnd}
	seed.BarsComplete, seed.ActionsComplete = true, true
	reviewFoundationSeed(t, conn, seed)
	svc := reviewFoundationService(conn, FoundationSources{Directories: map[string]feed.Directory{"sec": foundationDirectory(func(context.Context, feed.Request) (feed.Metadata, error) {
		return feed.Metadata{Attempts: []httpx.Attempt{{Status: 403, Kind: httpx.HTTP4xx}}}, httpx.StatusError(403, "directory refused", "")
	})}})
	rows := reviewFoundationCollect(t, svc, foundationTestInput(id))
	p := reviewFoundationProfile(t, conn, id)
	if len(rows) != 1 || rows[0].Status != "failed" || rows[0].OKCount != 0 || len(rows[0].Failures) != 1 || !p.FetchedAt.Equal(seed.Profile.FetchedAt) || p.Source != "sec" {
		t.Errorf("failed directory changed evidence or ledger: %+v %+v", p, rows)
	}
}

func TestFoundationRefreshDoesNotRewriteConcurrentProfile(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	seed := reviewFoundationBatch(t, id, "2025-01-03", "2025-01-03")
	seed.Span = security.Span{Start: *seed.Profile.InitialStart, End: *seed.Profile.InitialEnd}
	seed.BarsComplete, seed.ActionsComplete = true, true
	reviewFoundationSeed(t, conn, seed)
	reading, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	svc := reviewFoundationService(conn, FoundationSources{Directories: map[string]feed.Directory{"sec": foundationDirectory(func(_ context.Context, req feed.Request) (feed.Metadata, error) {
		close(reading)
		<-resume
		return feed.Metadata{Market: "US", Symbol: req.Symbol, Name: "Name only"}, nil
	})}})
	in := foundationTestInput(id)
	done := make(chan error, 1)
	go func() {
		_, status, err := svc.CollectFoundation(context.Background(), in)
		if err == nil && status.Error != nil {
			err = fmt.Errorf("ledger: %s", *status.Error)
		}
		done <- err
	}()
	select {
	case <-reading:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh did not reach its directory")
	}
	edit := model.Profile{ID: seed.Profile.ID, Exchange: "NYSE", Status: "halted", VendorSymbols: map[string]string{"yfinance": "NEW"},
		Source: "yfinance", FetchedAt: seed.Profile.FetchedAt.Add(time.Hour)}
	err := conn.Transaction(func(tx *gorm.DB) error {
		_, err := repository.StoreFoundation(tx, model.Batch{Profile: edit})
		return err
	})
	release()
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p := reviewFoundationProfile(t, conn, id)
	if p.Exchange != "NYSE" || p.Status != "halted" || p.VendorSymbols["yfinance"] != "NEW" || p.NameEN == nil || *p.NameEN != "Name only" {
		t.Errorf("refresh rewrote stale evidence: %+v", p)
	}
}

func TestFoundationHistoryIdentityDoesNotSetListingStatus(t *testing.T) {
	conn := dbtest.Migrated(t)
	stock, index := "US:stock:AAPL", "US:index:SPX"
	reviewFoundationSeed(t, conn, reviewFoundationBatch(t, stock, "2025-01-06", "2025-01-06"))
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		meta := foundationTestMetadata(req)
		meta.Exchange = "XNAS"
		if req.AssetType == "index" {
			return feed.Result{Metadata: meta}, feed.Empty("no prices")
		}
		return feed.Result{Metadata: meta, Bars: []feed.Bar{foundationTestBar(req.End, "100")}, BarsComplete: true, ActionsComplete: true}, nil
	})}})
	in := foundationTestInput(stock)
	in.Targets = append(in.Targets, index)
	reviewFoundationCollect(t, svc, in)
	if p := reviewFoundationProfile(t, conn, stock); p.Status != "delisted" || p.Exchange != "NASDAQ" {
		t.Errorf("history changed status or venue: %+v", p)
	}
	if p := reviewFoundationProfile(t, conn, index); p.Status != "unknown" || p.Exchange != "INDEX" {
		t.Errorf("index flags were inferred: %+v", p)
	}
}

func TestFoundationRetainsPaginationEvidence(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	reviewFoundationSeed(t, conn, reviewFoundationBatch(t, id, "2025-01-06", "2025-01-06"))
	complete, calls := false, 0
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		calls++
		result := feed.Result{Metadata: foundationTestMetadata(req), Bars: []feed.Bar{foundationTestBar(req.End, "100")}, BarsComplete: complete, ActionsComplete: true}
		if !complete {
			result.Gaps = []feed.Gap{{Kind: "bars", Start: req.Start, End: req.End, Reason: "provider page truncated"}}
		}
		return result, nil
	})}})
	in := foundationTestInput(id)
	rows := reviewFoundationCollect(t, svc, in)
	p := reviewFoundationProfile(t, conn, id)
	if p.InitialStatus != "partial" || rows[1].Status != "partial" || !strings.Contains(fmt.Sprint(rows[1].Detail), "provider page truncated") {
		t.Errorf("truncation vanished: %+v %+v", p.Progress, rows[1].Detail)
	}
	for _, g := range p.InitialGaps {
		if g.Kind == security.GapBars {
			t.Errorf("observed price became a price gap: %+v", g)
		}
	}
	complete = true
	in.Now = in.Now.AddDate(0, 0, 1)
	in.RunID += "-retry"
	reviewFoundationCollect(t, svc, in)
	p = reviewFoundationProfile(t, conn, id)
	if p.InitialStatus != "complete" || calls != 2 {
		t.Errorf("pagination was not recovered: calls=%d %+v", calls, p.Progress)
	}
}

func TestFoundationClipsConfirmedPreListingEvidence(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	seed := reviewFoundationBatch(t, id, "2025-01-02", "2025-01-03")
	seed.Profile.ListedDate = nil
	reviewFoundationSeed(t, conn, seed)
	listed := foundationDay("2025-01-03")
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		meta := foundationTestMetadata(req)
		meta.ListedDate = listed
		return feed.Result{Metadata: meta, Bars: []feed.Bar{foundationTestBar(listed, "100")}, BarsComplete: true, ActionsComplete: true,
			Actions: []feed.Action{{Date: req.Start, SplitFactor: feed.Decimal("2")}}}, nil
	})}})
	reviewFoundationCollect(t, svc, foundationTestInput(id))
	p := reviewFoundationProfile(t, conn, id)
	if p.InitialStatus != "complete" || !p.InitialStart.Equal(*seed.Profile.InitialStart) || !p.ListedDate.Equal(listed) {
		t.Errorf("verified listing did not excuse the historical prefix: %+v", p)
	}
	for _, w := range p.CoverageWatermarks {
		if w.Span.Start.Before(listed) {
			t.Errorf("listing alone advanced source watermark: %+v", w)
		}
	}
	var count int64
	if err := conn.Table("md_corporate_actions").Count(&count).Error; err != nil || count != 0 {
		t.Errorf("published event before verified listing: %d %v", count, err)
	}
}

func TestFoundationHolidayCutoffClipsAndMergesRequest(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "CN:stock:600519.SH"
	seed := reviewFoundationBatch(t, id, "2025-01-21", "2025-02-07")
	seed.Profile.ListedDate = nil
	seed.Span = security.Span{Start: *seed.Profile.InitialStart, End: *seed.Profile.InitialEnd}
	seed.BarsComplete, seed.ActionsComplete = true, true
	seed.Gaps = []security.Gap{{Kind: security.GapBars, Span: security.Span{Start: foundationDay("2025-01-24"), End: foundationDay("2025-02-06")}, Reason: "initial gap"}}
	reviewFoundationSeed(t, conn, seed)
	var windows []security.Span
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"eastmoney": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		windows = append(windows, security.Span{Start: req.Start, End: req.End})
		var bars []feed.Bar
		for _, date := range []string{"2025-01-23", "2025-01-24", "2025-01-27"} {
			bars = append(bars, foundationTestBar(foundationDay(date), "100"))
		}
		return feed.Result{Metadata: foundationTestMetadata(req), Bars: bars, BarsComplete: true, ActionsComplete: true}, nil
	})}})
	in := foundationTestInput(id)
	in.Families = []string{"md_daily_bars"}
	in.Start, in.End, in.Session, in.Now = "2025-01-23", "2025-02-05", "2025-02-05", foundationDay("2025-01-31")
	reviewFoundationCollect(t, svc, in)
	want := []security.Span{{Start: foundationDay("2025-01-23"), End: foundationDay("2025-01-27")}}
	if !reflect.DeepEqual(windows, want) {
		t.Errorf("Lunar New Year cutoff windows %v, want %v", windows, want)
	}
	p := reviewFoundationProfile(t, conn, id)
	if len(p.InitialGaps) != 1 || !p.InitialGaps[0].Span.Start.Equal(foundationDay("2025-01-28")) || !p.InitialEnd.Equal(*seed.Profile.InitialEnd) {
		t.Errorf("resume changed the future portion of the checkpoint: %+v", p.Progress)
	}
}

func TestFoundationConcurrentFirstRequests(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	reached, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	older := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		close(reached)
		<-resume
		meta := foundationTestMetadata(req)
		meta.Name = "older name"
		return feed.Result{Metadata: meta, BarsComplete: true, ActionsComplete: true, Bars: []feed.Bar{
			foundationTestBar(meta.ListedDate, "100"), foundationTestBar(foundationDay("2025-01-03"), "101"), foundationTestBar(req.End, "99"),
		}}, nil
	})}})
	newer := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		meta := foundationTestMetadata(req)
		meta.Name = "newer name"
		return feed.Result{Metadata: meta, BarsComplete: true, ActionsComplete: true, Bars: []feed.Bar{foundationTestBar(req.End, "105")}}, nil
	})}})
	first := foundationTestInput(id)
	done := make(chan error, 1)
	go func() {
		_, status, err := older.CollectFoundation(context.Background(), first)
		if err == nil && status.Error != nil {
			err = fmt.Errorf("ledger: %s", *status.Error)
		}
		done <- err
	}()
	select {
	case <-reached:
	case <-time.After(5 * time.Second):
		t.Fatal("older request did not reach history")
	}
	second := first
	second.Now = first.Now.Add(time.Hour)
	second.RunID += "-newer"
	reviewFoundationCollect(t, newer, second)
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	profile := reviewFoundationProfile(t, conn, id)
	if profile.InitialStatus != "complete" || profile.NameEN == nil || *profile.NameEN != "newer name" || !profile.FetchedAt.Equal(second.Now) {
		t.Errorf("late first request regressed newer profile: %+v", profile)
	}
	var bars []struct {
		Close    string
		Previous *string
	}
	if err := conn.Table("md_daily_bars").Select("close::text AS close, prev_close::text AS previous").Order("trade_date, revision").Scan(&bars).Error; err != nil {
		t.Fatal(err)
	}
	var closes []string
	for _, bar := range bars {
		closes = append(closes, bar.Close)
	}
	if !reflect.DeepEqual(closes, []string{"100.000000", "101.000000", "105.000000", "105.000000"}) {
		t.Fatalf("late first request lost gaps or overwrote close: %v", closes)
	}
	// The older response has the adjacent close that the newer response could not observe.
	if bars[2].Previous != nil || bars[3].Previous == nil || *bars[3].Previous != "101.000000" {
		t.Errorf("late completion did not add precisely one optional previous-close revision: %+v", bars)
	}
}

func TestFoundationTransactionFailureThenRestart(t *testing.T) {
	conn := dbtest.Migrated(t)
	id := "US:stock:AAPL"
	reviewFoundationSeed(t, conn, reviewFoundationBatch(t, id, "2025-01-03", "2025-01-03"))
	if err := conn.Exec(`CREATE FUNCTION reject_review_bar() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'test rejects second foundation window'; END $$`).Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(`CREATE TRIGGER reject_review_bar BEFORE INSERT ON md_daily_bars FOR EACH ROW
		WHEN (NEW.trade_date = DATE '2025-01-06') EXECUTE FUNCTION reject_review_bar()`).Error; err != nil {
		t.Fatal(err)
	}
	var windows []security.Span
	sources := FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
		windows = append(windows, security.Span{Start: req.Start, End: req.End})
		return feed.Result{Metadata: foundationTestMetadata(req), Bars: []feed.Bar{foundationTestBar(req.End, "100")}, BarsComplete: true, ActionsComplete: true}, nil
	})}}
	in := foundationTestInput(id)
	in.Families = []string{"md_daily_bars"}
	rows := reviewFoundationCollect(t, reviewFoundationService(conn, sources), in)
	if rows[1].OKCount != 0 || rows[1].Status != "failed" {
		t.Errorf("failed transaction counted as OK: %+v", rows[1])
	}
	var count int64
	if err := conn.Table("md_daily_bars").Count(&count).Error; err != nil || count != 0 {
		t.Errorf("transaction left rows after rollback: %d %v", count, err)
	}
	if err := conn.Exec(`DROP TRIGGER reject_review_bar ON md_daily_bars`).Error; err != nil {
		t.Fatal(err)
	}
	in.RunID += "-restart"
	rows = reviewFoundationCollect(t, reviewFoundationService(conn, sources), in)
	if rows[1].Status != "success" || len(windows) != 4 || !reflect.DeepEqual(windows[:2], windows[2:]) {
		t.Errorf("restart did not repeat both uncommitted windows: %v %+v", windows, rows[1])
	}
}

func TestFoundationRetainsPartialPageOnTerminalFailure(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		terminalOnPrimary, parse bool
		attempts                 int
	}{
		{name: "backup_403", attempts: 7},
		{name: "primary_retry_403", terminalOnPrimary: true, attempts: 3},
		{name: "backup_parse", parse: true, attempts: 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := dbtest.Migrated(t)
			const id = "CN:index:000300.SH"
			primaryCalls, backupCalls := 0, 0
			terminal := func() (feed.Result, error) {
				if tc.parse {
					return feed.Result{Attempts: []httpx.Attempt{{Kind: httpx.Parse, Status: 200}}}, feed.Invalid("malformed backup response")
				}
				return feed.Result{Attempts: []httpx.Attempt{{Kind: httpx.HTTP4xx, Status: 403}}}, httpx.StatusError(403, "upstream refused", "")
			}
			sources := FoundationSources{History: map[string]feed.Source{
				"eastmoney": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
					primaryCalls++
					if tc.terminalOnPrimary && primaryCalls > 1 {
						return terminal()
					}
					return feed.Result{Metadata: foundationTestMetadata(req), Bars: []feed.Bar{foundationTestBar(foundationDay("2025-01-02"), "100")},
						Attempts: []httpx.Attempt{{Status: 200}, {Kind: httpx.HTTP5xx, Status: 503}}}, httpx.StatusError(503, "later page failed", "")
				}),
				"csindex": foundationFeed(func(context.Context, feed.Request) (feed.Result, error) { backupCalls++; return terminal() }),
				"tencent": foundationFeed(func(context.Context, feed.Request) (feed.Result, error) {
					t.Error("terminal failure must stop source selection")
					return feed.Result{}, feed.Empty("unreachable")
				}),
			}}
			in := foundationTestInput(id)
			rows := reviewFoundationCollect(t, reviewFoundationService(conn, sources), in)
			var sourcesWritten []string
			if err := conn.Table("md_daily_bars").Pluck("source", &sourcesWritten).Error; err != nil {
				t.Fatal(err)
			}
			wantBackups := 1
			if tc.terminalOnPrimary {
				wantBackups = 0
			}
			encoded, err := json.Marshal(rows[1].Detail["targets"])
			var targets []Record
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &targets); err != nil || len(targets) != 1 || backupCalls != wantBackups {
				t.Fatalf("targets=%s backups=%d err=%v", encoded, backupCalls, err)
			}
			if count := targets[0].Attempts; count == nil || *count != tc.attempts {
				t.Errorf("lost HTTP attempts: %s", encoded)
			}
			if tc.parse {
				if rows[1].Status != "failed" || rows[1].OKCount != 0 || len(sourcesWritten) != 0 {
					t.Fatalf("parse failure wrote data: %+v %v", rows[1], sourcesWritten)
				}
				return
			}
			if rows[1].Status != "partial" || rows[1].OKCount != 1 || !reflect.DeepEqual(sourcesWritten, []string{"eastmoney"}) ||
				targets[0].HTTPStatus == nil || *targets[0].HTTPStatus != 403 {
				t.Fatalf("stopped retry discarded verified page or terminal failure: %+v %s %v", rows[1], encoded, sourcesWritten)
			}
			var retryWindows []security.Span
			sources.History["eastmoney"] = foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
				retryWindows = append(retryWindows, security.Span{Start: req.Start, End: req.End})
				return feed.Result{Metadata: foundationTestMetadata(req), BarsComplete: true, ActionsComplete: true,
					Bars: []feed.Bar{foundationTestBar(req.Start, "101"), foundationTestBar(req.End, "102")}}, nil
			})
			in.Now = in.Now.AddDate(0, 0, 1)
			in.RunID += "-retry"
			reviewFoundationCollect(t, reviewFoundationService(conn, sources), in)
			want := []security.Span{{Start: foundationDay("2025-01-03"), End: foundationDay("2025-01-06")}}
			if profile := reviewFoundationProfile(t, conn, id); profile.InitialStatus != "complete" || !reflect.DeepEqual(retryWindows, want) {
				t.Errorf("retry did not finish the missing span: %v %+v", retryWindows, profile.Progress)
			}
		})
	}
}

func TestFoundationConcurrentFirstRequestsPreserveVerifiedExchange(t *testing.T) {
	conn := dbtest.Migrated(t)
	const id = "US:stock:AAPL"
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	service := func(name, exchange string, wait bool) Service {
		return reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
			if wait {
				close(started)
				<-resume
			}
			meta := foundationTestMetadata(req)
			meta.Name, meta.Exchange, meta.ListedDate = name, exchange, req.End
			return feed.Result{Metadata: meta, Bars: []feed.Bar{foundationTestBar(req.End, "100")}, BarsComplete: true, ActionsComplete: true}, nil
		})}})
	}
	older := foundationTestInput(id)
	newer := older
	newer.Now = older.Now.Add(time.Hour)
	newer.RunID += "-newer"
	done := make(chan error, 1)
	go func() {
		_, status, err := service("later name", "", true).CollectFoundation(context.Background(), newer)
		if err == nil && status.Error != nil {
			err = fmt.Errorf("ledger: %s", *status.Error)
		}
		done <- err
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("later request did not read the missing profile")
	}
	reviewFoundationCollect(t, service("earlier name", "XNAS", false), older)
	if profile := reviewFoundationProfile(t, conn, id); profile.Exchange != "NASDAQ" {
		t.Fatal(profile)
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	profile := reviewFoundationProfile(t, conn, id)
	if profile.Exchange != "NASDAQ" || profile.NameEN == nil || *profile.NameEN != "later name" || !profile.FetchedAt.Equal(newer.Now) {
		t.Errorf("concurrent first refresh overwrote verified exchange or lost later metadata: %+v", profile)
	}
}

func TestFoundationTiingoWeekendPrefixNeedsNoRecovery(t *testing.T) {
	conn := dbtest.Migrated(t)
	const id = "US:stock:AAPL"
	seed := reviewFoundationBatch(t, id, "2025-01-04", "2025-01-06")
	seed.Profile.ListedDate = nil
	reviewFoundationSeed(t, conn, seed)
	in := foundationTestInput(id)
	in.Start = "2025-01-04"
	cfg, err := LoadFoundationConfig("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	calendar := cfg.Calendars["US"]
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tiingo/daily/AAPL":
			_, _ = fmt.Fprint(w, `{"ticker":"AAPL","assetType":"stock","exchangeCode":"NASDAQ","startDate":"2025-01-06","endDate":"2025-01-06"}`)
		case "/tiingo/daily/AAPL/prices":
			_, _ = fmt.Fprint(w, `[{"date":"2025-01-06","open":100,"high":100,"low":100,"close":100,"volume":1000,"splitFactor":1,"divCash":0}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := tiingo.New(feed.Options{BaseURL: server.URL, Client: server.Client(), Now: func() time.Time { return in.Now }, Limiter: feed.NewLimiter(0),
		Quota: feed.NewQuota(feed.QuotaLimits{}), TradingSession: func(_ feed.Request, day time.Time) (bool, bool) { return calendar.IsTradingDay(day) },
		Credentials: func() (feed.Credentials, error) { return feed.Credentials{TiingoAPIKey: "fixture-key"}, nil }})
	var observed feed.Result
	fetches := 0
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"tiingo": foundationFeed(func(ctx context.Context, req feed.Request) (feed.Result, error) {
		fetches++
		var err error
		observed, err = client.Fetch(ctx, req)
		return observed, err
	})}})
	rows := reviewFoundationCollect(t, svc, in)
	profile := reviewFoundationProfile(t, conn, id)
	if rows[1].Status != "success" || profile.InitialStatus != "complete" || len(profile.InitialGaps) != 0 {
		t.Errorf("weekend reopened event coverage: %+v %+v", profile.Progress, rows[1])
	}
	backup, err := Normalize(observed, profile.ID, security.Span{Start: *seed.Profile.InitialStart, End: *seed.Profile.InitialEnd}, in.Now)
	if err != nil {
		t.Fatal(err)
	}
	FoundationCoverage(&backup, calendar, in.Now, nil)
	primary := backup
	primary.Gaps = nil
	if got := compareFoundation(primary, backup); got.Status != "match" || got.Samples != 1 {
		t.Errorf("weekend prevented parity: %+v", got)
	}
	in.RunID += "-refresh"
	reviewFoundationCollect(t, svc, in)
	if fetches != 1 {
		t.Errorf("profile refresh retried the non-trading prefix: %d history calls", fetches)
	}
}

func TestFoundationConflictingCNExchange(t *testing.T) {
	for _, pair := range [][2]string{{"002594.BJ", "SZSE"}, {"835185.SZ", "BSE"}} {
		for _, mode := range []string{"directory", "history", "existing"} {
			t.Run(pair[0]+"/"+mode, func(t *testing.T) {
				conn := dbtest.Migrated(t)
				in := foundationTestInput("CN:stock:" + pair[0])
				id, _ := security.ParseID(in.Targets[0])
				var before *model.Profile
				if mode == "existing" {
					b := reviewFoundationBatch(t, id.String(), in.Start, in.Session)
					b.Profile.Exchange = foundationExchange(id, "")
					reviewFoundationSeed(t, conn, b)
					before, _ = repository.LoadProfile(conn, id)
				}
				bad := func(r feed.Request) feed.Metadata { m := foundationTestMetadata(r); m.Exchange = pair[1]; return m }
				history, backup := 0, 0
				svc := reviewFoundationService(conn, FoundationSources{
					Directories: map[string]feed.Directory{"eastmoney": foundationDirectory(func(_ context.Context, r feed.Request) (feed.Metadata, error) {
						if mode == "history" {
							return feed.Metadata{}, feed.Empty("missing directory")
						}
						if mode == "existing" {
							return foundationTestMetadata(r), nil
						}
						return bad(r), nil
					})},
					History: map[string]feed.Source{"eastmoney": foundationFeed(func(_ context.Context, r feed.Request) (feed.Result, error) {
						history++
						return feed.Result{Metadata: bad(r), Bars: []feed.Bar{foundationTestBar(r.End, "100")}}, nil
					}),
						"tencent": foundationFeed(func(context.Context, feed.Request) (feed.Result, error) { backup++; return feed.Result{}, nil })}})
				rows := reviewFoundationCollect(t, svc, in)
				after, err := repository.LoadProfile(conn, id)
				if err != nil || !reflect.DeepEqual(before, after) || backup != 0 || mode == "directory" && history != 0 || mode != "directory" && history != 1 || rows[0].Status != "failed" {
					t.Fatalf("identity conflict leaked, history=%d backup=%d status=%s profile=%+v %v", history, backup, rows[0].Status, after, err)
				}
			})
		}
	}
}

func TestHKCashRevisionPreservesCapital(t *testing.T) {
	conn := dbtest.Migrated(t)
	in := foundationTestInput("HK:stock:00700.HK")
	id, _ := security.ParseID(in.Targets[0])
	start, end := foundationDay("2025-01-02"), foundationDay("2025-01-03")
	span := security.Span{Start: start, End: end}
	first := in.Now
	for i, quote := range []string{"CNY", "HKD", "HKD", "CNY", "CNY", "CNY"} {
		now := first.Add(time.Duration(i) * time.Hour)
		if i == 3 {
			now = first.Add(90 * time.Minute)
		}
		event := feed.Action{Date: end, CashDividend: feed.Decimal("2"), DividendCurrency: quote, RawNote: "paid " + quote}
		if quote == "HKD" {
			event.CashDividend = feed.Decimal("2.5")
		}
		if i == 0 {
			event.SplitFactor = feed.Decimal("2")
			event.RightsRatio = feed.Decimal("0.5")
			event.RightsPrice = feed.Decimal("4")
		}
		result := feed.Result{Metadata: feed.Metadata{Currency: "HKD"}, Bars: []feed.Bar{foundationTestBar(start, "100"), foundationTestBar(end, "40")}, BarsComplete: true, DividendsComplete: i != 4, Actions: []feed.Action{event}}
		result.Gap("splits", start, end, "unsupported")
		b, err := Normalize(result, id, span, now)
		if err != nil {
			t.Fatal(err)
		}
		b.IsBackup = i == 5
		b.Source, b.Profile.Source = "eastmoney", "eastmoney"
		b.Profile.InitialStart, b.Profile.InitialEnd = &start, &end
		reviewFoundationSeed(t, conn, b)
	}
	for _, cut := range []time.Time{first, first.Add(8 * time.Hour)} {
		bars, actions, err := repository.LoadHistory(conn, id, span, cut)
		if err != nil || len(actions) != 1 || len(bars) != 2 {
			t.Fatal(actions, err)
		}
		a := actions[0]
		want, price := "HKD", "39.8" // (100 - 2.5 + 4 * 0.5) / (2 + 0.5)
		if cut.Equal(first) {
			want, price = "CNY", "40"
		}
		if a.DividendCurrency != want || a.SplitFactor.String() != "2" || a.RightsRatio.String() != "0.5" || a.RightsPrice == nil || a.RightsPrice.String() != "4" {
			t.Fatalf("want %s and unchanged capital: %+v", want, a)
		}
		adjusted, warnings, err := security.Adjust(bars, actions, security.ModeQFQ, "HKD")
		if err != nil || len(adjusted) != 2 || adjusted[0].Close.String() != price || (len(warnings) > 0) != cut.Equal(first) {
			t.Fatal(adjusted, warnings, err)
		}
	}
	var n int
	var note string
	if err := conn.Raw("SELECT count(*),max(raw_note) FILTER (WHERE revision=2) FROM md_corporate_actions").Row().Scan(&n, &note); err != nil || n != 2 || note != "paid HKD" {
		t.Fatal(n, note, err)
	}
	if p := reviewFoundationProfile(t, conn, id.String()); p.InitialStatus != "partial" || len(p.InitialGaps) == 0 {
		t.Fatal(p)
	}
}

func TestFoundationPendingCalendarRestart(t *testing.T) {
	conn := dbtest.Migrated(t)
	in := foundationTestInput("CN:stock:002594.SZ")
	in.Start = "2024-01-03"
	in.Session, in.Now = "2025-07-01", foundationDay("2025-07-02")
	original := security.Span{Start: foundationDay(in.Start), End: foundationDay(in.Session)}
	var seen []security.Span
	sources := FoundationSources{Directories: map[string]feed.Directory{"eastmoney": foundationDirectory(func(_ context.Context, r feed.Request) (feed.Metadata, error) {
		m := foundationTestMetadata(r)
		m.ListedDate = time.Time{}
		return m, nil
	})}, History: map[string]feed.Source{"eastmoney": foundationFeed(func(_ context.Context, r feed.Request) (feed.Result, error) {
		seen = append(seen, security.Span{Start: r.Start, End: r.End})
		return feed.Result{Metadata: feed.Metadata{Market: "CN", AssetType: "stock"}, Bars: []feed.Bar{foundationTestBar(r.End, "20")}, BarsComplete: true, ActionsComplete: true}, nil
	})}}
	for n := 0; n < 3; n++ {
		cfg, err := LoadFoundationConfig("../../../..")
		if err != nil {
			t.Fatal(err)
		}
		if n < 2 {
			delete(cfg.Calendars, "CN")
		}
		plan, err := cfg.plan(in)
		if err != nil {
			t.Fatal(err)
		}
		f := Foundation{Config: cfg, Deps: NewDeps(conn), Sources: sources}
		if _, status, err := f.collect(context.Background(), plan, in); err != nil || status.Error != nil {
			t.Fatal(status, err)
		}
		p := reviewFoundationProfile(t, conn, in.Targets[0])
		if n < 2 {
			if len(seen) != 0 || p.InitialStart != nil || p.InitialStatus != "pending" || len(p.InitialGaps) != 1 || p.InitialGaps[0].Kind != security.GapCalendar || p.InitialGaps[0].Span != original || p.InitialGaps[0].Reason == "" {
				t.Fatalf("lost original request: %+v", p.Progress)
			}
		} else if len(seen) != 1 || seen[0] != original || p.InitialStart == nil || !p.InitialStart.Equal(original.Start) || !p.InitialEnd.Equal(original.End) {
			t.Fatalf("retry: %v %+v", seen, p.Progress)
		}
		in.RunID += "next"
		in.Start = "2025-08-11"
		in.Session = in.Start
		in.Now = foundationDay("2025-08-12")
	}
}

func TestFoundationConcurrentPendingCalendarRecovery(t *testing.T) {
	for _, tc := range []struct{ name, start, end string }{
		{"disjoint", "2022-01-03", "2023-03-02"},
		{"contained", "2024-01-03", "2025-07-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn := dbtest.Migrated(t)
			loadConfig := func() FoundationConfig {
				t.Helper()
				cfg, err := LoadFoundationConfig("../../../..")
				if err != nil {
					t.Fatal(err)
				}
				return cfg
			}
			known, unknown := loadConfig(), loadConfig()
			delete(unknown.Calendars, "CN")
			calendar := known.Calendars["CN"]
			calendar.ValidFrom = foundationDay("2022-01-01") // Simulate publication of the older calendar.
			known.Calendars["CN"] = calendar
			completeHistory := func(r feed.Request) feed.Result {
				var bars []feed.Bar
				for d := r.Start; !d.After(r.End); d = d.AddDate(0, 0, 1) {
					if trading, _ := calendar.IsTradingDay(d); trading {
						bars = append(bars, foundationTestBar(d, "100"))
					}
				}
				return feed.Result{Bars: bars, BarsComplete: true}
			}
			newCollector := func(cfg FoundationConfig, source foundationFeed) Foundation {
				return Foundation{Config: cfg, Deps: NewDeps(conn), Sources: FoundationSources{
					History: map[string]feed.Source{"eastmoney": source},
				}}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			run := func(f Foundation, in FoundationInput) error {
				plan, err := f.Config.plan(in)
				if err != nil {
					return err
				}
				_, status, err := f.collect(ctx, plan, in)
				if err == nil && status.Error != nil {
					return fmt.Errorf("writing collect status: %s", *status.Error)
				}
				return err
			}
			a := foundationTestInput("CN:index:399001.SZ")
			a.RunID, a.Start, a.Session, a.Now = "calendar-a", "2024-01-02", "2025-08-08", foundationDay("2025-08-09")
			started, release := make(chan struct{}), make(chan struct{})
			collectorA := newCollector(known, func(ctx context.Context, r feed.Request) (feed.Result, error) {
				close(started)
				select {
				case <-release:
					return completeHistory(r), nil
				case <-ctx.Done():
					return feed.Result{}, ctx.Err()
				}
			})
			done := make(chan struct{})
			var aErr error
			go func() {
				defer close(done)
				aErr = run(collectorA, a)
			}()
			defer func() {
				cancel()
				<-done
			}()
			select {
			case <-started:
			case <-done:
				t.Fatalf("A finished before requesting history: %v", aErr)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}

			b := a
			b.RunID, b.Start, b.Session, b.Now = "calendar-b", tc.start, tc.end, a.Now.Add(time.Hour)
			original := security.Span{Start: foundationDay(b.Start), End: foundationDay(b.Session)}
			collectorB := newCollector(unknown, func(context.Context, feed.Request) (feed.Result, error) {
				t.Error("B requested history with an unknown calendar")
				return feed.Result{}, nil
			})
			if err := run(collectorB, b); err != nil {
				t.Fatal(err)
			}
			assertPending := func() {
				t.Helper()
				p := reviewFoundationProfile(t, conn, a.Targets[0])
				if p.InitialStart != nil || p.InitialEnd != nil || p.InitialStatus != "pending" ||
					len(p.InitialGaps) != 1 || p.InitialGaps[0].Kind != security.GapCalendar || p.InitialGaps[0].Span != original {
					t.Fatalf("B's original pending request changed: %+v", p.Progress)
				}
			}
			assertPending()
			close(release)
			<-done
			if aErr != nil {
				t.Fatal(aErr)
			}
			assertPending()
			id, err := security.ParseID(a.Targets[0])
			if err != nil {
				t.Fatal(err)
			}
			aEnd := foundationDay(a.Session)
			bars, _, err := repository.LoadHistory(conn, id, security.Span{Start: aEnd, End: aEnd}, b.Now)
			if err != nil || len(bars) != 1 || bars[0].Close.String() != "100" {
				t.Fatalf("A's verified history was not stored: %v %v", bars, err)
			}

			var retried []security.Span
			recovery := newCollector(known, func(_ context.Context, r feed.Request) (feed.Result, error) {
				retried = append(retried, security.Span{Start: r.Start, End: r.End})
				return completeHistory(r), nil
			})
			refresh := foundationTestInput(a.Targets[0]) // Profile family only, with a request interval unrelated to B.
			refresh.RunID, refresh.Now = "calendar-recovery", b.Now.Add(time.Hour)
			if err := run(recovery, refresh); err != nil {
				t.Fatal(err)
			}
			if len(retried) != 1 || retried[0] != original {
				t.Fatalf("recovery queried %v, want %v", retried, original)
			}
			p := reviewFoundationProfile(t, conn, a.Targets[0])
			if p.InitialStart == nil || !p.InitialStart.Equal(original.Start) || p.InitialEnd == nil || !p.InitialEnd.Equal(original.End) ||
				p.InitialStatus != "complete" || len(p.InitialGaps) != 0 {
				t.Fatalf("recovery did not clear the pending request: %+v", p.Progress)
			}
			refresh.RunID, refresh.Now = "calendar-complete", refresh.Now.Add(time.Hour)
			if err := run(recovery, refresh); err != nil {
				t.Fatal(err)
			}
			if len(retried) != 1 {
				t.Fatalf("completed checkpoint queried history again: %v", retried)
			}
		})
	}
}

func TestFoundationVerifiedSuspensionPreviousClose(t *testing.T) {
	cfg, err := LoadFoundationConfig("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	id, _ := security.ParseID("CN:stock:002594.SZ")
	first, suspended, ex := foundationDay("2025-01-27"), foundationDay("2025-02-05"), foundationDay("2025-02-06")
	now := ex.Add(16 * time.Hour)
	span := security.Span{Start: first, End: ex}
	for _, confirmed := range []bool{false, true} {
		result := feed.Result{Bars: []feed.Bar{foundationTestBar(first, "100"), foundationTestBar(ex, "98")}, Actions: []feed.Action{{Date: ex, CashDividend: feed.Decimal("2"), DividendCurrency: "CNY"}}, BarsComplete: true, ActionsComplete: true}
		b, err := Normalize(result, id, span, now)
		if err != nil {
			t.Fatal(err)
		}
		var excused []time.Time
		if confirmed {
			excused = []time.Time{suspended}
		}
		FoundationCoverage(&b, cfg.Calendars["CN"], now, excused)
		if b.Bars[1].PrevClose != nil {
			t.Fatal("suspension must not synthesize stored prev_close")
		}
		bars, _, err := security.AdjustWithCalendar(b.Bars, b.Actions, security.ModeQFQ, "CNY", cfg.Calendars["CN"], excused)
		if confirmed && (err != nil || bars[0].Close.String() != "98") || !confirmed && err == nil {
			t.Fatalf("suspension confirmed=%v: %v %v", confirmed, bars, err)
		}
	}
}

func TestFoundationPendingCalendarAllowsExplicitKnownWindow(t *testing.T) {
	conn := dbtest.Migrated(t)
	input := foundationTestInput("CN:index:399001.SZ")
	input.Start, input.Session = "2023-03-01", "2023-03-02"
	var requests []security.Span
	svc := reviewFoundationService(conn, FoundationSources{History: map[string]feed.Source{"eastmoney": foundationFeed(func(_ context.Context, r feed.Request) (feed.Result, error) {
		requests = append(requests, security.Span{Start: r.Start, End: r.End})
		return feed.Result{Bars: []feed.Bar{foundationTestBar(r.End, "100")}, BarsComplete: true}, nil
	})}})
	reviewFoundationCollect(t, svc, input)
	input.Families = []string{"md_index_bars"}
	input.Start, input.Session = "2025-01-06", "2025-01-06"
	input.RunID += "-explicit"
	reviewFoundationCollect(t, svc, input)
	p := reviewFoundationProfile(t, conn, input.Targets[0])
	if len(requests) != 1 || requests[0].Start != foundationDay(input.Start) || requests[0].End != foundationDay(input.Session) || p.InitialStart != nil || len(p.InitialGaps) != 1 || p.InitialGaps[0].Span.Start != foundationDay("2023-03-01") {
		t.Fatal(requests, p.Progress)
	}
}
