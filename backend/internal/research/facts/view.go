package facts

// Everything the brief needs, assembled from the database (facts/view.py, facts/agenda.py): the host's facts plus
// whatever was already saved for the day. No model and no rendering here.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/reference"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

const weakeningSessions = 10 // how long the weakening warning stays on a holding after its event

var (
	endedEvents   = []string{"expired", "invalidated", "replaced", "cancelled", "closed"}
	holdingEvents = []string{"stop_hit", "target_hit", "target2_hit", "target3_hit", "stop_raised", "sell_instruction",
		"stop_quantity_stale", "weakening"}
	agendaOutcomes = []string{"planned", "vetoed", "unknown"} // besides an outcome still empty
)

// RunFacts is the day's run as the view reads it: the market view, the coverage and the check-ups. Checkups nil means
// those stored for the session's run.
type RunFacts struct {
	Market   brief.Market   `json:"market"`
	Coverage brief.Coverage `json:"coverage"`
	Checkups []Checkup      `json:"checkups"`
}

var shanghai = time.FixedZone("CST", 8*3600) // Asia/Shanghai has no daylight saving

func decodeCheckups(rows []model.Checkup) ([]Checkup, error) {
	out := make([]Checkup, len(rows))
	for i, row := range rows {
		if err := json.Unmarshal(row.Body, &out[i]); err != nil {
			return nil, fmt.Errorf("check-up of %s: %w", row.Ticker, err)
		}
	}
	return out, nil
}

func checkupsOf(conn *gorm.DB, session time.Time, run RunFacts) ([]Checkup, error) {
	if run.Checkups != nil {
		return run.Checkups, nil
	}
	latest, err := repository.LatestRun(conn, &session)
	if err != nil || latest == nil {
		return nil, err
	}
	rows, err := repository.Checkups(conn, latest.RunID)
	if err != nil {
		return nil, err
	}
	return decodeCheckups(rows)
}

// trendChanges are the stocks whose trend changed since the previous successful run, and whether there is none.
func trendChanges(conn *gorm.DB, session time.Time, today []Checkup) ([]string, bool, error) {
	previous, err := repository.PreviousOKRun(conn, session)
	if err != nil || previous == nil {
		return []string{}, previous == nil, err
	}
	rows, err := repository.Checkups(conn, previous.RunID)
	if err != nil {
		return nil, false, err
	}
	before := map[string]string{}
	for _, row := range rows {
		before[row.Ticker] = row.Trend
	}
	lines := []string{}
	for _, row := range today {
		old, found := before[row.Ticker]
		if row.Status == "ok" && found && old != "insufficient" && old != row.Trend {
			lines = append(lines, fmt.Sprintf("%s 趋势：%s → %s", row.Ticker, checkup.TrendText[old], row.TrendText))
		}
	}
	return lines, false, nil
}

// dayChanges are the day's plan events as the sentences of 「和昨天比变了什么」.
func dayChanges(conn *gorm.DB, session time.Time) (*brief.Changes, error) {
	events, err := repository.EventsOn(conn, session)
	if err != nil {
		return nil, err
	}
	out := &brief.Changes{NewPlans: []string{}, EndedPlans: []string{}, HoldingChanges: []string{}, Trends: []string{}}
	tickers := map[int64]string{}
	for _, e := range events {
		ticker, known := tickers[e.PlanID]
		if !known {
			plan, err := repository.Plan(conn, e.PlanID)
			if err != nil {
				return nil, err
			}
			ticker = "?"
			if plan != nil {
				ticker = plan.Ticker
			}
			tickers[e.PlanID] = ticker
		}
		switch {
		case e.Event == "created" || e.Event == "adopted":
			out.NewPlans = append(out.NewPlans, fmt.Sprintf("新计划 %s：%s", ticker, e.Reason))
		case slices.Contains(endedEvents, e.Event):
			out.EndedPlans = append(out.EndedPlans, fmt.Sprintf("结束 %s：%s", ticker, e.Reason))
		case slices.Contains(holdingEvents, e.Event):
			out.HoldingChanges = append(out.HoldingChanges, ticker+" "+e.Reason)
		}
	}
	return out, nil
}

