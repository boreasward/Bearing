package repository_test

// The multi-market foundation: profiles, raw daily bars and the first-backfill progress, written by StoreFoundation inside
// the caller's transaction and read back by LoadProfile / LoadHistory.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/security"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
	"github.com/boreasward/Bearing/backend/internal/marketdata/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

var aapl = security.ID{Market: security.MarketUS, AssetType: security.AssetStock, Code: "AAPL"}

// ft is a fetch time on 2026-12-08, hour h UTC.
func ft(h int) time.Time { return time.Date(2026, 12, 8, h, 0, 0, 0, time.UTC) }

func dp(n int) *time.Time { t := day(n); return &t }

func dec(s string) *decimal.Decimal { v := decimal.RequireFromString(s); return &v }

func ip(n int) *int { return &n }

func fprofile(id security.ID, fetched time.Time) model.Profile {
	return model.Profile{ID: id, Exchange: "NASDAQ", NameEN: sp("Apple"), Currency: "USD", Status: "active",
		VendorSymbols: map[string]string{"yfinance": "AAPL"}, Source: "yfinance", FetchedAt: fetched}
}

// fbar is a bar that closes at c, with a range of five either side.
func fbar(n int, c string) security.Bar {
	closeAt := decimal.RequireFromString(c)
	return security.Bar{TradeDate: day(n), Open: closeAt, High: closeAt.Add(decimal.NewFromInt(5)),
		Low: closeAt.Sub(decimal.NewFromInt(5)), Close: closeAt, Volume: 1000}
}

func fbatch(fetched time.Time, run string, bars ...security.Bar) model.Batch {
	return model.Batch{Profile: fprofile(aapl, fetched), Bars: bars, Span: security.Span{Start: day(1), End: day(5)},
		Source: security.VendorYFinance, RunID: run, FetchedAt: fetched}
}

// migrate applies every migration to the schema of conn.
func migrate(t *testing.T, conn *gorm.DB) {
	t.Helper()
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, cfg.MigrationsDir, true); err != nil {
		t.Fatal(err)
	}
}

