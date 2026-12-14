package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/feed"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

type foundationFeed func(context.Context, feed.Request) (feed.Result, error)

func (f foundationFeed) Fetch(ctx context.Context, req feed.Request) (feed.Result, error) {
	return f(ctx, req)
}

type foundationDirectory func(context.Context, feed.Request) (feed.Metadata, error)

func (f foundationDirectory) Lookup(ctx context.Context, req feed.Request) (feed.Metadata, error) {
	return f(ctx, req)
}

func foundationDay(day string) time.Time { return feed.DateField(day) }

func foundationTestInput(target string) FoundationInput {
	return FoundationInput{Families: []string{"md_securities"}, Targets: []string{target}, Start: "2025-01-06", Session: "2025-01-06", Now: foundationDay("2025-01-07"), RunID: "t4", Trigger: "manual_family"}
}

func foundationTestBar(day time.Time, price string) feed.Bar {
	p := feed.Decimal(price)
	return feed.Bar{Date: day, Open: p, High: p, Low: p, Close: p, Volume: feed.Decimal("1000"), VolumeUnit: feed.Shares, PriceBasis: feed.Raw}
}

func foundationTestMetadata(req feed.Request) feed.Metadata {
	return feed.Metadata{Symbol: req.Symbol, Market: req.Market, AssetType: req.AssetType, Name: "Verified", ListedDate: foundationDay("2025-01-02")}
}

func TestFoundationRecovery(t *testing.T) {
	conn := dbtest.Migrated(t)
	deps := NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	write := deps.WriteRuns
	deps.WriteRuns = func(ctx context.Context, rows []model.FetchRun) ([]model.FetchRun, error) {
		// Persist the initial ledger with target detail truncated away. Recovery must read the checkpoint alone.
		for _, row := range rows {
			delete(row.Detail, "targets")
			row.Detail["targets_truncated"] = row.TargetCount
		}
		return write(ctx, rows)
	}
	input := foundationTestInput("US:stock:AAPL")
	id, _ := security.ParseID(input.Targets[0])
	var windows []security.Span
	newService := func() Service {
		return Service{FoundationRoot: "../../../..", Deps: func() (Deps, error) { return deps, nil }, FoundationSources: func(FoundationConfig) (FoundationSources, error) {
			return FoundationSources{
				Directories: map[string]feed.Directory{"sec": foundationDirectory(func(_ context.Context, req feed.Request) (feed.Metadata, error) {
					return foundationTestMetadata(req), nil
				})},
				History: map[string]feed.Source{"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
					windows = append(windows, security.Span{Start: req.Start, End: req.End})
					result := feed.Result{Metadata: foundationTestMetadata(req), BarsComplete: true, ActionsComplete: true}
					if len(windows) == 1 {
						result.Bars = []feed.Bar{foundationTestBar(req.Start, "100"), foundationTestBar(req.End, "105")}
						result.Actions = []feed.Action{{Date: req.Start, SplitFactor: feed.Decimal("2")}, {Date: req.End, SplitFactor: feed.Decimal("2")}}
					} else {
						result.Bars = []feed.Bar{foundationTestBar(req.Start, "102")}
					}
					return result, nil
				})},
			}, nil
		}}
	}
	for step, want := range []string{"partial", "complete", "complete"} {
		rows, written, err := newService().CollectFoundation(context.Background(), input)
		if err != nil || written.Error != nil || written.Written != len(rows) || len(rows) == 0 {
			t.Fatalf("step %d: %v %v %+v", step, err, written, rows)
		}
		profile, err := repository.LoadProfile(conn, id)
		if err != nil || profile == nil || profile.InitialStatus != want || !profile.InitialStart.Equal(foundationDay("2025-01-02")) || !profile.InitialEnd.Equal(foundationDay("2025-01-06")) {
			t.Fatalf("step %d: %+v %v", step, profile, err)
		}
		if step == 0 {
			if len(rows) != 2 || rows[1].Status != "partial" {
				t.Fatalf("first ledger = %+v", rows)
			}
			for _, w := range profile.CoverageWatermarks {
				if w.Kind == security.GapBars && feed.InWindow(foundationDay("2025-01-03"), w.Span.Start, w.Span.End) {
					t.Fatalf("watermark crossed missing bar: %+v", w)
				}
			}
		}
		if len(profile.ActionObservations) != 1 || len(profile.ActionObservations[0]) != 2 {
			t.Fatalf("step %d lost typed action observations: %+v", step, profile.ActionObservations)
		}
		if step == 0 {
			input.Now = input.Now.Add(-2 * time.Hour) // Older than the profile, but still after the January 6 close.
		} else {
			input.Now = input.Now.AddDate(0, 0, 1)
		}
		input.RunID += "-next"
	}
	gap := foundationDay("2025-01-03")
	if len(windows) != 2 || !reflect.DeepEqual(windows[1], security.Span{Start: gap, End: gap}) {
		t.Fatal(windows)
	}
}

