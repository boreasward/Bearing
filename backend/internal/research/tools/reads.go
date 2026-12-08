package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/reference"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

const (
	newsLimit         = 20
	filingsLimit      = 20
	fundamentalsLimit = 40
	indicatorBars     = 260
	financialQuarters = 8
	quarterDaysMin    = 60
	quarterDaysMax    = 120
	benchmark         = "SPY"
)

var regimeLabels = []string{"risk_on", "neutral", "risk_off", "insufficient"}

// sessionRun is the latest run of the session, or nil.
func sessionRun(tx *gorm.DB, env Env) (*model.Run, error) {
	day := env.Session.Time()
	return repository.LatestRun(tx, &day)
}

func needRun(tx *gorm.DB, env Env) (*model.Run, error) {
	run, err := sessionRun(tx, env)
	if err == nil && run == nil {
		err = refused("no_run")
	}
	return run, err
}

// fields reads a stored JSON object by key; null or nothing is the empty object.
func fields(raw json.RawMessage) (map[string]json.RawMessage, error) {
	out := map[string]json.RawMessage{}
	if len(raw) == 0 {
		return out, nil
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("stored object: %w", err)
	}
	return out, nil
}

func getMarket(ctx context.Context, db *gorm.DB, env Env, _ pyapi.Object) (any, error) {
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		run, err := needRun(tx, env)
		if err != nil {
			return nil, err
		}
		market, err := fields(run.Market)
		if err != nil {
			return nil, err
		}
		out := map[string]any{"session": basis.DateOf(run.Session)}
		for _, key := range []string{"calc_version", "label", "regime_tier", "breadth", "spy_ret20", "etf_table", "macro"} {
			if value, ok := market[key]; ok {
				out[key] = value
			} else {
				out[key] = nil
			}
		}
		return out, nil
	})
}

// getWatchlist is the overview of the watchlist page; the active plans come from the portfolio service, which owns
// them.
func getWatchlist(ctx context.Context, db *gorm.DB, env Env, _ pyapi.Object) (any, error) {
	plans, err := env.Portfolio.PlanContext(ctx, env.Session, env.CutoffAt)
	if err != nil {
		return nil, fmt.Errorf("portfolio: %w (%v)", toolapi.ErrUnavailable, err)
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		return view.ReadOverview(tx, view.Env{Session: env.Session, CutoffAt: env.CutoffAt, Cfg: env.Cfg}, plans)
	})
}

// getCheckup is the day's check-up: the stored row of a watched or held stock, otherwise computed from the bars without
// being stored.
func getCheckup(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		run, err := sessionRun(tx, env)
		if err != nil {
			return nil, err
		}
		if run != nil {
			stored, err := repository.Checkups(tx, run.RunID)
			if err != nil {
				return nil, err
			}
			for _, row := range stored {
				if row.Ticker == ticker {
					return row.Body, nil
				}
			}
		}
		asOf := env.asOf()
		industry, err := facts.RunIndustry(tx, asOf.Session)
		if err != nil {
			return nil, err
		}
		roles, err := facts.Targets(tx)
		if err != nil {
			return nil, err
		}
		role := roles[ticker] // a holding bought after today's run is a holding too
		if role == "" {
			role = "watch"
		}
		spy, err := facts.BenchmarkBars(tx, asOf)
		if err != nil {
			return nil, err
		}
		return facts.CheckupFor(tx, ticker, role, asOf, industry, spy)
	})
}

func getSignalStats(ctx context.Context, db *gorm.DB, env Env, _ pyapi.Object) (any, error) {
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		return view.SignalStats(tx, env.Cfg.V3.SignalHorizons, env.Cfg.V3.SignalMinSample)
	})
}

// getBacktestReference is reference_of: with a ticker its industry and the session's market, otherwise the regime and
// industry as asked.
func getBacktestReference(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	kind, ok := stringArg(args, "kind")
	if !ok {
		return nil, badArgument("kind 必须是字符串")
	}
	given := map[string]*string{}
	for _, name := range []string{"regime", "industry"} {
		if args.Decoded(name) == nil {
			continue
		}
		text, ok := stringArg(args, name)
		if !ok {
			return nil, badArgument(name + " 必须是字符串")
		}
		given[name] = &text
	}
	ticker := ""
	if args.Decoded("ticker") != nil {
		var err error
		if ticker, err = tickerArg(args, "ticker"); err != nil {
			return nil, err
		}
	}
	label, industry := given["regime"], given["industry"]
	if label != nil && !slices.Contains(regimeLabels, *label) {
		return nil, badArgument("regime 必须是 " + strings.Join(regimeLabels, "、") + " 之一")
	}
	if industry != nil && *industry == "" {
		industry = nil
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		var err error
		if ticker != "" {
			if label, err = reference.MarketLabel(tx, env.Session); err != nil {
				return nil, err
			}
			if industry, err = reference.IndustryOf(tx, ticker, env.CutoffAt); err != nil {
				return nil, err
			}
		}
		run, state, err := reference.VisibleRun(tx, env.Cfg)
		if err != nil {
			return nil, err
		}
		return reference.For([]string{kind}, label, industry, env.Cfg, basis.DateOf(env.CutoffAt), run, state)
	})
}