// buySignals are the session's buy signals per stock, each in the order of the kinds, and the stocks sorted.
func buySignals(conn *gorm.DB, session time.Time) (map[string][]model.Signal, []string, error) {
	rows, err := repository.SignalsOn(conn, session)
	if err != nil {
		return nil, nil, err
	}
	found := map[string][]model.Signal{}
	var tickers []string
	for _, row := range rows {
		if !slices.Contains(signals.BuyKinds, row.Kind) {
			continue
		}
		if found[row.Ticker] == nil {
			tickers = append(tickers, row.Ticker)
		}
		found[row.Ticker] = append(found[row.Ticker], row)
	}
	slices.Sort(tickers)
	for _, rows := range found {
		slices.SortStableFunc(rows, func(a, b model.Signal) int {
			return cmp.Compare(slices.Index(signals.BuyKinds, a.Kind), slices.Index(signals.BuyKinds, b.Kind))
		})
	}
	return found, tickers, nil
}

func signalRowsOf(found map[string][]model.Signal, tickers []string) []brief.Signal {
	out := []brief.Signal{}
	for _, ticker := range tickers {
		first := found[ticker][0]
		row := brief.Signal{Ticker: ticker, Close: first.Close, Stop: first.Stop, Outcome: first.Outcome,
			Reason: first.OutcomeReason, PlanID: first.PlanID}
		for _, signal := range found[ticker] {
			row.Kinds = append(row.Kinds, signal.Kind)
			row.KindTexts = append(row.KindTexts, signals.Text[signal.Kind])
		}
		if first.Outcome != nil {
			row.OutcomeText = text(OutcomeText[*first.Outcome])
		}
		out = append(out, row)
	}
	return out
}

// unfinished is the agenda still open: holdings to review, buy signals to confirm and the one-line summary.
func unfinished(conn *gorm.DB, session time.Time, found map[string][]model.Signal, tickers []string,
	reviews map[int64]model.HoldingReview, saved *model.Brief) ([]string, error) {
	open, err := repository.PlansByStatus(conn, []string{"open"}, 0)
	if err != nil {
		return nil, err
	}
	items := []string{}
	for _, plan := range open {
		if _, done := reviews[plan.ID]; !done {
			items = append(items, "持仓复查 "+plan.Ticker)
		}
	}
	for _, ticker := range tickers {
		onAgenda, done := true, true
		for _, row := range found[ticker] {
			onAgenda = onAgenda && (row.Outcome == nil || slices.Contains(agendaOutcomes, *row.Outcome))
			done = done && row.Outcome != nil
		}
		if onAgenda && !done {
			items = append(items, "二次确认 "+ticker)
		}
	}
	if saved == nil || saved.Summary == nil || *saved.Summary == "" {
		items = append(items, "一句话总结")
	}
	return items, nil
}

func nearestSide(levels []LevelJSON, close decimal.Decimal) (*brief.Side, error) {
	if len(levels) == 0 {
		return nil, nil
	}
	price, err := decimal.NewFromString(levels[0].Price)
	if err != nil {
		return nil, err
	}
	side := &brief.Side{Price: levels[0].Price, Text: levels[0].Text}
	if !close.IsZero() {
		pct := indicators.Div(indicators.Sub(price, close), close)
		side.Pct = &pct
	}
	return side, nil
}