func TestFoundationExpansion(t *testing.T) {
	cfg, err := LoadFoundationConfig("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	input := foundationTestInput("hk:index:hsi")
	input.IncludeCoreIndices, input.Markets = true, []string{"HK"}
	request, err := cfg.plan(input)
	if err != nil || len(request.targets) != 3 {
		t.Fatalf("%+v %v", request, err)
	}
}

func TestFoundationLedger(t *testing.T) {
	conn := dbtest.Migrated(t)
	deps := NewDeps(conn)
	deps.WriteRuns = func(context.Context, []model.FetchRun) ([]model.FetchRun, error) {
		return nil, errors.New("ledger failed")
	}
	svc := Service{FoundationRoot: "../../../..", Deps: func() (Deps, error) { return deps, nil }, FoundationSources: func(FoundationConfig) (FoundationSources, error) {
		return FoundationSources{History: map[string]feed.Source{"eastmoney": foundationFeed(func(context.Context, feed.Request) (feed.Result, error) {
			return feed.Result{}, feed.Empty("no rows")
		})}}, nil
	}}
	input := foundationTestInput("HK:index:HSI")
	input.IncludeCoreIndices, input.Markets = true, []string{"HK"}
	rows, status, err := svc.CollectFoundation(context.Background(), input)
	if err != nil || status.Written != 0 || status.Error == nil || len(rows) != 2 || rows[0].Family != "md_securities" || rows[1].Family != "md_index_bars" || rows[1].TargetCount != 3 || rows[1].Status != "failed" {
		t.Fatalf("%+v %+v %v", rows, status, err)
	}
}

func TestFoundationFallback(t *testing.T) {
	for _, test := range []struct {
		kind    httpx.Kind
		status  int
		primary int
		backup  int
	}{
		{httpx.HTTP429, 429, 3, 1}, {httpx.HTTP4xx, 403, 1, 0}, {httpx.Parse, 200, 1, 0},
		{httpx.Empty, 200, 1, 1}, {httpx.Timeout, 0, 3, 1}, {httpx.Network, 0, 3, 1}, {httpx.HTTP5xx, 503, 3, 1},
	} {
		t.Run(string(test.kind), func(t *testing.T) {
			id, _ := security.ParseID("US:stock:AAPL")
			calls, backups := 0, 0
			f := Foundation{Deps: Deps{Sleep: func(time.Duration) {}}, Sources: FoundationSources{History: map[string]feed.Source{
				"yfinance": foundationFeed(func(context.Context, feed.Request) (feed.Result, error) {
					calls++
					attempt := httpx.Attempt{Kind: test.kind, Status: test.status}
					return feed.Result{Attempts: []httpx.Attempt{attempt}}, &httpx.Error{Kind: test.kind, Status: test.status, Message: "primary failed", Attempts: []httpx.Attempt{attempt}}
				}),
				"tiingo": foundationFeed(func(context.Context, feed.Request) (feed.Result, error) {
					backups++
					return feed.Result{Attempts: []httpx.Attempt{{Status: 503, Kind: httpx.HTTP5xx}}}, httpx.StatusError(503, "backup failed", "")
				}),
			}}}
			day := foundationDay("2025-01-06")
			got := f.history(context.Background(), model.Profile{ID: id}, true, security.Span{Start: day, End: day}, day.AddDate(0, 0, 1))
			if calls != test.primary || backups != test.backup || len(got.attempts) != calls+backups || got.err == nil || got.backup != (backups > 0) {
				t.Fatalf("primary=%d backup=%d %+v", calls, backups, got)
			}
		})
	}
}

func TestFoundationBackupAndIsolation(t *testing.T) {
	conn := dbtest.Migrated(t)
	deps := NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	backupCalls := 0
	svc := Service{FoundationRoot: "../../../..", Deps: func() (Deps, error) { return deps, nil }, FoundationSources: func(FoundationConfig) (FoundationSources, error) {
		return FoundationSources{
			Directories: map[string]feed.Directory{"sec": foundationDirectory(func(_ context.Context, req feed.Request) (feed.Metadata, error) {
				meta := foundationTestMetadata(req)
				meta.AssetType = "" // The SEC company list alone cannot prove stock identity.
				if req.Symbol == "AAPL" {
					meta.AssetType = "stock"
				}
				return meta, nil
			})},
			History: map[string]feed.Source{
				"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
					if req.Symbol == "SPY" {
						return feed.Result{Metadata: feed.Metadata{AssetType: "etf"}}, nil
					}
					return feed.Result{}, feed.Empty("empty primary page")
				}),
				"tiingo": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
					backupCalls++
					return feed.Result{Metadata: foundationTestMetadata(req), Bars: []feed.Bar{foundationTestBar(req.End, "100")}, BarsComplete: true,
						Actions: []feed.Action{{Date: req.End, SplitFactor: feed.Decimal("2")}}}, nil
				}),
			},
		}, nil
	}}
	input := foundationTestInput("US:stock:SPY")
	input.Targets = append(input.Targets, "US:stock:AAPL")
	rows, status, err := svc.CollectFoundation(context.Background(), input)
	if err != nil || status.Error != nil || len(rows) != 2 || rows[1].Status != "partial" || backupCalls != 1 || rows[1].Detail["actions_skipped_on_backup"] != 1 {
		t.Fatalf("backup=%d %+v %v %+v", backupCalls, status, err, rows)
	}
	spy, _ := security.ParseID("US:stock:SPY")
	if profile, err := repository.LoadProfile(conn, spy); err != nil || profile != nil {
		t.Fatalf("unexpected ETF write: %+v %v", profile, err)
	}
	aapl, _ := security.ParseID("US:stock:AAPL")
	profile, err := repository.LoadProfile(conn, aapl)
	if err != nil || profile == nil || profile.InitialStatus != "partial" {
		t.Fatalf("unexpected stock result: %+v %v", profile, err)
	}
	var count int64
	if err := conn.Table("md_corporate_actions").Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("backup actions persisted: %d %v", count, err)
	}
}