func getCoverage(ctx context.Context, db *gorm.DB, env Env, _ pyapi.Object) (any, error) {
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		run, err := needRun(tx, env)
		if err != nil {
			return nil, err
		}
		stored, err := fields(run.Coverage)
		if err != nil {
			return nil, err
		}
		var cov brief.Coverage
		if len(run.Coverage) > 0 {
			if err := json.Unmarshal(run.Coverage, &cov); err != nil {
				return nil, fmt.Errorf("coverage of the run: %w", err)
			}
		}
		families, missing := any(map[string]any{}), any([]any{})
		if value, ok := stored["families"]; ok && string(value) != "null" {
			families = value
		}
		if value, ok := stored["missing_bars"]; ok && string(value) != "null" {
			missing = value
		}
		return map[string]any{
			"families": families, "missing_bars": missing, "lines": append([]string{}, brief.CoverageLines(cov)...),
		}, nil
	})
}

type priceBar struct {
	Date   basis.Date `json:"date"`
	Open   float64    `json:"open"`
	High   float64    `json:"high"`
	Low    float64    `json:"low"`
	Close  float64    `json:"close"`
	Volume int64      `json:"volume"`
}

func getPriceBars(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	lookback, err := intArg(args, "lookback", 60, 1, 120)
	if err != nil {
		return nil, err
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		bars, err := repository.Bars(tx, ticker, env.Session.Time(), env.CutoffAt, int(lookback))
		if err != nil {
			return nil, err
		}
		out := make([]priceBar, len(bars))
		for i, bar := range bars {
			out[i] = priceBar{Date: basis.DateOf(bar.Date), Open: indicators.Float(bar.Open), High: indicators.Float(bar.High),
				Low: indicators.Float(bar.Low), Close: indicators.Float(bar.Close), Volume: bar.Volume}
		}
		return out, nil
	})
}

func getIndicators(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		bars, err := repository.Bars(tx, ticker, env.Session.Time(), env.CutoffAt, indicatorBars)
		if err != nil {
			return nil, err
		}
		if len(bars) == 0 {
			return nil, refused("no_bars")
		}
		spy, err := repository.Bars(tx, benchmark, env.Session.Time(), env.CutoffAt, indicatorBars)
		if err != nil {
			return nil, err
		}
		return indicators.Indicators(bars, spy), nil
	})
}

func getNews(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	days, err := intArg(args, "days", 7, 1, 14)
	if err != nil {
		return nil, err
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		return repository.News(tx, ticker, env.CutoffAt, env.CutoffAt.Add(-time.Duration(days)*24*time.Hour), newsLimit)
	})
}

type filing struct {
	Form            string         `json:"form"`
	FilingDate      basis.Date     `json:"filing_date"`
	AcceptedAt      *basis.Instant `json:"accepted_at"`
	Items           []string       `json:"items"`
	AccessionNumber string         `json:"accession_number"`
}

func getFilings(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	days, err := intArg(args, "days", 30, 1, 90)
	if err != nil {
		return nil, err
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		rows, err := repository.Filings(tx, ticker, env.Session.Time().AddDate(0, 0, -int(days)), env.CutoffAt)
		if err != nil {
			return nil, err
		}
		out := []filing{}
		for _, row := range rows[:min(len(rows), filingsLimit)] {
			item := filing{Form: row.Form, FilingDate: basis.DateOf(row.FilingDate), Items: row.Items,
				AccessionNumber: row.AccessionNumber}
			if row.AcceptedAt != nil {
				accepted := basis.InstantOf(*row.AcceptedAt)
				item.AcceptedAt = &accepted
			}
			out = append(out, item)
		}
		return out, nil
	})
}

func getEarnings(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		row, err := repository.LatestEarnings(tx, ticker, env.CutoffAt)
		if err != nil || row == nil {
			return nil, err
		}
		var day *basis.Date
		if row.Date != nil {
			value := basis.DateOf(*row.Date)
			day = &value
		}
		return map[string]any{"earnings_date": day, "status": row.Status}, nil
	})
}