// store runs StoreFoundation in its own transaction.
func store(t *testing.T, conn *gorm.DB, batch model.Batch) model.Receipt {
	t.Helper()
	r, err := storeErr(conn, batch)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func storeErr(conn *gorm.DB, batch model.Batch) (model.Receipt, error) {
	var receipt model.Receipt
	err := conn.Transaction(func(tx *gorm.DB) error {
		var err error
		receipt, err = repository.StoreFoundation(tx, batch)
		return err
	})
	return receipt, err
}

func history(t *testing.T, conn *gorm.DB, id security.ID, cutoff time.Time) ([]security.Bar, []security.Action) {
	t.Helper()
	bars, actions, err := repository.LoadHistory(conn, id, security.Span{Start: day(1), End: day(31)}, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	return bars, actions
}

func gapText(gaps []security.Gap) string {
	var out []string
	for _, g := range gaps {
		out = append(out, fmt.Sprintf("%s:%s..%s(%s)", g.Kind, g.Span.Start.Format("01-02"), g.Span.End.Format("01-02"), g.Reason))
	}
	return strings.Join(out, " ")
}

func TestFoundationRevision(t *testing.T) {
	conn := open(t)
	first := store(t, conn, fbatch(ft(9), "r1", fbar(1, "100")))
	repeat := store(t, conn, fbatch(ft(10), "r2", fbar(1, "100")))
	corrected := store(t, conn, fbatch(ft(12), "r3", fbar(1, "101")))
	if first.Bars != 1 || repeat.Bars != 0 || corrected.Bars != 1 {
		t.Fatal(first, repeat, corrected)
	}
	if first.Profiles != 1 {
		t.Fatalf("first profile receipt %+v", first)
	}
	atOldCutoff, _ := history(t, conn, aapl, ft(11))
	if len(atOldCutoff) != 1 || !atOldCutoff[0].Close.Equal(decimal.NewFromInt(100)) {
		t.Fatal(atOldCutoff)
	}
	latest, _ := history(t, conn, aapl, ft(23))
	if len(latest) != 1 || !latest[0].Close.Equal(decimal.NewFromInt(101)) || !latest[0].TradeDate.Equal(day(1)) {
		t.Fatal(latest)
	}
	eq(t, column(t, conn, "SELECT revision::text FROM md_daily_bars ORDER BY revision"), "1 | 2")
	if before, _ := history(t, conn, aapl, ft(8)); len(before) != 0 {
		t.Fatalf("a cutoff before the first fetch must read nothing: %v", before)
	}
}

func TestFoundationDelayedRevision(t *testing.T) {
	conn := open(t)
	store(t, conn, fbatch(ft(9), "first", fbar(1, "100")))
	confirmed := fbatch(ft(12), "confirmed", fbar(1, "100"))
	eq(t, store(t, conn, confirmed).Bars, 0)

	delayed := fbar(1, "101")
	delayed.PrevClose = dec("99")
	store(t, conn, fbatch(ft(10), "delayed", delayed))
	assertHistoryBar(t, conn, ft(9).Add(30*time.Minute), "100", "")
	assertHistoryBar(t, conn, ft(10), "100", "99")
	assertHistoryBar(t, conn, ft(12), "100", "99")
}

func TestFoundationDelayedFieldBeforeNewerPrice(t *testing.T) {
	conn := open(t)
	store(t, conn, fbatch(ft(9), "first", fbar(1, "100")))
	store(t, conn, fbatch(ft(12), "newer", fbar(1, "102")))
	delayed := fbar(1, "101")
	delayed.PrevClose = dec("99")
	store(t, conn, fbatch(ft(10), "delayed", delayed))
	assertHistoryBar(t, conn, ft(10), "100", "")
	assertHistoryBar(t, conn, ft(12), "102", "99")
}

func assertHistoryBar(t *testing.T, conn *gorm.DB, cutoff time.Time, closePrice, prevClose string) {
	t.Helper()
	span := security.Span{Start: day(1), End: day(1)}
	bars, _, err := repository.LoadHistory(conn, aapl, span, cutoff)
	if err != nil || len(bars) != 1 {
		t.Fatalf("history at %v: %v, %v", cutoff, bars, err)
	}
	eq(t, bars[0].Close.String(), closePrice)
	got := ""
	if bars[0].PrevClose != nil {
		got = bars[0].PrevClose.String()
	}
	eq(t, got, prevClose)
}

func TestFoundationConfirmationCoverage(t *testing.T) {
	for _, scenario := range []string{"profile_refresh", "disjoint_span", "covered_day"} {
		t.Run(scenario, func(t *testing.T) {
			conn := open(t)
			seed := fbatch(ft(9), "first", fbar(1, "100"))
			seed.Actions, seed.ActionsComplete = []security.Action{divAction(1, "0.5", "USD")}, true
			store(t, conn, seed)

			newer := fbatch(ft(12), "newer")
			switch scenario {
			case "profile_refresh":
				newer.Span = security.Span{}
				newer.Profile.NameEN = sp("New name")
			case "disjoint_span":
				newer.Span = security.Span{Start: day(6), End: day(7)}
				newer.Bars = []security.Bar{fbar(6, "102"), fbar(7, "102")}
				newer.ActionsComplete = true
			case "covered_day":
				newer.Profile = *must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
				newer.Bars, newer.Actions, newer.ActionsComplete = seed.Bars, seed.Actions, true
			}
			store(t, conn, newer)

			// Reload the profile before processing the delayed result, as a new worker would.
			older := fbatch(ft(10), "older", fbar(1, "101"))
			older.Profile = *must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
			eq(t, len(older.Profile.InitialGaps), 0)
			cancel := seed.Actions[0]
			cancel.Active = false
			older.Actions, older.ActionsComplete = []security.Action{cancel}, true
			receipt := store(t, conn, older)
			_, actions := history(t, conn, aapl, ft(12))
			if scenario == "covered_day" {
				eq(t, receipt.Bars, 0)
				assertHistoryBar(t, conn, ft(12), "100", "")
				eq(t, len(actions), 1)
				eq(t, column(t, conn, `SELECT count(*)::text FROM md_securities, jsonb_array_elements(initial_gaps) item
					WHERE item->>'type' = 'coverage_watermark' AND item->>'kind' = 'actions'`), "1")
				// Confirming an adjacent span at the same timestamp compacts into a single watermark span per kind.
				adjacent := fbatch(ft(12), "adjacent", fbar(6, "102"))
				adjacent.Span = security.Span{Start: day(6), End: day(7)}
				adjacent.ActionsComplete = true
				store(t, conn, adjacent)
				eq(t, column(t, conn, `SELECT count(*)::text FROM md_securities, jsonb_array_elements(initial_gaps) item
					WHERE item->>'type' = 'coverage_watermark' AND item->>'kind' = 'bars'`), "1")
				eq(t, column(t, conn, `SELECT count(*)::text FROM md_securities, jsonb_array_elements(initial_gaps) item
					WHERE item->>'type' = 'coverage_watermark' AND item->>'kind' = 'actions'`), "1")
				return
			}
			assertHistoryBar(t, conn, ft(12), "101", "")
			eq(t, len(actions), 0)
		})
	}
}

func TestFoundationRollback(t *testing.T) {
	conn := open(t)
	batch := fbatch(ft(9), "r1", fbar(1, "100"))
	// the profile and the bar are written first; a dividend without a currency then breaks the table's CHECK
	batch.Actions = []security.Action{{ExDate: day(3), SplitFactor: decimal.NewFromInt(1), CashDividend: decimal.NewFromInt(1),
		RightsRatio: decimal.Zero, Active: true}}
	batch.ActionsComplete = true
	if _, err := storeErr(conn, batch); err == nil {
		t.Fatal("a dividend without a currency must be refused")
	}
	eq(t, column(t, conn, "SELECT (SELECT count(*) FROM md_securities) || '/' || (SELECT count(*) FROM md_daily_bars) || '/' || "+
		"(SELECT count(*) FROM md_corporate_actions)"), "0/0/0")
	if p, err := repository.LoadProfile(conn, aapl); err != nil || p != nil {
		t.Fatalf("profile %v, %v", p, err)
	}
}

func TestFoundationRequiresTransaction(t *testing.T) {
	conn := open(t)
	_, err := repository.StoreFoundation(conn, fbatch(ft(9), "r1", fbar(1, "100")))
	if !errors.Is(err, repository.ErrTransactionRequired) {
		t.Fatalf("err = %v", err)
	}
	eq(t, column(t, conn, "SELECT count(*)::text FROM md_securities"), "0")
}

func TestFoundationOptionalFields(t *testing.T) {
	conn := open(t)
	first := fbatch(ft(9), "r1", security.Bar{TradeDate: day(1), Open: d("100"), High: d("105"), Low: d("95"), Close: d("100"),
		PrevClose: dec("99"), Volume: 1000, Turnover: dec("100000")})
	first.Profile.NameZH = sp("苹果")
	first.Profile.LotSize = ip(1)
	store(t, conn, first)

	// a backup that knows neither the Chinese name, the previous close nor the turnover erases nothing and adds no revision
	second := fbatch(ft(10), "r2", fbar(1, "100"))
	second.Profile.NameZH, second.Profile.LotSize = nil, nil
	second.Profile.NameEN = sp("Apple Inc.")
	second.Source, second.IsBackup = security.VendorTiingo, true
	receipt := store(t, conn, second)
	if receipt.Bars != 0 {
		t.Fatalf("a degraded copy of the same bar appended a revision: %+v", receipt)
	}
	p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if p == nil || p.NameZH == nil || *p.NameZH != "苹果" || p.NameEN == nil || *p.NameEN != "Apple Inc." || p.LotSize == nil || *p.LotSize != 1 {
		t.Fatalf("profile %+v", p)
	}

	// only the source changes: the same economic values are not a new version
	third := fbatch(ft(11), "r3", security.Bar{TradeDate: day(1), Open: d("100"), High: d("105"), Low: d("95"), Close: d("100"),
		PrevClose: dec("99"), Volume: 1000, Turnover: dec("100000")})
	third.Source = security.VendorTiingo
	if receipt := store(t, conn, third); receipt.Bars != 0 {
		t.Fatalf("a new source alone appended a revision: %+v", receipt)
	}
	eq(t, column(t, conn, "SELECT count(*)::text FROM md_daily_bars"), "1")

	// a real change from a source without the optional columns keeps the known previous close and turnover
	fourth := fbatch(ft(12), "r4", fbar(1, "101"))
	if receipt := store(t, conn, fourth); receipt.Bars != 1 {
		t.Fatalf("a changed close must append: %+v", receipt)
	}
	eq(t, column(t, conn, "SELECT close::text || '/' || prev_close::text || '/' || turnover::text FROM md_daily_bars WHERE revision = 2"),
		"101.000000/99.000000/100000.0000")
	bars, _ := history(t, conn, aapl, ft(23))
	if len(bars) != 1 || bars[0].PrevClose == nil || !bars[0].PrevClose.Equal(decimal.NewFromInt(99)) ||
		bars[0].Turnover == nil || !bars[0].Turnover.Equal(decimal.NewFromInt(100000)) {
		t.Fatalf("history %+v", bars)
	}
}

func TestFoundationProfileMerge(t *testing.T) {
	conn := open(t)
	newer := fprofile(aapl, ft(12))
	newer.NameEN, newer.Source = sp("New"), security.VendorEastmoney
	store(t, conn, model.Batch{Profile: newer, Source: security.VendorEastmoney, RunID: "r1", FetchedAt: ft(12)})

	// an older response fills what is empty and overwrites nothing
	older := fprofile(aapl, ft(9))
	older.NameEN, older.NameZH, older.LotSize, older.Status = sp("Old"), sp("旧"), ip(100), "delisted"
	older.VendorSymbols = map[string]string{"tiingo": "AAPL", "yfinance": "OLD"}
	store(t, conn, model.Batch{Profile: older, Source: security.VendorYFinance, RunID: "r2", FetchedAt: ft(9)})

	p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if p == nil || *p.NameEN != "New" || p.NameZH == nil || *p.NameZH != "旧" || p.LotSize == nil || *p.LotSize != 100 {
		t.Fatalf("profile %+v", p)
	}
	eq(t, p.Status, "active")
	eq(t, p.Source, "eastmoney")
	if !p.FetchedAt.Equal(ft(12)) {
		t.Fatalf("fetched_at went back to %v", p.FetchedAt)
	}
	eq(t, p.VendorSymbols["tiingo"]+"/"+p.VendorSymbols["yfinance"], "AAPL/AAPL")
	eq(t, p.ID, aapl)
	// a status the source does not know never replaces a known one
	unknown := fprofile(aapl, ft(15))
	unknown.Status = "unknown"
	store(t, conn, model.Batch{Profile: unknown, Source: security.VendorYFinance, RunID: "r3", FetchedAt: ft(15)})
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	eq(t, p.Status, "active")
}

func TestFoundationProgress(t *testing.T) {
	conn := open(t)
	first := fbatch(ft(9), "r1", fbar(1, "100"), fbar(2, "100"))
	first.Profile.InitialStart, first.Profile.InitialEnd = dp(1), dp(10)
	// the first look asked for the days 1-5 and found 3-5 missing
	first.Gaps = []security.Gap{{Span: security.Span{Start: day(3), End: day(5)}, Kind: security.GapBars, Reason: "no_bar"}}
	receipt := store(t, conn, first)
	eq(t, receipt.Progress.InitialStatus, "partial")
	eq(t, gapText(receipt.Progress.InitialGaps),
		"actions:12-01..12-10(not_fetched) bars:12-03..12-05(no_bar) bars:12-06..12-10(not_fetched)")

	// a restart: the progress comes from the profile row, not from memory
	p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	eq(t, p.InitialStatus, "partial")
	eq(t, p.InitialStart.Format("2006-01-02")+".."+p.InitialEnd.Format("2006-01-02"), "2026-12-01..2026-12-10")
	eq(t, gapText(p.InitialGaps), gapText(receipt.Progress.InitialGaps))
	if len(p.ActionReviews) != 0 {
		t.Fatalf("reviews %v", p.ActionReviews)
	}

	// days 3-10 are asked for with the actions of those days confirmed; a later plain profile refresh changes nothing
	second := fbatch(ft(10), "r2", fbar(3, "100"), fbar(4, "100"), fbar(5, "100"), fbar(6, "100"))
	second.Span = security.Span{Start: day(3), End: day(10)}
	second.ActionsComplete = true
	second.Gaps = []security.Gap{{Span: security.Span{Start: day(7), End: day(10)}, Kind: security.GapBars, Reason: "no_bar"}}
	receipt = store(t, conn, second)
	eq(t, gapText(receipt.Progress.InitialGaps), "actions:12-01..12-02(not_fetched) bars:12-07..12-10(no_bar)")
	store(t, conn, model.Batch{Profile: fprofile(aapl, ft(11)), Source: security.VendorYFinance, RunID: "r3", FetchedAt: ft(11)})
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	eq(t, p.InitialStatus, "partial")
	eq(t, gapText(p.InitialGaps), "actions:12-01..12-02(not_fetched) bars:12-07..12-10(no_bar)")

	// a response that only repeats an old gap never un-proves what was proven
	stale := fbatch(ft(8), "r0", fbar(1, "100"))
	stale.Span = security.Span{Start: day(1), End: day(6)}
	stale.Gaps = []security.Gap{{Span: security.Span{Start: day(1), End: day(6)}, Kind: security.GapBars, Reason: "no_bar"}}
	receipt = store(t, conn, stale)
	eq(t, gapText(receipt.Progress.InitialGaps), "actions:12-01..12-02(not_fetched) bars:12-07..12-10(no_bar)")

	// everything confirmed
	third := fbatch(ft(12), "r4", fbar(7, "100"), fbar(8, "100"), fbar(9, "100"), fbar(10, "100"))
	third.Span = security.Span{Start: day(1), End: day(10)}
	third.ActionsComplete = true
	receipt = store(t, conn, third)
	eq(t, receipt.Progress.InitialStatus, "complete")
	eq(t, gapText(receipt.Progress.InitialGaps), "")
	p = must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	eq(t, p.InitialStatus, "complete")
}

// When a batch was planned against a profile with a pending calendar span and no fixed window, committing it under the
// lock may find a different pending span that a concurrent request stored in the meantime. Adopting the fixed window
// must clear only the span(s) the batch actually planned against; any other span stays pending for a later retry.
func TestFoundationConcurrentPendingAdoptsOnlyPlannedSpan(t *testing.T) {
	url, _ := dbtest.SchemaURL(t)
	connect := func() *gorm.DB {
		conn, err := db.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if sqlDB, err := conn.DB(); err == nil {
				_ = sqlDB.Close()
			}
		})
		return conn
	}
	holder, waiter := connect(), connect()
	migrate(t, holder)

	// Request A was planned against an empty profile and carries the span it planned on. Its history never returned,
	// but the profile fetch did verify E, so A commits a fixed window plus its planning-time pending span.
	planned := security.Span{Start: day(1).AddDate(-3, 0, 0), End: day(2).AddDate(-3, 0, 0)}
	a := fbatch(ft(9), "a")
	a.Span = security.Span{}
	a.Profile.InitialStart, a.Profile.InitialEnd = dp(1), dp(5)
	a.PlannedPending = []security.Gap{{Span: planned, Kind: security.GapCalendar, Reason: "no calendar"}}

	// Request B (different span, planned against the empty profile before any window was known) commits first.
	b := fbatch(ft(10), "b")
	b.Span = security.Span{}
	b.Profile.InitialGaps = []security.Gap{{Span: security.Span{Start: day(4).AddDate(-3, 0, 0), End: day(5).AddDate(-3, 0, 0)}, Kind: security.GapCalendar, Reason: "no calendar"}}

	// B reaches the lock first and holds it; A queues behind. The plan of A is already fixed at this point.
	txB := holder.Begin()
	if txB.Error != nil {
		t.Fatal(txB.Error)
	}
	var holderPID int
	if err := txB.Raw("SELECT pg_backend_pid()").Scan(&holderPID).Error; err != nil {
		_ = txB.Rollback()
		t.Fatal(err)
	}
	if _, err := repository.StoreFoundation(txB, b); err != nil {
		_ = txB.Rollback()
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var aErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, aErr = storeErr(waiter, a)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := holder.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND "+
			"wait_event_type = 'Lock' AND wait_event = 'advisory' AND ? = ANY(pg_blocking_pids(pid))", holderPID).Scan(&waiting).Error; err != nil {
			_ = txB.Rollback()
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			_ = txB.Rollback()
			wg.Wait()
			t.Fatal("A never waited for the advisory lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := txB.Commit().Error; err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if aErr != nil {
		t.Fatal(aErr)
	}

	// B's span was not the one A planned against, so it survives A's adoption of the fixed window and stays retryable;
	// the adopted window itself is still unfetched (A queried no history) and keeps its not_fetched gaps.
	p := must[*model.Profile](t)(repository.LoadProfile(holder, aapl))
	if p.InitialStart == nil || p.InitialStatus != "pending" {
		t.Fatalf("window adoption regressed the checkpoint: %+v", p.Progress)
	}
	for _, g := range p.InitialGaps {
		if g.Kind == security.GapCalendar && g.Span == b.Profile.InitialGaps[0].Span {
			return
		}
	}
	t.Fatalf("B's pending span was lost: %+v", p.Progress)
}

// Adopting the incoming fixed window clears a pending calendar gap only when it equals the span the batch planned
// against; a calendar gap over a different span in the incoming profile itself is a new independent request.
func TestFoundationMergeAdoptsOnlyPlannedPendingSpan(t *testing.T) {
	conn := open(t)
	store(t, conn, func() model.Batch {
		b := fbatch(ft(9), "seed-pending")
		b.Span = security.Span{}
		b.Profile.InitialGaps = []security.Gap{{Span: security.Span{Start: day(1).AddDate(-3, 0, 0), End: day(2).AddDate(-3, 0, 0)}, Kind: security.GapCalendar, Reason: "no calendar"}}
		return b
	}())

	// E becomes known, but the batch planned against the same pending span: adopt the window, clear the gap.
	planned := security.Span{Start: day(1).AddDate(-3, 0, 0), End: day(2).AddDate(-3, 0, 0)}
	adopt := fbatch(ft(10), "adopt")
	adopt.Span = security.Span{}
	adopt.Profile.InitialStart, adopt.Profile.InitialEnd = dp(1), dp(5)
	adopt.PlannedPending = []security.Gap{{Span: planned, Kind: security.GapCalendar, Reason: "no calendar"}}
	store(t, conn, adopt)
	p := must[*model.Profile](t)(repository.LoadProfile(conn, aapl))
	if p.InitialStart == nil || gapText(p.InitialGaps) != "actions:12-01..12-05(not_fetched) bars:12-01..12-05(not_fetched)" {
		t.Fatalf("planned pending span was not adopted: %+v", p.Progress)
	}

	// A later batch planned against the SAME pending span adopts the window and clears that span's request.
	conn2 := open(t)
	store(t, conn2, func() model.Batch {
		b := fbatch(ft(9), "seed-pending")
		b.Span = security.Span{}
		b.Profile.InitialGaps = []security.Gap{{Span: planned, Kind: security.GapCalendar, Reason: "no calendar"}}
		return b
	}())
	adopt2 := fbatch(ft(11), "adopt-same")
	adopt2.Span = security.Span{}
	adopt2.Profile.InitialStart, adopt2.Profile.InitialEnd = dp(1), dp(5)
	adopt2.PlannedPending = []security.Gap{{Span: planned, Kind: security.GapCalendar, Reason: "no calendar"}}
	store(t, conn2, adopt2)
	p2 := must[*model.Profile](t)(repository.LoadProfile(conn2, aapl))
	if p2.InitialStart == nil || gapText(p2.InitialGaps) != "actions:12-01..12-05(not_fetched) bars:12-01..12-05(not_fetched)" {
		t.Fatalf("planned pending span was not adopted: %+v", p2.Progress)
	}
}

func TestFoundationPending(t *testing.T) {
	conn := open(t)
	// the identity is known, no history was available
	b := fbatch(ft(9), "r1")
	b.Profile.InitialStart, b.Profile.InitialEnd = dp(1), dp(5)
	b.Span = security.Span{}
	receipt := store(t, conn, b)
	eq(t, receipt.Progress.InitialStatus, "pending")
	eq(t, gapText(receipt.Progress.InitialGaps), "actions:12-01..12-05(not_fetched) bars:12-01..12-05(not_fetched)")
	if receipt.Bars != 0 || receipt.Profiles != 1 {
		t.Fatalf("receipt %+v", receipt)
	}
	// the same profile again changes nothing
	if again := store(t, conn, b); again.Profiles != 0 {
		t.Fatalf("an unchanged profile was counted as written: %+v", again)
	}

	// An empty price response, even with complete action coverage, is not proof of price coverage.
	empty := fbatch(ft(10), "r2")
	empty.ActionsComplete = true
	receipt = store(t, conn, empty)
	eq(t, receipt.Progress.InitialStatus, "pending")
	eq(t, gapText(receipt.Progress.InitialGaps), "bars:12-01..12-05(not_fetched)")
}

func TestConcurrentFirstFill(t *testing.T) {
	url, _ := dbtest.SchemaURL(t)
	connect := func() *gorm.DB {
		conn, err := db.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if sqlDB, err := conn.DB(); err == nil {
				_ = sqlDB.Close()
			}
		})
		return conn
	}
	first, second := connect(), connect()
	migrate(t, first)

	// the newer response (13:00) is the one that reaches the security first and holds its lock
	newer := fbatch(ft(13), "new", fbar(1, "101"), fbar(3, "100"), fbar(4, "100"), fbar(5, "100"))
	newer.Profile.NameEN = sp("Apple Inc.")
	newer.Profile.InitialStart, newer.Profile.InitialEnd = dp(1), dp(5)
	newer.ActionsComplete = true
	newer.Gaps = []security.Gap{{Span: security.Span{Start: day(2), End: day(2)}, Kind: security.GapBars, Reason: "no_bar"}}
	// the older response (09:00) saw a day 2 that the newer one lacks, and missed the rest
	older := fbatch(ft(9), "old", fbar(1, "100"), fbar(2, "100"))
	older.Profile.NameEN = sp("Apple")
	older.Profile.InitialStart, older.Profile.InitialEnd = dp(1), dp(5)
	older.Gaps = []security.Gap{{Span: security.Span{Start: day(3), End: day(5)}, Kind: security.GapBars, Reason: "no_bar"}}

	txNew := first.Begin()
	if txNew.Error != nil {
		t.Fatal(txNew.Error)
	}
	var holderPID int
	if err := txNew.Raw("SELECT pg_backend_pid()").Scan(&holderPID).Error; err != nil {
		_ = txNew.Rollback()
		t.Fatal(err)
	}
	if _, err := repository.StoreFoundation(txNew, newer); err != nil {
		_ = txNew.Rollback()
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var oldErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, oldErr = storeErr(second, older)
	}()
	// wait until the older response is queued behind txNew's advisory lock, then let the newer one commit first
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := first.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND "+
			"wait_event_type = 'Lock' AND wait_event = 'advisory' AND ? = ANY(pg_blocking_pids(pid))", holderPID).Scan(&waiting).Error; err != nil {
			_ = txNew.Rollback()
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			_ = txNew.Rollback()
			wg.Wait()
			t.Fatal("the older response never waited for the advisory lock")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := txNew.Commit().Error; err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if oldErr != nil {
		t.Fatal(oldErr)
	}

	// one version per date, the newer close wins, the older response only filled day 2
	eq(t, column(t, first, "SELECT trade_date::text || ':' || close::text || ':r' || revision::text FROM md_daily_bars "+
		"ORDER BY trade_date, revision"),
		"2026-12-01:101.000000:r1 | 2026-12-02:100.000000:r1 | 2026-12-03:100.000000:r1 | 2026-12-04:100.000000:r1 | 2026-12-05:100.000000:r1")
	p := must[*model.Profile](t)(repository.LoadProfile(first, aapl))
	eq(t, *p.NameEN, "Apple Inc.")
	if !p.FetchedAt.Equal(ft(13)) {
		t.Fatalf("fetched_at %v", p.FetchedAt)
	}
	// The two responses together covered the window.
	eq(t, p.InitialStatus, "complete")
	eq(t, gapText(p.InitialGaps), "")
}