func TestFoundationKeepsObservedBarsWhenPageFails(t *testing.T) {
	conn := dbtest.Migrated(t)
	deps := NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	svc := Service{FoundationRoot: "../../../..", Deps: func() (Deps, error) { return deps, nil }, FoundationSources: func(FoundationConfig) (FoundationSources, error) {
		return FoundationSources{History: map[string]feed.Source{
			"eastmoney": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
				return feed.Result{Metadata: foundationTestMetadata(req), Bars: []feed.Bar{foundationTestBar(foundationDay("2025-01-02"), "100")}},
					httpx.StatusError(503, "later page failed", "")
			}),
			"tencent": foundationFeed(func(context.Context, feed.Request) (feed.Result, error) {
				return feed.Result{}, feed.Empty("backup returned no history")
			}),
		}}, nil
	}}
	input := foundationTestInput("HK:index:HSI")
	rows, status, err := svc.CollectFoundation(context.Background(), input)
	if err != nil || status.Error != nil || len(rows) != 2 || rows[1].Status != "partial" {
		t.Fatalf("%+v %+v %v", rows, status, err)
	}
	var source string
	if err := conn.Table("md_daily_bars").Select("source").Scan(&source).Error; err != nil || source != "eastmoney" {
		t.Fatalf("lost first page or wrong provenance: %q %v", source, err)
	}
}