// quarterRow is one metric of one fiscal quarter, with the stored values as they are.
type quarterRow struct {
	Metric   json.RawMessage `json:"metric"`
	Value    json.RawMessage `json:"value"`
	Unit     json.RawMessage `json:"unit"`
	Period   string          `json:"period"`
	Start    json.RawMessage `json:"start"`
	Form     json.RawMessage `json:"form"`
	Filed    json.RawMessage `json:"filed"`
	Conflict bool            `json:"conflict"`
}

// quarterSpan reports whether a duration fact covers one quarter (60–120 days).
func quarterSpan(start, end string) (bool, error) {
	from, err := time.Parse(time.DateOnly, start)
	if err != nil {
		return false, refused(err.Error())
	}
	until, err := time.Parse(time.DateOnly, end)
	if err != nil {
		return false, refused(err.Error())
	}
	days := int(until.Sub(from).Hours() / 24)
	return days >= quarterDaysMin && days <= quarterDaysMax, nil
}

// quartersOf is data.repo.financial_quarters over the visible facts: one row per metric and period of the newest eight
// quarters, newest period first; a balance-sheet fact is shown when its date ends one of them.
func quartersOf(payloads []json.RawMessage) ([]quarterRow, error) {
	type observed struct {
		row  map[string]json.RawMessage
		end  string
		kind string
		from string
	}
	var rows []observed
	ends := map[string]bool{}
	for _, payload := range payloads {
		row, err := fields(payload)
		if err != nil {
			return nil, err
		}
		text := func(key string) string {
			value, _ := pyapi.DecodeValue(row[key]).(string)
			return value
		}
		o := observed{row: row, end: text("end"), kind: text("period_kind"), from: text("start")}
		if o.kind == "duration" && o.from != "" {
			one, err := quarterSpan(o.from, o.end)
			if err != nil {
				return nil, err
			}
			if one {
				ends[o.end] = true
			}
		}
		rows = append(rows, o)
	}
	var newest []string
	for end := range ends {
		newest = append(newest, end)
	}
	slices.Sort(newest)
	slices.Reverse(newest)
	newest = newest[:min(len(newest), financialQuarters)]
	out := []quarterRow{}
	for _, o := range rows {
		if !slices.Contains(newest, o.end) {
			continue
		}
		if o.kind == "duration" {
			one, err := quarterSpan(o.from, o.end)
			if err != nil {
				return nil, err
			}
			if !one {
				continue
			}
		}
		out = append(out, quarterRow{Metric: o.row["metric"], Value: o.row["value"], Unit: o.row["unit"], Period: o.end,
			Start: o.row["start"], Form: o.row["form"], Filed: o.row["filed"],
			Conflict: pyapi.Truthy(pyapi.DecodeValue(o.row["conflicts"]))})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Period != out[j].Period {
			return out[i].Period > out[j].Period
		}
		a, _ := pyapi.DecodeValue(out[i].Metric).(string)
		b, _ := pyapi.DecodeValue(out[j].Metric).(string)
		return a < b
	})
	return out, nil
}

func getFundamentals(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	securityID, err := identity.StockID(ticker)
	if err != nil {
		return nil, refused(err.Error())
	}
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		payloads, err := repository.Observations(tx, securityID, "financials", env.CutoffAt)
		if err != nil {
			return nil, err
		}
		rows, err := quartersOf(payloads)
		if err != nil {
			return nil, err
		}
		return map[string]any{"rows": rows[:min(len(rows), fundamentalsLimit)]}, nil
	})
}

// decimalValue keeps a decimal's digits as str(Decimal) writes them.
func decimalValue(d *decimal.Decimal) *basis.Dec {
	if d == nil {
		return nil
	}
	out := basis.D(*d)
	return &out
}

// holdingRow is the dict of one holding, with the stage and the next target of its plan.
func holdingRow(h brief.Holding, plan *model.Plan) map[string]any {
	h.Stage = nil
	row := h.Record()
	if h.Error != "" {
		return row
	}
	row["quantity"], row["avg_cost"], row["stop"] = decimalValue(h.Quantity), decimalValue(h.AvgCost), decimalValue(h.Stop)
	if a := h.NextAction; a != nil {
		row["next_action"] = map[string]any{"kind": a.Kind, "text": a.Text, "stop": decimalValue(a.Stop), "reason": a.Reason,
			"sell_quantity": decimalValue(a.SellQuantity), "stale_quantity": a.StaleQuantity}
	}
	if plan == nil {
		return row
	}
	var target *decimal.Decimal
	if plan.Stage >= 0 && plan.Stage < 3 {
		target = []*decimal.Decimal{plan.Target1, plan.Target2, plan.Target3}[plan.Stage]
	}
	row["stage"], row["next_target"] = plan.Stage, nil
	if target != nil {
		var pct *float64
		if h.LastClose != nil && *h.LastClose != 0 {
			value := indicators.Float(*target) / *h.LastClose - 1
			pct = &value
		}
		row["next_target"] = map[string]any{"number": plan.Stage + 1, "price": decimalValue(target), "pct": pct}
	}
	return row
}

