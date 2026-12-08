package service

// facts.checkups.signal_plan: the plan a buy signal of the day gets. Every price, share count and date comes from here;
// the agent supplies words only.

import (
	"slices"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/targets"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// checkupBars is how many daily bars a check-up reads (facts.checkups.CHECKUP_BARS).
const checkupBars = 320

const noSignalToday = "no_signal: 当天没有买入信号"

// SignalPlanResult is what signal_plan returns, with the exposure of the account it was sized on.
type SignalPlanResult struct {
	Ticker                string
	Close, ATR            decimal.Decimal
	Signals               []signals.Signal // the day's buy signals, in BUY_KINDS order
	SignalKinds           []string
	Levels                targets.Signal
	ValidFrom, ValidUntil basis.Date
	Sizing                plan.Sizing
	Invalid               []string // what forbids a plan: active_plan, earnings_in_validity, no_room
	Warnings              []string // stop_far and the earnings codes
	Exposure              Exposure
}

// SignalPlan computes the plan of the stock's buy signal on env.Session. Without one it refuses with no_signal.
func SignalPlan(tx *gorm.DB, env Env, ticker string) (SignalPlanResult, error) {
	ticker = strings.ToUpper(ticker)
	out := SignalPlanResult{Ticker: ticker, SignalKinds: []string{}}
	rows, err := repository.ReadBars(tx, ticker, env.Session, env.CutoffAt, checkupBars)
	if err != nil {
		return out, err
	}
	if len(rows) == 0 || rows[len(rows)-1].PriceDate.String() != env.Session.String() {
		return out, refused(noSignalToday)
	}
	bars, err := dailyBars(rows)
	if err != nil {
		return out, err
	}
	params, err := signals.Default().With(env.Cfg.V3.Signals)
	if err != nil {
		return out, refused(err.Error())
	}
	result := checkup.Run(indicatorBars(bars), params)
	for _, kind := range signals.BuyKinds {
		at := slices.IndexFunc(result.Signals, func(s signals.Signal) bool { return s.Kind == kind })
		if at >= 0 && result.Signals[at].Stop != nil {
			out.Signals = append(out.Signals, result.Signals[at])
			out.SignalKinds = append(out.SignalKinds, kind)
		}
	}
	if len(out.Signals) == 0 || result.Close == nil || result.ATR == nil || result.ATR.D().Sign() <= 0 {
		return out, refused(noSignalToday)
	}
	out.Close, out.ATR = result.Close.D(), result.ATR.D()
	levels := make([]targets.Level, len(result.Levels))
	for i, level := range result.Levels {
		levels[i] = targets.Level{Price: level.Price.D(), Kind: level.Kind}
	}
	if out.Levels, err = targets.SignalLevels(out.Close, out.ATR, out.Signals[0].Stop.D(), levels, checkup.LevelText); err != nil {
		return out, refused(err.Error())
	}
	validFrom, validUntil := plan.Validity(env.Session.Time(), env.Cfg.V3.ValidSessions)
	out.ValidFrom, out.ValidUntil = basis.DateOf(validFrom), basis.DateOf(validUntil)

	known, err := repository.LatestEarnings(tx, ticker, env.CutoffAt)
	if err != nil {
		return out, err
	}
	var earnings *plan.Earnings
	if known != nil {
		earnings = &plan.Earnings{Status: known.Status}
		if known.EarningsDate != nil {
			day := known.EarningsDate.Time()
			earnings.Date = &day
		}
	}
	invalid, warnings := plan.EarningsFlags(earnings, env.Session.Time(), validFrom, validUntil)
	active, err := repository.ActivePlan(tx, ticker)
	if err != nil {
		return out, err
	}
	if active != nil {
		invalid = append([]string{"active_plan"}, invalid...)
	}

	book, err := ReadBook(tx, env)
	if err != nil {
		return out, err
	}
	view, err := accountView(tx, env, book)
	if err != nil {
		return out, err
	}
	out.Exposure = exposureOf(env, view, book)
	held := basis.Zero()
	for _, position := range view.Ledger.Positions {
		if position.Ticker == ticker && position.MarketValue != nil {
			held = position.MarketValue.Decimal()
		}
	}
	input := plan.SizeInput{
		RefPrice: basis.PriceValue(out.Close).Decimal(), Stop: out.Levels.Stop, EntryHigh: out.Levels.EntryHigh,
		TickerValue: held, TotalValue: book.View.MarketValue, Cash: book.View.Cash,
		RiskPct: env.Cfg.Workbench.RiskPct, SingleCap: env.Cfg.Workbench.SingleCap, TotalCap: env.Cfg.Workbench.TotalCap,
	}
	if s := view.SizingSnapshot; s != nil {
		input.Snapshot = &account.Sizing{ID: s.ID, AsOf: s.AsOf.Time(), Equity: s.Equity.Decimal(), Source: s.Source}
	}
	sizing, sizeInvalid, err := plan.Size(input)
	if err != nil {
		return out, refused(err.Error())
	}
	if sizing.Shares != nil && *sizing.Shares < 0 {
		none := int64(0)
		sizing.Shares = &none
	}
	out.Sizing = sizing
	out.Invalid = append(invalid, sizeInvalid...)
	out.Warnings = append(append([]string{}, out.Levels.Warnings...), warnings...)
	return out, nil
}
