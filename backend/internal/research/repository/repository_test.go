package repository_test

// The SQL against a disposable schema: the rules of facts/repo.py, checkup_repo.py, plan_repo.py, backtest_repo.py
// and the data/repo.py reads.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

func schema(t *testing.T) *gorm.DB {
	t.Helper()
	conn, _ := dbtest.Schema(t)
	cfg, err := config.Load("")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(conn, cfg.MigrationsDir, true); err != nil {
		t.Fatal(err)
	}
	return conn
}

func exec(t *testing.T, conn *gorm.DB, sql string, args ...any) {
	t.Helper()
	if err := conn.Exec(sql, args...).Error; err != nil {
		t.Fatal(err)
	}
}

func check[T any](t *testing.T) func(T, error) T {
	return func(value T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
}

func day(text string) time.Time {
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return d
}

func dec(text string) decimal.Decimal { return decimal.RequireFromString(text) }

func ptr[T any](v T) *T { return &v }

var now = time.Date(2026, 12, 5, 1, 0, 0, 0, time.UTC)

// dbText is the database's own text of one value, to see that a decimal's scale survives (as psycopg keeps it).
func dbText(t *testing.T, conn *gorm.DB, sql string) string {
	t.Helper()
	var out string
	if err := conn.Raw(sql).Row().Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMigrationRecordedAndWatchlist(t *testing.T) {
	conn := schema(t)
	if !check[bool](t)(repository.MigrationRecorded(conn, "040_v3_5_watch_checkup.sql")) ||
		check[bool](t)(repository.MigrationRecorded(conn, "999.sql")) {
		t.Error("ledger")
	}
	exec(t, conn, "INSERT INTO watchlist_items (ticker, status, thesis, tags) VALUES "+
		"('NVDA', 'active', 'x', '{ai,chips}'), ('AMD', 'archived', '', '{}'), ('KO', 'paused', NULL, '{}')")
	items := check[[]model.WatchlistItem](t)(repository.Watchlist(conn))
	if len(items) != 2 || items[0].Ticker != "KO" || items[1].Ticker != "NVDA" ||
		!slices.Equal(items[1].Tags, []string{"ai", "chips"}) || items[0].Thesis != nil || *items[1].Thesis != "x" {
		t.Errorf("%+v", items)
	}
}

func TestRuns(t *testing.T) {
	conn := schema(t)
	row := model.Run{RunID: "v3-a", Session: day("2026-12-03"), Trigger: "manual_batch", Status: "ok", DraftMD: "d",
		StartedAt: now, FinishedAt: now}
	saved := check[model.Run](t)(repository.InsertRun(conn, row, repository.RunBodies{
		Market:   map[string]any{"b": dec("1.50"), "a": indicators.Date(day("2026-12-03"))},
		Factors:  map[string]any{},
		Coverage: nil, Holdings: nil, Dropped: nil}))
	// jsonb: decimals normalised to text, dates as text, nil objects and lists as {} and []
	got := string(saved.Market) + string(saved.Coverage) + string(saved.Holdings) + string(saved.Dropped)
	if want := `{"a": "2026-12-03", "b": "1.5"}{}[][]`; got != want || saved.ID == 0 {
		t.Errorf("got %s", got)
	}
	failed := row
	failed.RunID, failed.Session, failed.Status, failed.Error = "v3-b", day("2026-12-04"), "error", ptr("boom")
	check[model.Run](t)(repository.InsertRun(conn, failed, repository.RunBodies{}))
	latest := check[*model.Run](t)(repository.LatestRun(conn, nil))
	of := check[*model.Run](t)(repository.LatestRun(conn, ptr(day("2026-12-03"))))
	previous := check[*model.Run](t)(repository.PreviousOKRun(conn, day("2026-12-04")))
	if latest.RunID != "v3-b" || *latest.Error != "boom" || of.RunID != "v3-a" || previous.RunID != "v3-a" ||
		check[*model.Run](t)(repository.PreviousOKRun(conn, day("2026-12-03"))) != nil {
		t.Errorf("latest %+v of %+v", latest, of)
	}
}

func TestCheckupsAndSignals(t *testing.T) {
	conn := schema(t)
	check[model.Run](t)(repository.InsertRun(conn, model.Run{RunID: "v3-a", Session: day("2026-12-04"),
		Trigger: "manual_batch", Status: "ok", StartedAt: now, FinishedAt: now}, repository.RunBodies{}))
	rows := []repository.NewCheckup{
		{Ticker: "NVDA", Role: "watch", Status: "ok", Trend: "up", Body: map[string]any{"session": "2026-12-04", "n": 1}},
		{Ticker: "AMD", Role: "watch", Status: "no_bar", Trend: "insufficient", Body: map[string]any{"session": "2026-12-04"}},
	}
	if n := check[int](t)(repository.InsertCheckups(conn, "v3-a", rows)); n != 2 {
		t.Errorf("added %d", n)
	}
	rows[0].Role = "holding"
	if n := check[int](t)(repository.InsertCheckups(conn, "v3-a", rows)); n != 0 {
		t.Errorf("rerun added %d", n)
	}
	stored := check[[]model.Checkup](t)(repository.Checkups(conn, "v3-a"))
	if len(stored) != 2 || stored[0].Ticker != "AMD" || stored[0].Trend != "insufficient" || stored[1].Role != "watch" ||
		stored[1].Session != day("2026-12-04") {
		t.Errorf("%+v", stored)
	}
	signals := []model.Signal{
		{Ticker: "NVDA", Session: day("2026-12-04"), Kind: "pullback_end", Close: dec("10.50"), Stop: ptr(dec("9.00"))},
		{Ticker: "NVDA", Session: day("2026-12-04"), Kind: "trend_break", Close: dec("10.5")},
		{Ticker: "AMD", Session: day("2026-12-01"), Kind: "range_breakout", Close: dec("7"), Outcome: ptr("earnings"),
			OutcomeReason: ptr("财报")},
	}
	got := check[[]model.Signal](t)(repository.InsertSignals(conn, signals))
	signals[0].Close = dec("99")
	again := check[[]model.Signal](t)(repository.InsertSignals(conn, signals[:1]))
	if len(got) != 3 || got[0].Ticker != "AMD" || len(again) != 2 || !again[0].Close.Equal(dec("10.5")) {
		t.Errorf("%+v %+v", got, again)
	}
	if got := dbText(t, conn, "SELECT concat_ws(' ', close, stop) FROM v3_signals WHERE kind = 'pullback_end'"); got != "10.50 9.00" {
		t.Errorf("scale: %s", got)
	}
	pending := check[[]model.Signal](t)(repository.PendingReturns(conn))
	if len(pending) != 3 || pending[0].Ticker != "AMD" {
		t.Errorf("pending %+v", pending)
	}
	if err := repository.SetReturn(conn, pending[0].ID, 5, dec("0.0100")); err != nil {
		t.Fatal(err)
	}
	if err := repository.SetReturn(conn, pending[0].ID, 5, dec("0.5")); err != nil {
		t.Fatal(err)
	}
	if err := repository.SetReturn(conn, pending[0].ID, 7, dec("1")); err == nil {
		t.Error("horizon 7 accepted")
	}
	if got := dbText(t, conn, "SELECT concat_ws(' ', ret5, close) FROM v3_signals WHERE ticker = 'AMD'"); got != "0.0100 7" {
		t.Errorf("scale: %s", got)
	}
	on := check[[]model.Signal](t)(repository.SignalsOn(conn, day("2026-12-01")))
	if len(on) != 1 || on[0].Ret5 == nil || !on[0].Ret5.Equal(dec("0.01")) || *on[0].OutcomeReason != "财报" {
		t.Errorf("on %+v", on)
	}
	stats := check[[]model.SignalStat](t)(repository.SignalStats(conn))
	if len(stats) != 9 || stats[0].Kind != "pullback_end" || stats[0].Horizon != 5 || stats[0].N != 0 || stats[0].Mean != nil ||
		stats[3].Kind != "range_breakout" || stats[3].Wins != 1 || !stats[3].Mean.Equal(dec("0.01")) {
		t.Errorf("stats %+v", stats)
	}
}

func insertPlan(t *testing.T, conn *gorm.DB, ticker, status string) int64 {
	t.Helper()
	var id int64
	err := conn.Raw("INSERT INTO v3_plans (session, ticker, status, kind, origin, entry_type, entry_low, entry_high, "+
		"target1, stop, atr, levels_source, max_hold_sessions, valid_from, valid_until, shares, thesis, invalidation, "+
		"agent_session, signal_kinds) VALUES ('2026-12-01', ?, ?, 'planned', 'chat', 'limit', 10, 11, 12, 9.5, 0.5, 'host', "+
		"20, '2026-12-02', '2026-12-08', 100, 't', 'i', 's', '[\"pullback_end\"]') RETURNING id", ticker, status).Scan(&id).Error
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPlansAndEvents(t *testing.T) {
	conn := schema(t)
	first := insertPlan(t, conn, "NVDA", "pending")
	second := insertPlan(t, conn, "AMD", "open")
	insertPlan(t, conn, "KO", "expired")
	plans := check[[]model.Plan](t)(repository.PlansByStatus(conn, repository.ActiveStatuses, 0))
	if len(plans) != 2 || plans[0].ID != second || plans[1].ID != first || plans[1].Stop == nil ||
		!plans[1].Stop.Equal(dec("9.5")) || *plans[1].Shares != 100 || string(plans[1].SignalKinds) != `["pullback_end"]` ||
		plans[1].TargetSources != nil || plans[1].ValidFrom != day("2026-12-02") {
		t.Errorf("%+v", plans)
	}
	if limited := check[[]model.Plan](t)(repository.PlansByStatus(conn, repository.ActiveStatuses, 1)); len(limited) != 1 {
		t.Errorf("limit: %d", len(limited))
	}
	if got := check[*model.Plan](t)(repository.ActivePlan(conn, "AMD")); got.ID != second {
		t.Errorf("active: %+v", got)
	}
	if check[*model.Plan](t)(repository.ActivePlan(conn, "KO")) != nil || check[*model.Plan](t)(repository.Plan(conn, 999)) != nil {
		t.Error("a missing plan is not nil")
	}
	updated := check[model.Plan](t)(repository.UpdatePlan(conn, first, map[string]any{
		"stop": dec("9.75"), "trailing": true, "signal_kinds": nil, "outcome": nil, "sizing": map[string]any{"r": dec("1.00")},
		"reviewed_through": day("2026-12-04"), "end_reason": nil, "target2": dec("12.50"), "target3": ptr(dec("14.00")),
	}))
	if got := dbText(t, conn, fmt.Sprintf("SELECT concat_ws(' ', target2, target3) FROM v3_plans WHERE id = %d", first)); got != "12.50 14.00" {
		t.Errorf("scale: %s", got)
	}
	if !updated.Stop.Equal(dec("9.75")) || !updated.Trailing || updated.SignalKinds != nil || string(updated.Outcome) != "{}" ||
		string(updated.Sizing) != `{"r": "1"}` || *updated.ReviewedThrough != day("2026-12-04") ||
		!updated.UpdatedAt.After(updated.CreatedAt) {
		t.Errorf("%+v", updated)
	}
	if _, err := repository.UpdatePlan(conn, first, map[string]any{"ticker": "X"}); err == nil ||
		!strings.Contains(err.Error(), "ticker") {
		t.Errorf("unknown column: %v", err)
	}
	event := model.NewPlanEvent{PlanID: first, Session: day("2026-12-04"), Event: "stop_set", Reason: "r",
		Before: nil, After: map[string]any{"stop": dec("9.750000")}, Source: "host"}
	saved := check[*model.PlanEvent](t)(repository.InsertEvent(conn, event))
	if saved == nil || string(saved.Before) != "{}" || string(saved.After) != `{"stop": "9.75"}` {
		t.Errorf("%+v", saved)
	}
	if again := check[*model.PlanEvent](t)(repository.InsertEvent(conn, event)); again != nil {
		t.Errorf("duplicate: %+v", again)
	}
	if got := check[[]model.PlanEvent](t)(repository.Events(conn, first)); len(got) != 1 {
		t.Errorf("events %+v", got)
	}
	if got := check[[]model.PlanEvent](t)(repository.EventsOn(conn, day("2026-12-04"))); len(got) != 1 {
		t.Errorf("events on %+v", got)
	}
	exec(t, conn, "INSERT INTO v3_holding_reviews (plan_id, session, verdict, reasons, agent_session) "+
		"VALUES (?, '2026-12-04', 'holds', '好', 's')", second)
	reviews := check[map[int64]model.HoldingReview](t)(repository.HoldingReviews(conn, day("2026-12-04")))
	if reviews[second].Verdict != "holds" || reviews[second].Reasons != "好" {
		t.Errorf("reviews %+v", reviews)
	}
}

func TestAccountReads(t *testing.T) {
	conn := schema(t)
	exec(t, conn, "INSERT INTO v3_trades (request_id, ticker, side, quantity, price, fee, executed_at, note) VALUES "+
		"('b', 'NVDA', 'sell', 1, 12, 0, '2026-12-03T15:00Z', ''), ('a', 'NVDA', 'buy', 2, 10, 1, '2026-12-01T15:00Z', 'n')")
	exec(t, conn, "INSERT INTO v3_voids (request_id, kind, target_id) SELECT 'v', 'trade', id FROM v3_trades WHERE request_id = 'b'")
	trades := check[[]model.Trade](t)(repository.Trades(conn, ""))
	if got := check[[]model.Trade](t)(repository.Trades(conn, "AMD")); len(got) != 0 {
		t.Errorf("another ticker: %+v", got)
	}
	if len(trades) != 2 || trades[0].Side != "buy" || trades[0].Note != "n" || trades[0].VoidedAt != nil ||
		trades[1].VoidedAt == nil || indicators.Text(trades[0].Quantity) != "2.000000" {
		t.Errorf("%+v", trades)
	}
	exec(t, conn, "INSERT INTO v3_cash_flows (request_id, kind, amount, effective_at) VALUES "+
		"('c', 'opening', 1000, '2026-11-01T00:00Z')")
	flows := check[[]model.CashFlow](t)(repository.CashFlows(conn))
	if len(flows) != 1 || flows[0].Kind != "opening" || indicators.Text(flows[0].Amount) != "1000.00" || flows[0].VoidedAt != nil {
		t.Errorf("%+v", flows)
	}
	if check[*model.Equity](t)(repository.LatestEquity(conn)) != nil {
		t.Error("equity out of nothing")
	}
	exec(t, conn, "INSERT INTO v3_equity (request_id, as_of, equity) VALUES ('e1', '2026-12-01T00:00Z', 10), "+
		"('e2', '2026-12-02T00:00Z', 20), ('e3', '2026-11-01T00:00Z', 30)")
	if got := check[*model.Equity](t)(repository.LatestEquity(conn)); !got.Equity.Equal(dec("20")) {
		t.Errorf("equity %+v", got)
	}
	exec(t, conn, `INSERT INTO v3_briefs (session, status, agenda) VALUES ('2026-12-04', 'draft', '{"a": 1}')`)
	brief := check[*model.Brief](t)(repository.Brief(conn, day("2026-12-04")))
	if brief.Status != "draft" || string(brief.Agenda) != `{"a": 1}` || check[*model.Brief](t)(repository.Brief(conn, day("2026-12-03"))) != nil {
		t.Errorf("brief %+v", brief)
	}
}

func TestMarketReads(t *testing.T) {
	conn := schema(t)
	bar := "INSERT INTO price_bars (ticker, price_date, revision, open, high, low, close, adj_close, volume, split_factor, fetched_at) " +
		"VALUES ('NVDA', ?, ?, ?, ?, ?, ?, ?, 100, ?, ?)"
	exec(t, conn, bar, "2026-12-01", 1, 10, 11, 9, 10, 10, 1, "2026-12-01T23:00Z")
	exec(t, conn, bar, "2026-12-02", 1, 5, 6, 4, 5, 5, 2, "2026-12-02T23:00Z")
	exec(t, conn, bar, "2026-12-02", 2, 5, 6, 4, 5.25, 5.25, 2, "2026-12-03T23:00Z")
	exec(t, conn, bar, "2026-12-03", 1, 5, 6, 4, 5, 5, 1, "2026-12-09T23:00Z") // fetched after the cutoff
	bars := check[[]indicators.Bar](t)(repository.Bars(conn, "nvda", day("2026-12-04"), now, 260))
	// floats, as data.repo.read_bars hands them out
	if len(bars) != 2 || bars[0].Date != day("2026-12-01") || indicators.Text(bars[0].Close) != "10.0" ||
		indicators.Text(bars[1].Close) != "5.25" || indicators.Text(bars[1].SplitFactor) != "2.0" || bars[1].ID == 0 {
		t.Errorf("%+v", bars)
	}
	if got := check[[]indicators.Bar](t)(repository.Bars(conn, "NVDA", day("2026-12-04"), now, 1)); len(got) != 1 || got[0].Date != day("2026-12-02") {
		t.Errorf("limit: %+v", got)
	}
	splits := check[[]repository.Split](t)(repository.Splits(conn, "NVDA", now))
	if len(splits) != 1 || splits[0].Day != day("2026-12-02") || indicators.Text(splits[0].Factor) != "2.000000" {
		t.Errorf("splits %+v", splits)
	}
	// the cutoff is also the New York date: 01:00 UTC on the 2nd is still the 1st there
	if got := check[[]repository.Split](t)(repository.Splits(conn, "NVDA", time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC))); len(got) != 0 {
		t.Errorf("splits before the day: %+v", got)
	}
	exec(t, conn, `INSERT INTO sector_classifications (ticker, sic, sic_description, "group", source, fetched_at) VALUES `+
		`('NVDA', '1', 'a', 'old', 'sec', '2026-11-01T00:00Z'), ('NVDA', '3674', 'Semis', '半导体', 'sec', '2026-12-01T00:00Z')`)
	sectors := check[map[string]model.Sector](t)(repository.Sectors(conn, []string{"nvda", "AMD"}, now))
	if len(sectors) != 1 || *sectors["NVDA"].Group != "半导体" {
		t.Errorf("sectors %+v", sectors)
	}
	exec(t, conn, "INSERT INTO macro_observations (series_id, obs_date, value, fetched_at) VALUES "+
		"('T10Y2Y', '2026-12-01', 0.1, '2026-12-01T00:00Z'), ('T10Y2Y', '2026-12-01', 0.2, '2026-12-02T00:00Z'), "+
		"('T10Y2Y', '2026-12-03', 0.3, '2026-12-03T00:00Z')")
	macro := check[[]model.Macro](t)(repository.Macro(conn, "T10Y2Y", day("2026-12-04"), now, 60))
	if len(macro) != 2 || !macro[0].Value.Equal(dec("0.2")) || macro[1].Date != day("2026-12-03") {
		t.Errorf("macro %+v", macro)
	}
	exec(t, conn, "INSERT INTO earnings_dates (ticker, earnings_date, status, fetched_at) VALUES "+
		"('NVDA', NULL, 'unknown', '2026-12-01T00:00Z'), ('NVDA', '2027-02-25', 'known', '2026-12-02T00:00Z')")
	latest := check[*model.Earnings](t)(repository.LatestEarnings(conn, "nvda", now))
	history := check[[]model.Earnings](t)(repository.EarningsHistory(conn, "NVDA", now, 20))
	if latest.Status != "known" || *latest.Date != day("2027-02-25") || latest.ID == "" || len(history) != 2 ||
		history[1].Date != nil || check[*model.Earnings](t)(repository.LatestEarnings(conn, "AMD", now)) != nil {
		t.Errorf("earnings %+v %+v", latest, history)
	}
	observation := "INSERT INTO us_research_observations (security_id, dataset, natural_key, content_hash, revision, " +
		"payload, source_url, source_hash, disclosed_at, first_seen_at, last_seen_at) VALUES " +
		"('US:stock:NVDA', 'financials', ?, ?, ?, ?::jsonb, NULL, NULL, ?, ?, ?)"
	for i, row := range []struct{ key, payload, disclosed, seen string }{
		{"k2", `{"metric": "b", "value": 1}`, "2026-11-01", "2026-11-01T00:00Z"},
		{"k1", `{"metric": "a", "value": 2}`, "2026-11-01", "2026-11-01T00:00Z"},
		{"k1", `{"metric": "a", "value": 3}`, "2026-11-02", "2026-11-02T00:00Z"},
		{"k1", `{"metric": "a", "value": 4}`, "2027-01-01", "2027-01-01T00:00Z"},
	} {
		exec(t, conn, observation, row.key, fmt.Sprint(i), fmt.Sprint(i), row.payload, row.disclosed, row.seen, row.seen)
	}
	payloads := check[[]json.RawMessage](t)(repository.Observations(conn, "US:stock:NVDA", "financials", now))
	joined := ""
	for _, p := range payloads {
		joined += string(p)
	}
	if want := `{"value": 3, "metric": "a"}{"value": 1, "metric": "b"}`; len(payloads) != 2 ||
		!strings.Contains(joined, `3`) || strings.Contains(joined, `4`) || strings.Index(joined, `"a"`) > strings.Index(joined, `"b"`) {
		t.Errorf("observations %s, like %s", joined, want)
	}
}

func TestBacktestStorage(t *testing.T) {
	conn := schema(t)
	if !check[bool](t)(repository.BacktestTablesReady(conn)) {
		t.Error("tables")
	}
	bars := []repository.BacktestBar{{Date: day("2026-12-03"), Open: dec("1.500000"), High: dec("2"), Low: dec("1"),
		Close: dec("2"), AdjClose: dec("1.900000"), Volume: 5}}
	if err := repository.ReplaceBars(conn, "NVDA", bars, now); err != nil {
		t.Fatal(err)
	}
	if err := repository.ReplaceBars(conn, "NVDA", nil, now); err == nil {
		t.Error("empty replace accepted")
	}
	stored := check[[]repository.BacktestBar](t)(repository.BacktestBars(conn, "NVDA"))
	if len(stored) != 1 || indicators.Text(stored[0].Open) != "1.500000" {
		t.Errorf("%+v", stored)
	}
	tickers := check[map[string]time.Time](t)(repository.BacktestTickers(conn))
	if !tickers["NVDA"].Equal(now) {
		t.Errorf("%v", tickers)
	}
	id := check[int64](t)(repository.StartBacktestRun(conn, map[string]any{"hold_cap": 252}))
	if check[*model.BacktestRun](t)(repository.LatestDoneRun(conn)) != nil {
		t.Error("a running run is visible")
	}
	trade := backtest.TradeRow{Ticker: "NVDA", Session: indicators.Date(day("2026-11-02")), Kinds: []string{"pullback_end"},
		Close: indicators.Dec(dec("10.00")), ATR: indicators.Dec(dec("0.50")), Status: "exited",
		Levels:      backtest.Levels{Stop: indicators.Dec(dec("9.00"))},
		Sells:       []backtest.SellRow{{Session: indicators.Date(day("2026-11-09")), Price: indicators.Dec(dec("12.00")), Shares: 3, Reason: "target1_hit"}},
		FillSession: ptr(indicators.Date(day("2026-11-03"))), FillPrice: ptr(indicators.Dec(dec("10.10"))),
		RNet: ptr(indicators.Dec(dec("1.25"))), ATRPct: indicators.Dec(dec("0.0500")), OffHigh: indicators.Dec(dec("-0.100")),
		Trend: "up", Industry: ptr("半导体")}
	control := trade
	control.Control, control.Session, control.Kinds, control.Sells = true, indicators.Date(day("2026-11-20")), nil, nil
	if n := check[int](t)(repository.AddTrades(conn, id, []backtest.TradeRow{trade, control})); n != 2 {
		t.Errorf("added %d", n)
	}
	var raw string
	if err := conn.Raw("SELECT levels->>'stop' || ' ' || (sells->0->>'price') || ' ' || (sells->0->>'session') " +
		"FROM v3_backtest_trades WHERE NOT control").Scan(&raw).Error; err != nil || raw != "9.00 12.00 2026-11-09" {
		t.Errorf("raw %q %v", raw, err)
	}
	if err := repository.FinishBacktestRun(conn, id, "done", ptr(day("2026-12-03")), map[string]any{"cells": []any{}},
		map[string]any{"failed": map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if err := repository.FinishBacktestRun(conn, id, "failed", nil, nil, nil); err == nil {
		t.Error("finished twice")
	}
	run := check[*model.BacktestRun](t)(repository.LatestDoneRun(conn))
	if run.ID != id || *run.Through != day("2026-12-03") || string(run.Summary) != `{"cells": []}` || run.FinishedAt == nil {
		t.Errorf("%+v", run)
	}
	if got := dbText(t, conn, "SELECT concat_ws(' ', close, atr, fill_price, r_net, atr_pct, off_high) "+
		"FROM v3_backtest_trades WHERE NOT control"); got != "10.00 0.50 10.10 1.25 0.0500 -0.100" {
		t.Errorf("scale: %s", got)
	}
	rows, total, err := repository.TickerTrades(conn, id, "NVDA", 10)
	if err != nil || total != 1 || len(rows) != 1 || rows[0].Control || indicators.Text(rows[0].Levels.Stop.D()) != "9.00" ||
		rows[0].Sells[0].Shares != 3 || rows[0].Sells[0].Session.String() != "2026-11-09" || *rows[0].Industry != "半导体" ||
		rows[0].ExitSession != nil || indicators.Text(rows[0].RNet.D()) != "1.25" {
		t.Errorf("%+v %d %v", rows, total, err)
	}
}