// getPositions is get_positions: the holdings as of the session.
func getPositions(ctx context.Context, db *gorm.DB, env Env, _ pyapi.Object) (any, error) {
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		active, err := repository.PlansByStatus(tx, []string{"pending", "open"}, 0)
		if err != nil {
			return nil, err
		}
		plans := map[string]model.Plan{}
		for _, plan := range active {
			if known, ok := plans[plan.Ticker]; !ok || plan.ID > known.ID {
				plans[plan.Ticker] = plan
			}
		}
		actions, err := facts.ActionsByTicker(tx, env.asOf())
		if err != nil {
			return nil, err
		}
		holdings, err := facts.HoldingsView(tx, env.asOf(), plans, actions)
		if err != nil {
			return nil, err
		}
		out := []map[string]any{}
		for _, h := range holdings {
			var plan *model.Plan
			if found, ok := plans[h.Ticker]; ok && h.PlanID != nil {
				plan = &found
			}
			out = append(out, holdingRow(h, plan))
		}
		return out, nil
	})
}

// agendaOutcomes are the settled outcomes a signal on the agenda may have; empty is not settled yet.
var agendaOutcomes = []string{"planned", "vetoed", "unknown"}

type agendaHolding struct {
	PlanID int64  `json:"plan_id"`
	Ticker string `json:"ticker"`
	Done   bool   `json:"done"`
}

type agendaSignal struct {
	Ticker string   `json:"ticker"`
	Kinds  []string `json:"kinds"`
	Done   bool     `json:"done"`
}

type agenda struct {
	Holdings    []agendaHolding `json:"holdings"`
	Signals     []agendaSignal  `json:"signals"`
	SummaryDone bool            `json:"summary_done"`
	Complete    bool            `json:"complete"`
}

// getAgenda is facts.agenda: the holdings to review, the buy signals to confirm and the one-line summary.
func getAgenda(ctx context.Context, db *gorm.DB, env Env, _ pyapi.Object) (any, error) {
	return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
		day := env.Session.Time()
		reviews, err := repository.HoldingReviews(tx, day)
		if err != nil {
			return nil, err
		}
		open, err := repository.PlansByStatus(tx, []string{"open"}, 0)
		if err != nil {
			return nil, err
		}
		recorded, err := repository.SignalsOn(tx, day)
		if err != nil {
			return nil, err
		}
		out := agenda{Holdings: []agendaHolding{}, Signals: []agendaSignal{}}
		done := true
		for _, plan := range open {
			_, reviewed := reviews[plan.ID]
			out.Holdings = append(out.Holdings, agendaHolding{plan.ID, plan.Ticker, reviewed})
			done = done && reviewed
		}
		byTicker := map[string][]model.Signal{}
		var tickers []string
		for _, row := range recorded {
			if slices.Contains(signals.BuyKinds, row.Kind) {
				if byTicker[row.Ticker] == nil {
					tickers = append(tickers, row.Ticker)
				}
				byTicker[row.Ticker] = append(byTicker[row.Ticker], row)
			}
		}
		slices.Sort(tickers)
		for _, ticker := range tickers {
			rows := byTicker[ticker]
			item := agendaSignal{Ticker: ticker, Kinds: []string{}, Done: true}
			listed := true
			for _, row := range rows {
				listed = listed && (row.Outcome == nil || slices.Contains(agendaOutcomes, *row.Outcome))
				item.Done = item.Done && row.Outcome != nil
			}
			if !listed {
				continue
			}
			for _, kind := range signals.BuyKinds {
				if slices.ContainsFunc(rows, func(row model.Signal) bool { return row.Kind == kind }) {
					item.Kinds = append(item.Kinds, kind)
				}
			}
			out.Signals = append(out.Signals, item)
			done = done && item.Done
		}
		stored, err := repository.Brief(tx, day)
		if err != nil {
			return nil, err
		}
		out.SummaryDone = stored != nil && stored.Summary != nil && *stored.Summary != ""
		out.Complete = done && out.SummaryDone
		return out, nil
	})
}