// watchRows is one row per checked stock: those with a signal first, holdings next, the rest by how close they are to
// their nearest key level.
func watchRows(checkups []Checkup, industries map[string]*string) ([]brief.WatchRow, error) {
	type ranked struct {
		row brief.WatchRow
		gap *decimal.Decimal
	}
	var rows []ranked
	for _, body := range checkups {
		r := ranked{row: brief.WatchRow{Ticker: body.Ticker, Role: body.Role, Industry: industries[body.Ticker],
			Status: body.Status, Trend: body.Trend, TrendText: body.TrendText, Signals: []string{}}}
		if body.Close != nil && *body.Close != "" {
			close, err := decimal.NewFromString(*body.Close)
			if err != nil {
				return nil, err
			}
			if !close.IsZero() {
				if r.row.Above, err = nearestSide(body.Levels.Above, close); err != nil {
					return nil, err
				}
				if r.row.Below, err = nearestSide(body.Levels.Below, close); err != nil {
					return nil, err
				}
			}
		}
		for _, side := range []*brief.Side{r.row.Above, r.row.Below} {
			if side != nil && side.Pct != nil {
				if distance := side.Pct.Abs(); r.gap == nil || distance.LessThan(*r.gap) {
					r.gap = &distance
				}
			}
		}
		for _, signal := range body.Signals {
			if slices.Contains(signals.BuyKinds, signal.Kind) {
				r.row.Signals = append(r.row.Signals, signal.Text)
			}
		}
		rows = append(rows, r)
	}
	first := func(yes bool) int { // true sorts first
		if yes {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(rows, func(a, b ranked) int {
		c := cmp.Or(
			cmp.Compare(first(len(a.row.Signals) > 0), first(len(b.row.Signals) > 0)),
			cmp.Compare(first(a.row.Role == "holding"), first(b.row.Role == "holding")),
			cmp.Compare(first(a.gap != nil), first(b.gap != nil)),
		)
		if c == 0 && a.gap != nil && b.gap != nil {
			c = a.gap.Cmp(*b.gap)
		}
		return cmp.Or(c, strings.Compare(a.row.Ticker, b.row.Ticker))
	})
	out := []brief.WatchRow{}
	for _, r := range rows {
		out = append(out, r.row)
	}
	return out, nil
}

// statRows is the score table: the buy signals always, the holding signals once they have a record.
func statRows(conn *gorm.DB, asOf AsOf) ([]brief.Stat, error) {
	rows, err := repository.SignalStats(conn)
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	horizons := map[string]map[int]model.SignalStat{}
	for _, row := range rows {
		counts[row.Kind] = row.Count
		if horizons[row.Kind] == nil {
			horizons[row.Kind] = map[int]model.SignalStat{}
		}
		horizons[row.Kind][row.Horizon] = row
	}
	kinds := append([]string{}, signals.BuyKinds...)
	for _, kind := range signals.HoldKinds {
		if horizons[kind] != nil {
			kinds = append(kinds, kind)
		}
	}
	out := []brief.Stat{}
	for _, kind := range kinds {
		stat := brief.Stat{Kind: kind, Text: signals.Text[kind], Count: counts[kind],
			Sufficient: counts[kind] >= asOf.Config.V3.SignalMinSample, Horizons: []brief.Horizon{}}
		for _, days := range asOf.Config.V3.SignalHorizons {
			found := horizons[kind][days]
			stat.Horizons = append(stat.Horizons, brief.Horizon{Days: strconv.Itoa(days), N: found.N, Wins: found.Wins,
				Mean: found.Mean})
		}
		out = append(out, stat)
	}
	return out, nil
}

// weakeningInForce says whether the 形态走弱 warning still shows on a holding.
func weakeningInForce(conn *gorm.DB, planID int64, session time.Time) (bool, error) {
	events, err := repository.Events(conn, planID)
	if err != nil {
		return false, err
	}
	for _, e := range events {
		if e.Event == "weakening" && !e.Session.After(session) &&
			!session.After(calendar.AddTradingDays(e.Session, weakeningSessions)) {
			return true, nil
		}
	}
	return false, nil
}

// annotateHoldings adds what the plan knows to each holding row: the stage, the next target, the trend, the warning,
// the review and the next earnings date.
func annotateHoldings(conn *gorm.DB, asOf AsOf, rows []brief.Holding, active []model.Plan, checkups []Checkup,
	reviews map[int64]model.HoldingReview) error {
	plans := map[int64]model.Plan{}
	for _, plan := range active {
		plans[plan.ID] = plan
	}
	bodies := map[string]Checkup{}
	for _, body := range checkups {
		bodies[body.Ticker] = body
	}
	for i := range rows {
		row := &rows[i]
		if row.PlanID == nil {
			continue
		}
		plan, found := plans[*row.PlanID]
		if !found {
			continue
		}
		stage := plan.Stage
		row.Stage = &stage
		var target *decimal.Decimal
		if stage < 3 {
			target = []*decimal.Decimal{plan.Target1, plan.Target2, plan.Target3}[stage]
		}
		if target != nil {
			next := &brief.Target{Number: stage + 1, Price: *target}
			if row.LastClose != nil && *row.LastClose != 0 {
				pct := indicators.Float(*target) / *row.LastClose - 1
				next.Pct = &pct
			}
			row.NextTarget = next
		}
		if body, ok := bodies[plan.Ticker]; ok && body.Status == "ok" {
			words := body.TrendText
			row.TrendText = &words
		}
		weak, err := weakeningInForce(conn, plan.ID, asOf.Session)
		if err != nil {
			return err
		}
		if weak {
			row.Warning = text(signals.Text["weakening"])
		}
		if review, ok := reviews[plan.ID]; ok {
			row.Review = &brief.Review{Verdict: review.Verdict, Reasons: review.Reasons}
		}
		earnings, err := repository.LatestEarnings(conn, plan.Ticker, asOf.Cutoff)
		if err != nil {
			return err
		}
		if earnings != nil && earnings.Status == "known" && earnings.Date != nil {
			row.EarningsNote = "财报日 " + earnings.Date.Format("01-02")
		}
	}
	return nil
}

// shortAmount is sizing["short_amount"] when it says something.
func shortAmount(sizing json.RawMessage) (*decimal.Decimal, error) {
	values, err := reference.DecodeObject(sizing)
	if err != nil {
		return nil, err
	}
	var raw string
	switch v := values["short_amount"].(type) {
	case string:
		raw = v
	case json.Number:
		raw = v.String()
		if f, err := v.Float64(); err == nil && f == 0 {
			raw = ""
		}
	}
	if raw == "" {
		return nil, nil
	}
	d, err := decimal.NewFromString(raw)
	return &d, err
}

// pendingPlans are the plans waiting for entry. The history reference is optional: whatever it fails on rolls back
// only itself, so the brief is still written.
func pendingPlans(conn *gorm.DB, asOf AsOf, active []model.Plan) ([]brief.PendingPlan, error) {
	out := []brief.PendingPlan{}
	var run *runState // read once for all the plans, and only when there is a plan
	for _, plan := range active {
		if plan.Status != "pending" {
			continue
		}
		if run == nil {
			found := runState{state: "no_run"}
			if err := guarded(conn, func(tx *gorm.DB) error {
				state, err := visibleRun(tx, asOf)
				if err == nil {
					found = state
				}
				return err
			}); err != nil {
				slog.Warn("the backtest reference was left out of the brief", "error", err)
			}
			run = &found
		}
		bars, err := repository.Bars(conn, plan.Ticker, asOf.Session, asOf.Cutoff, viewBars)
		if err != nil {
			return nil, err
		}
		var kinds []string
		if len(plan.SignalKinds) > 0 {
			var listed []any
			if err := json.Unmarshal(plan.SignalKinds, &listed); err != nil {
				return nil, fmt.Errorf("plan %d signal_kinds: %w", plan.ID, err)
			}
			for _, item := range listed { // anything but a name of a kind is left out
				if kind, ok := item.(string); ok {
					kinds = append(kinds, kind)
				}
			}
		}
		short, err := shortAmount(plan.Sizing)
		if err != nil {
			return nil, fmt.Errorf("plan %d sizing: %w", plan.ID, err)
		}
		row := brief.PendingPlan{Ticker: plan.Ticker, Day: len(calendar.TradingDaysBetween(plan.Session, asOf.Session)),
			EntryLow: plan.EntryLow, EntryHigh: plan.EntryHigh, Stop: plan.Stop, Target1: plan.Target1,
			Target2: plan.Target2, Target3: plan.Target3, Shares: plan.Shares, ValidUntil: indicators.Date(plan.ValidUntil),
			MissingBar:  len(bars) == 0 || !bars[len(bars)-1].Date.Equal(asOf.Session),
			SignalKinds: []string{}, ShortAmount: short, Reference: noReference()}
		for _, kind := range kinds {
			row.SignalKinds = append(row.SignalKinds, signals.NameOf(kind))
		}
		if err := guarded(conn, func(tx *gorm.DB) error {
			found, err := planReference(tx, plan, kinds, asOf, *run)
			if err == nil {
				row.Reference = found
			}
			return err
		}); err != nil {
			slog.Warn("the backtest reference was left out of the brief", "ticker", plan.Ticker, "error", err)
		}
		out = append(out, row)
	}
	return out, nil
}

func footerOf(saved *model.Brief) (brief.Footer, error) {
	if saved == nil {
		return brief.Footer{}, nil
	}
	usage, err := reference.DecodeObject(saved.Usage)
	if err != nil {
		return brief.Footer{}, fmt.Errorf("v3_briefs.usage: %w", err)
	}
	out := brief.Footer{Runtime: saved.Runtime, Provider: saved.Provider, Model: saved.Model,
		Usage: map[string]json.Number{}, ElapsedSeconds: saved.ElapsedSeconds}
	for key, value := range usage {
		if n, ok := value.(json.Number); ok {
			out.Usage[key] = n
		}
	}
	return out, nil
}

func accountSection(view accountView, asOf AsOf) *brief.Account {
	ledger := view.ledger
	if ledger.Cash == nil && len(ledger.Positions) == 0 && ledger.RealizedPnl.IsZero() {
		return nil
	}
	var unrealized []*decimal.Decimal
	for _, p := range ledger.Positions {
		unrealized = append(unrealized, p.UnrealizedPnl)
	}
	total, realized := sum(unrealized), ledger.RealizedPnl
	equity, limit, missing := exposureOf(view, asOf)
	exposure := Exposure(equity, ledger.MarketValue, limit, missing)
	return &brief.Account{Cash: ledger.Cash, Equity: ledger.Equity, UnrealizedPnL: &total, RealizedPnL: &realized,
		CashNegative: ledger.CashNegative, Notes: ledger.Notes, Exposure: &exposure}
}

// BriefView is everything the brief renders: the run's market, coverage and check-ups, and what the database holds for
// the session (reviews, signal outcomes and the saved summary included).
func BriefView(conn *gorm.DB, asOf AsOf, run RunFacts) (brief.View, error) {
	session := asOf.Session
	view := brief.View{Session: indicators.Date(session), AsOf: asOf.Cutoff.In(shanghai), Market: run.Market,
		Coverage: run.Coverage}
	checkups, err := checkupsOf(conn, session, run)
	if err != nil {
		return view, err
	}
	trends, firstRun, err := trendChanges(conn, session, checkups)
	if err != nil {
		return view, err
	}
	view.FirstRun = firstRun

	active, err := repository.PlansByStatus(conn, repository.ActiveStatuses, 0)
	if err != nil {
		return view, err
	}
	in, err := readLedgerInputs(conn, asOf)
	if err != nil {
		return view, err
	}
	byTicker := map[string]model.Plan{}
	for _, plan := range active {
		byTicker[plan.Ticker] = plan
	}
	actions, err := planActions(conn, asOf)
	if err != nil {
		return view, err
	}
	if view.Holdings, err = holdingRows(in, byTicker, actionsByTicker(actions)); err != nil {
		return view, err
	}
	reviews, err := repository.HoldingReviews(conn, session)
	if err != nil {
		return view, err
	}
	if err := annotateHoldings(conn, asOf, view.Holdings, active, checkups, reviews); err != nil {
		return view, err
	}
	for _, action := range actions {
		if action.Kind != "hold" {
			view.TodayActions = append(view.TodayActions, action)
		}
	}

	ledger, err := account(conn, asOf, in)
	if err != nil {
		return view, err
	}
	view.Account = accountSection(ledger, asOf)

	saved, err := repository.Brief(conn, session)
	if err != nil {
		return view, err
	}
	found, tickers, err := buySignals(conn, session)
	if err != nil {
		return view, err
	}
	view.Signals = signalRowsOf(found, tickers)
	open, err := unfinished(conn, session, found, tickers, reviews, saved)
	if err != nil {
		return view, err
	}
	unprocessed := []string{}
	for _, row := range view.Signals {
		if row.Outcome != nil && *row.Outcome == "unprocessed" {
			unprocessed = append(unprocessed, fmt.Sprintf("未处理：%s（%s），当天没有结论，不出计划", row.Ticker,
				strings.Join(row.KindTexts, "、")))
		}
	}
	missing := append([]string{}, run.Coverage.MissingBars...)
	for _, body := range checkups {
		if body.Status == "no_bar" && !slices.Contains(missing, body.Ticker) {
			missing = append(missing, body.Ticker)
		}
	}
	view.Unresolved = brief.Unresolved{MissingBars: missing, Agenda: open, Signals: unprocessed}

	if view.PendingPlans, err = pendingPlans(conn, asOf, active); err != nil {
		return view, err
	}
	if view.Changes, err = dayChanges(conn, session); err != nil {
		return view, err
	}
	view.Changes.Trends = trends
	items, err := repository.ActiveWatch(conn)
	if err != nil {
		return view, err
	}
	industries := map[string]*string{}
	for _, item := range items {
		industries[item.Ticker] = item.Industry
	}
	if view.Watchlist, err = watchRows(checkups, industries); err != nil {
		return view, err
	}
	if view.Stats, err = statRows(conn, asOf); err != nil {
		return view, err
	}
	if view.Footer, err = footerOf(saved); err != nil {
		return view, err
	}
	if saved != nil {
		view.Summary = saved.Summary
	}
	return view, nil
}

// text is nil for an empty string.
func text(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
