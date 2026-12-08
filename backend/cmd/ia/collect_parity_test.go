package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collectparity"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// fakeSide writes what a collection of one stock (and the benchmark) would leave.
func fakeSide(t *testing.T, close string, status string) collectOnce {
	return func(_ context.Context, plan parityPlan, side paritySide) (collectparity.Side, error) {
		conn, err := db.Open(side.url)
		if err != nil {
			t.Fatal(err)
		}
		defer closeConn(conn)
		var watched []string
		if err := conn.Raw("SELECT ticker FROM watchlist_items ORDER BY ticker").Scan(&watched).Error; err != nil ||
			!slices.Equal(watched, plan.tickers) {
			t.Fatalf("watchlist %v %v", watched, err)
		}
		exec := func(statement string, args ...any) {
			if err := conn.Exec(statement, args...).Error; err != nil {
				t.Fatal(err)
			}
		}
		for _, ticker := range plan.barTickers {
			exec("INSERT INTO price_bars (ticker, price_date, open, high, low, close, volume, adj_close, revision, "+
				"fetched_at) VALUES (?, '2026-12-04', 1, 2, 1, ?, 10, 1.5, 1, now())", ticker, close)
		}
		for _, ticker := range plan.tickers {
			exec("INSERT INTO earnings_dates (ticker, earnings_date, status, fetched_at) "+
				"VALUES (?, '2027-01-29', 'known', now())", ticker)
		}
		for _, family := range plan.families {
			exec("INSERT INTO data_fetch_runs (family, job, trigger, run_id, scope, session, status, target_count, "+
				"ok_count, failures, detail, started_at, finished_at) VALUES (?, 'v3', 'manual_batch', ?, 'daily', "+
				"'2026-12-04', ?, 1, 1, '[]', '{}', now(), now())", family, "v3-"+side.name, status)
		}
		date := "2027-01-29"
		return collectparity.Side{UniverseFile: collectparity.Universe{Name: "nasdaq100", AsOf: "2026-11-01",
			Source: "s", Tickers: []string{"KO"}},
			Nasdaq: map[string]collectparity.Nasdaq{"KO": {Date: &date}}}, nil
	}
}

func parityTestPlan(t *testing.T) parityPlan {
	t.Helper()
	session := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	return parityPlan{
		server: testServer(t), session: session, now: session.Add(30 * time.Hour), tickers: []string{"KO"},
		barTickers: []string{"SPY", "KO"}, families: []string{"universe", "bars", "earnings"},
		offline: map[string]string{"sec_filings": "没有 SEC_USER_AGENT"}, out: t.TempDir(),
	}
}

func noParityLeftovers(t *testing.T, server disposableServer) {
	t.Helper()
	for _, name := range []string{server.Own("cmp_py"), server.Own("cmp_go")} {
		if databaseExists(t, server, name) {
			t.Errorf("%s left behind", name)
		}
	}
}

func TestCollectParityComparesTheTwoSidesAndCleansUp(t *testing.T) {
	plan := parityTestPlan(t)
	result, err := runParity(context.Background(), plan, fakeSide(t, "1.5", "success"), fakeSide(t, "1.5", "success"))
	if err != nil || result.differences != 0 {
		t.Fatalf("%+v %v", result, err)
	}
	report, err := os.ReadFile(result.report)
	if err != nil || !strings.HasPrefix(result.report, plan.out+string(filepath.Separator)) {
		t.Fatalf("%s %v", result.report, err)
	}
	for _, want := range []string{"# 采集对照 2026-12-04", "差异合计：0", "## 日线", "| KO | 1 | 1 | 0 |", "## 资讯",
		"## 财报日（Nasdaq 备源）", "## SEC filing 列表", "只做了离线验证", "没有 SEC_USER_AGENT", "5e-6",
		"## 运行记录"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("report lacks %q", want)
		}
	}
	noParityLeftovers(t, plan.server)

	result, err = runParity(context.Background(), plan, fakeSide(t, "1.5", "success"), fakeSide(t, "1.6", "success"))
	if err != nil || result.differences != 2 { // one close per stock
		t.Fatalf("%+v %v", result, err)
	}
	report, _ = os.ReadFile(result.report)
	if !strings.Contains(string(report), "price_bars KO 2026-12-04 1：close Python 1.500000，Go 1.600000") {
		t.Errorf("%s", report)
	}
	noParityLeftovers(t, plan.server)
}

// Two sides that both failed are not "no differences".
func TestCollectParityDoesNotPassWhatWasNotFetched(t *testing.T) {
	plan := parityTestPlan(t)
	nothing := func(ctx context.Context, plan parityPlan, side paritySide) (collectparity.Side, error) {
		empty := plan
		empty.barTickers = nil
		out, err := fakeSide(t, "1.5", "failed")(ctx, empty, side)
		reason := "network"
		out.Nasdaq["KO"] = collectparity.Nasdaq{Error: &reason}
		return out, err
	}
	result, err := runParity(context.Background(), plan, nothing, nothing)
	if err != nil {
		t.Fatal(err)
	}
	report, _ := os.ReadFile(result.report)
	for _, want := range []string{"SPY：两边都没有取到日线", "KO：两边的 Nasdaq 请求都失败", "bars：Python 的采集状态是 failed"} {
		if !strings.Contains(string(report), want) {
			t.Errorf("report lacks %q in %s", want, report)
		}
	}
	if result.differences == 0 {
		t.Error("passed")
	}
}

func TestCollectParityCleansUpAfterAFailure(t *testing.T) {
	plan := parityTestPlan(t)
	broken := func(context.Context, parityPlan, paritySide) (collectparity.Side, error) {
		return collectparity.Side{}, errors.New("boom")
	}
	if _, err := runParity(context.Background(), plan, broken, fakeSide(t, "1", "success")); err == nil ||
		!strings.Contains(fmt.Sprint(err), "boom") {
		t.Fatalf("%v", err)
	}
	noParityLeftovers(t, plan.server)
}

func TestCollectParityRefusesOtherDatabasesAndOpenSessions(t *testing.T) {
	for _, args := range [][]string{
		{"--server", "postgresql://real@127.0.0.1:5432/investment_assistant"},
		{"--session", "2026-12-05"}, // a Saturday
		{"--session", "2099-01-02"},
	} {
		code, _, errOut := ia(t, append([]string{"collect-parity", "--out", t.TempDir()}, args...)...)
		if code != 2 || errOut == "" {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
}