func TestFoundationParityDoesNotWriteBackup(t *testing.T) {
	conn := dbtest.Migrated(t)
	deps := NewDeps(conn)
	deps.Sleep = func(time.Duration) {}
	backupCalls := 0
	service := Service{FoundationRoot: "../../../..", Deps: func() (Deps, error) { return deps, nil }, FoundationSources: func(FoundationConfig) (FoundationSources, error) {
		return FoundationSources{History: map[string]feed.Source{
			"yfinance": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
				meta := foundationTestMetadata(req)
				meta.ListedDate = req.End
				return feed.Result{Metadata: meta, Bars: []feed.Bar{foundationTestBar(req.End, "100")}, BarsComplete: true, ActionsComplete: true,
					Attempts: []httpx.Attempt{{Status: 200}}}, nil
			}),
			"tiingo": foundationFeed(func(_ context.Context, req feed.Request) (feed.Result, error) {
				backupCalls++
				return feed.Result{Attempts: []httpx.Attempt{{Status: 429, Kind: httpx.HTTP429}}}, httpx.StatusError(429, "backup limit", "")
			}),
		}}, nil
	}}
	input := foundationTestInput("US:stock:AAPL")
	input.Families = []string{"md_daily_bars"}
	for _, verify := range []bool{false, true} {
		input.VerifyBackup = verify
		rows, written, err := service.CollectFoundation(context.Background(), input)
		if err != nil || written.Error != nil || len(rows) != 2 || rows[1].Status != "success" {
			t.Fatalf("%+v %+v %v", rows, written, err)
		}
		parity, reported := rows[1].Detail["parity"].(map[string][]foundationParity)
		if reported != verify {
			t.Fatal(parity, verify)
		}
		if verify {
			result := parity["US:stock:AAPL"][0]
			if result.Status != "unverifiable" || result.Reason != string(httpx.HTTP429) || result.HTTPStatus == nil || *result.HTTPStatus != 429 || result.Attempts != 1 || backupCalls != 1 {
				t.Fatal(result, backupCalls)
			}
		} else if backupCalls != 0 {
			t.Fatal("unexpected backup fetch")
		}
		encoded, err := json.Marshal(rows[1].Detail["targets"])
		var targets []Record
		if err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(encoded, &targets); err != nil || len(targets) != 1 {
			t.Fatalf("%s %v", encoded, err)
		}
		wantAttempts := 1
		if verify {
			wantAttempts++
		}
		target := targets[0]
		if target.HTTPStatus == nil || *target.HTTPStatus != 200 || target.Attempts == nil || *target.Attempts != wantAttempts || target.SourceUsed == nil || *target.SourceUsed != "yfinance" {
			t.Fatalf("parity changed primary status or attempts: %s", encoded)
		}
		input.Now = input.Now.AddDate(0, 0, 1)
		input.RunID += "-verify"
	}
	var count int64
	if err := conn.Table("md_daily_bars").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("parity changed stored bars: %d %v", count, err)
	}
}

func TestFoundationLedgerTargetLimit(t *testing.T) {
	tally := newFoundationTally(foundationStocks)
	last := fmt.Sprintf("US:stock:T%04d", targetsMax)
	for i := 0; i < targetsMax+1; i++ {
		id := fmt.Sprintf("US:stock:T%04d", i)
		status := "match"
		if id == last {
			status = "difference"
		}
		tally.add(foundationTarget{ID: id, usable: true, Parity: []foundationParity{{Status: status}}})
	}
	row := tally.row(RowParams{})
	if row.TargetCount != targetsMax+1 || row.OKCount != targetsMax+1 || row.Detail["targets_truncated"] != 1 ||
		reflect.ValueOf(row.Detail["targets"]).Len() != targetsMax {
		t.Fatal("truncation corrupted ledger counts")
	}
	parity := row.Detail["parity"].(map[string][]foundationParity)
	counts := row.Detail["parity_counts"].(map[string]int)
	if len(parity[last]) != 1 || parity[last][0].Status != "difference" || counts["difference"] != 1 || counts["match"] != targetsMax || row.Detail["parity_targets_truncated"] != 1 {
		t.Fatal("parity truncation discarded the exceptional target or totals")
	}
}