func TestFoundationMigration(t *testing.T) {
	conn, schema := dbtest.Schema(t)
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	migDir := filepath.Join(root, "backend", "migrations")

	// Apply 001..041 into a clean schema first to simulate upgrading an existing database.
	dir041 := t.TempDir()
	entries, err := os.ReadDir(migDir)
	if err != nil {
		t.Fatal(err)
	}
	var name042 string
	var sql042 []byte
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(migDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(name, "042_") {
			name042 = name
			sql042 = raw
			continue
		}
		if name > "042_" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir041, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if len(sql042) == 0 {
		t.Fatal("missing 042 migration sql file")
	}
	if _, err := db.Migrate(conn, dir041, false); err != nil {
		t.Fatal(err)
	}

	scopeChecks := column(t, conn, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conrelid = 'data_fetch_runs'::regclass AND contype = 'c' AND pg_get_constraintdef(oid) LIKE '%scope%'
		ORDER BY conname`)
	t.Logf("041 scope checks: %s", scopeChecks)

	// Seed pre-042 rows and snapshot price_bars indexes before upgrading.
	if err := conn.Exec(`INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, split_factor, source, revision, fetched_at)
		VALUES ('AAPL', '2026-12-01', 100, 105, 95, 102, 1000, 102, 1, 'yfinance', 1, '2026-12-01T21:00:00Z')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(`INSERT INTO data_fetch_runs (family, job, trigger, run_id, scope, ticker, session, status, target_count, ok_count, started_at, finished_at)
		VALUES ('bars', 'daily', 'scheduled', 'pre-042', 'family', NULL, '2026-12-01', 'success', 1, 1, '2026-12-01T21:00:00Z', '2026-12-01T21:01:00Z')`).Error; err != nil {
		t.Fatal(err)
	}
	indexesBefore := column(t, conn, fmt.Sprintf(
		"SELECT indexname || '=' || indexdef FROM pg_indexes WHERE schemaname = '%s' AND tablename = 'price_bars' ORDER BY indexname",
		schema))

	if err := conn.Exec(`ALTER TABLE price_bars ADD CONSTRAINT custom_source CHECK (length(source)>0);
 ALTER TABLE data_fetch_runs ADD CONSTRAINT custom_family CHECK (length(family)>0);
 ALTER TABLE data_fetch_runs ADD CONSTRAINT custom_family_job CHECK (family <> 'x' OR job <> 'x')`).Error; err != nil {
		t.Fatal(err)
	}
	// Apply 042 through db.Migrate, then run 042 SQL directly a second time to verify idempotency.
	if err := os.WriteFile(filepath.Join(dir041, name042), sql042, 0o600); err != nil {
		t.Fatal(err)
	}
	applied, err := db.Migrate(conn, dir041, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0] != "042_multi_market_foundation.sql" {
		t.Fatalf("applied = %v, want [042_multi_market_foundation.sql]", applied)
	}
	if err := conn.Exec(string(sql042)).Error; err != nil {
		t.Fatalf("re-running 042 directly failed: %v", err)
	}

	// Also exercise the legacy scope enumeration under a different constraint name.
	if err := conn.Exec(`ALTER TABLE data_fetch_runs ADD CONSTRAINT old_scope_values CHECK (scope IN ('family', 'ticker'))`).Error; err != nil {
		t.Fatal(err)
	}
	if err := conn.Exec(string(sql042)).Error; err != nil {
		t.Fatalf("upgrading legacy scope enumeration: %v", err)
	}
	if err := conn.Exec(string(sql042)).Error; err != nil {
		t.Fatalf("re-running 042 with expanded scope enumeration: %v", err)
	}

	// Existing rows and price_bars indexes must remain untouched.
	eq(t, column(t, conn, "SELECT ticker || ':' || close::text || ':' || source FROM price_bars"), "AAPL:102.000000:yfinance")
	var kept int
	if err := conn.Raw(`SELECT count(*) FROM pg_constraint WHERE conrelid IN ('price_bars'::regclass,'data_fetch_runs'::regclass) AND conname IN ('custom_family','custom_source','custom_family_job')`).Row().Scan(&kept); err != nil || kept != 3 {
		t.Fatalf("042 kept %d extra checks: %v", kept, err)
	}
	eq(t, column(t, conn, "SELECT family || ':' || run_id FROM data_fetch_runs"), "bars:pre-042")
	indexesAfter := column(t, conn, fmt.Sprintf(
		"SELECT indexname || '=' || indexdef FROM pg_indexes WHERE schemaname = '%s' AND tablename = 'price_bars' ORDER BY indexname",
		schema))
	eq(t, indexesAfter, indexesBefore)

	// New tables exist and hold no seed rows.
	eq(t, column(t, conn, "SELECT (SELECT count(*) FROM md_securities) || '/' || (SELECT count(*) FROM md_daily_bars) || '/' || (SELECT count(*) FROM md_corporate_actions)"),
		"0/0/0")

	// No market-split schemas (us/cn/hk) were created.
	eq(t, column(t, conn, "SELECT count(*)::text FROM pg_namespace WHERE nspname IN ('us', 'cn', 'hk')"), "0")

	// Asset type 'etf' is refused; only 'stock' and 'index' are permitted.
	if err := conn.Exec(`INSERT INTO md_securities (security_id, market, asset_type, code, exchange, currency, source, fetched_at)
		VALUES ('US:etf:SPY', 'US', 'etf', 'SPY', 'US', 'USD', 'yfinance', '2026-12-01T00:00:00Z')`).Error; err == nil {
		t.Fatal("etf asset_type must be refused by md_securities CHECK")
	}

	// price_bars accepts tiingo while keeping yfinance/stooq and rejecting unknown sources.
	if err := conn.Exec(`INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, split_factor, source, revision, fetched_at)
		VALUES ('AAPL', '2026-12-02', 100, 105, 95, 103, 1000, 103, 1, 'tiingo', 1, '2026-12-02T21:00:00Z')`).Error; err != nil {
		t.Fatalf("price_bars must accept tiingo: %v", err)
	}
	if err := conn.Exec(`INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, split_factor, source, revision, fetched_at)
		VALUES ('AAPL', '2026-12-03', 100, 105, 95, 104, 1000, 104, 1, 'eastmoney', 1, '2026-12-03T21:00:00Z')`).Error; err == nil {
		t.Fatal("price_bars must reject non-US sources like eastmoney")
	}

	// data_fetch_runs accepts new md_* families and daily/screen_new_members scopes while keeping ticker linkage CHECK.
	for _, fam := range []string{"md_securities", "md_index_bars", "md_daily_bars"} {
		if err := conn.Exec(`INSERT INTO data_fetch_runs (family, job, trigger, run_id, scope, ticker, session, status, target_count, ok_count, started_at, finished_at)
			VALUES (?, 'foundation', 'manual_family', 'r1', 'family', NULL, '2026-12-02', 'success', 1, 1, '2026-12-02T21:00:00Z', '2026-12-02T21:01:00Z')`, fam).Error; err != nil {
			t.Fatalf("data_fetch_runs must accept family %s: %v", fam, err)
		}
	}
	for _, scope := range []string{"daily", "screen_new_members"} {
		if err := conn.Exec(`INSERT INTO data_fetch_runs (family, job, trigger, run_id, scope, ticker, session, status, target_count, ok_count, started_at, finished_at)
			VALUES ('bars', 'daily', 'scheduled', 'r2', ?, NULL, '2026-12-02', 'success', 1, 1, '2026-12-02T21:00:00Z', '2026-12-02T21:01:00Z')`, scope).Error; err != nil {
			t.Fatalf("data_fetch_runs must accept scope %s: %v", scope, err)
		}
	}
	if err := conn.Exec(`INSERT INTO data_fetch_runs (family, job, trigger, run_id, scope, ticker, session, status, target_count, ok_count, started_at, finished_at)
		VALUES ('bars', 'daily', 'scheduled', 'r3', 'ticker', NULL, '2026-12-02', 'success', 1, 1, '2026-12-02T21:00:00Z', '2026-12-02T21:01:00Z')`).Error; err == nil {
		t.Fatal("data_fetch_runs must still enforce (scope = 'ticker') = (ticker IS NOT NULL)")
	}
}

func TestAutomaticRetractionDropsObservationImmediately(t *testing.T) {
	conn := dbtest.Migrated(t)
	b := fbatch(ft(1), "seen")
	b.ActionsComplete = true
	b.Actions = []security.Action{{ExDate: day(2), Active: true, SplitFactor: *dec("2")}, {ExDate: day(3), Active: true, SplitFactor: *dec("3")}}
	store(t, conn, b)
	b.Actions = b.Actions[1:]
	for i := 2; i <= 3; i++ {
		b.RunID = fmt.Sprint(i)
		b.FetchedAt = ft(i)
		store(t, conn, b)
	}
	p, err := repository.LoadProfile(conn, aapl)
	if err != nil || len(p.ActionObservations) != 0 {
		t.Fatalf("stale observation: %+v %v", p.ActionObservations, err)
	}
	if r := store(t, conn, b); r.Profiles != 0 || r.Actions != 0 {
		t.Fatal(r)
	}
}
