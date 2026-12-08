package facts

// The host's daily check-up step (facts/checkups.py): who is checked, the stored check-up of every stock, the signals
// it records with their preset outcomes and the scored returns. domain/checkup is the pure function of the daily bars;
// this file owns the reads, the background and the writes. The caller owns the transaction. Money and prices are
// strings in every row.

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	planrules "github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

// AsOf is the day a step works on: the session, what was known by Cutoff, and the configuration.
type AsOf struct {
	Session time.Time
	Cutoff  time.Time
	Config  config.Assistant
}

const (
	benchmark   = "SPY"
	checkupBars = 320 // the 252-day extremes, the 200-day mean and the signals' no-repeat window all fit
	spyBars     = 300
	returnBars  = 400
	nearLevels  = 4

	financialQuarters = 12
	earningsHistory   = 20

	activePlanText       = "已有计划，不出新计划"
	earningsText         = "财报临近，不出计划"
	noBarText            = "缺日线：%s 当天没有这只股票的日线"
	backgroundFailedText = "背景数据读取失败（%s），背景从略"
)

// OutcomeText are the words of a signal's outcome (the interface contract).
var OutcomeText = map[string]string{
	"planned": "已出计划", "vetoed": "已否决", "unknown": "无法判断", "active_plan": activePlanText,
	"earnings": earningsText, "unprocessed": "未处理",
}

var backgroundParts = []struct{ key, text string }{{"pe", "估值"}, {"earnings", "财报"}, {"industry", "行业"}}

// LevelJSON is one key level of a check-up.
type LevelJSON struct {
	Price string           `json:"price"`
	Kind  string           `json:"kind"`
	Text  string           `json:"text"`
	Date  *indicators.Date `json:"date"`
}

// Levels are the closest levels on each side of the close.
type Levels struct {
	Above []LevelJSON `json:"above"`
	Below []LevelJSON `json:"below"`
}

// SignalJSON is one signal of a check-up.
type SignalJSON struct {
	Kind  string         `json:"kind"`
	Text  string         `json:"text"`
	Stop  *string        `json:"stop"`
	Facts map[string]any `json:"facts"`
}

// PEBackground is the valuation.
type PEBackground struct {
	Status   string  `json:"status"` // ok / loss / no_data
	PE       *string `json:"pe"`
	Low      *string `json:"low"`
	High     *string `json:"high"`
	Position *string `json:"position"`
}

// Growth is one quarter's year-over-year change.
type Growth struct {
	Period       string  `json:"period"`
	RevenueYoY   *string `json:"revenue_yoy"`
	NetIncomeYoY *string `json:"net_income_yoy"`
}

// Gap is the jump after the last earnings day.
type Gap struct {
	Date      indicators.Date `json:"date"`
	Direction string          `json:"direction"`
	Pct       *string         `json:"pct"`
}

// EarningsBackground is the next earnings date, the growth and the last jump.
type EarningsBackground struct {
	NextDate   *indicators.Date `json:"next_date"`
	SessionsTo *int             `json:"sessions_to"`
	Growth     []Growth         `json:"growth"`
	LastGap    *Gap             `json:"last_gap"`
}

// IndustryBackground is the stock's industry and its strength against SPY.
type IndustryBackground struct {
	Group *string `json:"group"`
	Tier  string  `json:"tier"`
	RS20  *string `json:"rs20"`
	RS60  *string `json:"rs60"`
}

// Background is what surrounds the bars.
type Background struct {
	PE       PEBackground       `json:"pe"`
	Earnings EarningsBackground `json:"earnings"`
	Industry IndustryBackground `json:"industry"`
}

// Checkup is one stock's check-up, as stored in v3_checkups.body.
type Checkup struct {
	Ticker     string          `json:"ticker"`
	Role       string          `json:"role"` // watch / holding
	Session    indicators.Date `json:"session"`
	Status     string          `json:"status"` // ok / no_bar / insufficient
	Close      *string         `json:"close"`
	ATR        *string         `json:"atr"`
	Trend      string          `json:"trend"`
	TrendText  string          `json:"trend_text"`
	Reasons    []string        `json:"reasons"`
	Levels     Levels          `json:"levels"`
	Signals    []SignalJSON    `json:"signals"`
	Background Background      `json:"background"`
}

// SignalParams are the spec's defaults with the overrides of the config's v3.signals.
func SignalParams(cfg config.Assistant) (signals.Params, error) {
	return signals.Default().With(cfg.V3.Signals)
}

// Targets are the active watchlist ("watch") and the stocks with an open plan ("holding"); a holding wins.
func Targets(conn *gorm.DB) (map[string]string, error) {
	watched, err := repository.ActiveWatch(conn)
	if err != nil {
		return nil, err
	}
	open, err := repository.PlansByStatus(conn, []string{"open"}, 0)
	if err != nil {
		return nil, err
	}
	roles := map[string]string{}
	for _, item := range watched {
		roles[strings.ToUpper(item.Ticker)] = "watch"
	}
	for _, plan := range open {
		roles[strings.ToUpper(plan.Ticker)] = "holding"
	}
	return roles, nil
}

// guarded runs fn in its own savepoint: an error (a database error or a panic included) rolls back only what fn did.
func guarded(conn *gorm.DB, fn func(*gorm.DB) error) error {
	return conn.Transaction(func(tx *gorm.DB) (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("%v", r)
			}
		}()
		return fn(tx)
	})
}

// ratio is f"{Decimal(str(value)).quantize(places, ROUND_HALF_UP):f}".
func ratio(value decimal.Decimal, places int32) *string {
	text := indicators.QuantizedText(value, places, indicators.HalfUp)
	return &text
}

func ratioOf(value *indicators.Dec, places int32) *string {
	if value == nil {
		return nil
	}
	return ratio(value.D(), places)
}

func priceString(value *indicators.Dec) *string {
	if value == nil {
		return nil
	}
	d := value.D()
	text := indicators.PriceText(&d)
	return &text
}

// factJSON is one fact of a signal as _jsonable writes it: decimals to four places, dates as text.
func factJSON(value any) any {
	if d, ok := value.(decimal.Decimal); ok {
		return *ratio(d, 4)
	}
	return value
}

func signalJSON(signal signals.Signal) SignalJSON {
	facts := map[string]any{}
	for _, fact := range signal.Facts {
		facts[fact.Key] = factJSON(fact.Value)
	}
	return SignalJSON{Kind: signal.Kind, Text: signals.Text[signal.Kind], Stop: priceString(signal.Stop), Facts: facts}
}

func levelsJSON(levels checkup.Neighbours) Levels {
	side := func(found []checkup.Level) []LevelJSON {
		out := []LevelJSON{}
		for _, level := range found {
			price := level.Price.D()
			out = append(out, LevelJSON{Price: indicators.PriceText(&price), Kind: level.Kind,
				Text: checkup.LevelText[level.Kind], Date: level.Date})
		}
		return out
	}
	return Levels{Above: side(levels.Above), Below: side(levels.Below)}
}

func emptyPE() PEBackground             { return PEBackground{Status: "no_data"} }
func emptyEarnings() EarningsBackground { return EarningsBackground{Growth: []Growth{}} }
func emptyIndustry() IndustryBackground { return IndustryBackground{Tier: "insufficient"} }

// quarters is the derived quarterly series; empty when there is none.
func quarters(conn *gorm.DB, ticker string, cutoff time.Time) ([]indicators.Quarter, error) {
	id, err := identity.StockID(ticker)
	if err != nil {
		return nil, nil // no identity, no filings: an empty series
	}
	payloads, err := repository.Observations(conn, id, "financials", cutoff)
	if err != nil {
		return nil, err
	}
	observations, err := observationsOf(payloads)
	if err != nil {
		return nil, err
	}
	return indicators.FinancialSeries(observations, financialQuarters), nil
}

func peBackground(series []indicators.Quarter, bars []indicators.Bar) PEBackground {
	if len(bars) == 0 || len(series) == 0 {
		return emptyPE()
	}
	current := checkup.TTMPE(series, bars[len(bars)-1].Close)
	out := PEBackground{Status: current.Status, PE: ratioOf(current.PE, 1)}
	if current.Status == "ok" {
		if spread := checkup.PERange(series, bars); spread != nil {
			out.Low, out.High = ratioOf(&spread.Low, 1), ratioOf(&spread.High, 1)
			out.Position = ratioOf(&spread.Position, 2)
		}
	}
	return out
}

// lastGap is the jump after the last earnings day, only when a stored answer names that day and its bars are there:
// the larger of the open against the day before's close and the next open against the earnings day's close.
func lastGap(conn *gorm.DB, ticker string, bars []indicators.Bar, asOf AsOf) (*Gap, error) {
	history, err := repository.EarningsHistory(conn, ticker, asOf.Cutoff, earningsHistory)
	if err != nil {
		return nil, err
	}
	var day *time.Time
	for _, row := range history {
		if row.Status == "known" && row.Date != nil && row.Date.Before(asOf.Session) && (day == nil || row.Date.After(*day)) {
			day = row.Date
		}
	}
	if day == nil {
		return nil, nil
	}
	index := slices.IndexFunc(bars, func(b indicators.Bar) bool { return b.Date.Equal(*day) })
	if index <= 0 {
		return nil, nil
	}
	jump := func(open, close decimal.Decimal) decimal.Decimal {
		return indicators.Sub(indicators.Div(open, close), indicators.Int(1))
	}
	largest := jump(bars[index].Open, bars[index-1].Close)
	if index+1 < len(bars) {
		if next := jump(bars[index+1].Open, bars[index].Close); next.Abs().GreaterThan(largest.Abs()) {
			largest = next
		}
	}
	if largest.IsZero() {
		return nil, nil
	}
	direction := "down"
	if largest.Sign() > 0 {
		direction = "up"
	}
	return &Gap{Date: indicators.Date(*day), Direction: direction, Pct: ratio(largest.Abs(), 4)}, nil
}

func earningsBackground(conn *gorm.DB, ticker string, bars []indicators.Bar, series []indicators.Quarter,
	asOf AsOf) (EarningsBackground, error) {
	out := emptyEarnings()
	row, err := repository.LatestEarnings(conn, ticker, asOf.Cutoff)
	if err != nil {
		return out, err
	}
	if row != nil && row.Status == "known" && row.Date != nil && !row.Date.Before(asOf.Session) {
		next := indicators.Date(*row.Date)
		sessions := 0
		if !row.Date.Equal(asOf.Session) {
			sessions = len(calendar.TradingDaysBetween(calendar.AddTradingDays(asOf.Session, 1), *row.Date))
		}
		out.NextDate, out.SessionsTo = &next, &sessions
	}
	for _, item := range checkup.YoYGrowth(series) {
		out.Growth = append(out.Growth, Growth{Period: item.Period, RevenueYoY: ratioOf(item.RevenueYoY, 4),
			NetIncomeYoY: ratioOf(item.NetIncomeYoY, 4)})
	}
	out.LastGap, err = lastGap(conn, ticker, bars, asOf)
	return out, err
}

func industryBackground(conn *gorm.DB, ticker string, bars, spy []indicators.Bar, industry map[string]*Industry,
	asOf AsOf) (IndustryBackground, error) {
	out := emptyIndustry()
	sectors, err := repository.Sectors(conn, []string{ticker}, asOf.Cutoff)
	if err != nil {
		return out, err
	}
	out.Group = sectors[ticker].Group
	if out.Group != nil && *out.Group != "" {
		if row := industry[*out.Group]; row != nil && row.Tier != "" {
			out.Tier = row.Tier
		}
	}
	if len(bars) > 0 && len(spy) > 0 {
		if strength := indicators.SectorStrength(bars, spy, asOf.Session); strength != nil {
			out.RS20 = ratio(indicators.FromFloat(strength.RS20), 4)
			out.RS60 = ratio(indicators.FromFloat(strength.RS60), 4)
		}
	}
	return out, nil
}

// background is the valuation, earnings and industry of a stock, and the parts that failed. Each part is isolated: a
// failing one is empty, the others and the check-up itself go on.
func background(conn *gorm.DB, ticker string, bars, spy []indicators.Bar, industry map[string]*Industry,
	asOf AsOf) (Background, []string) {
	failed := map[string]bool{}
	part := func(key string, fn func(*gorm.DB) error) bool {
		if err := guarded(conn, fn); err != nil {
			slog.Warn("background part failed", "part", key, "ticker", ticker, "error", err)
			failed[key] = true
			return false
		}
		return true
	}
	out := Background{PE: emptyPE(), Earnings: emptyEarnings(), Industry: emptyIndustry()}
	var series []indicators.Quarter
	part("pe", func(tx *gorm.DB) (err error) {
		series, err = quarters(tx, ticker, asOf.Cutoff)
		return err
	})
	var pe PEBackground
	if part("pe", func(*gorm.DB) error { pe = peBackground(series, bars); return nil }) {
		out.PE = pe
	}
	var earnings EarningsBackground
	if part("earnings", func(tx *gorm.DB) (err error) {
		earnings, err = earningsBackground(tx, ticker, bars, series, asOf)
		return err
	}) {
		out.Earnings = earnings
	}
	var group IndustryBackground
	if part("industry", func(tx *gorm.DB) (err error) {
		group, err = industryBackground(tx, ticker, bars, spy, industry, asOf)
		return err
	}) {
		out.Industry = group
	}
	var names []string
	for _, p := range backgroundParts {
		if failed[p.key] {
			names = append(names, p.text)
		}
	}
	return out, names
}

func failedReasons(failed []string) []string {
	if len(failed) == 0 {
		return nil
	}
	return []string{fmt.Sprintf(backgroundFailedText, strings.Join(failed, "、"))}
}

func emptyCheckup(ticker, role string, session time.Time, status, reason string, bg Background) Checkup {
	return Checkup{Ticker: ticker, Role: role, Session: indicators.Date(session), Status: status, Trend: "insufficient",
		TrendText: checkup.TrendText["insufficient"], Reasons: []string{reason},
		Levels: Levels{Above: []LevelJSON{}, Below: []LevelJSON{}}, Signals: []SignalJSON{}, Background: bg}
}

// blocked says why a buy signal of this stock gets no plan: "active_plan" when it has a pending or open plan,
// "earnings" when earnings fall in the plan's validity window, "" when nothing stops a plan.
func blocked(conn *gorm.DB, ticker string, asOf AsOf) (string, error) {
	plan, err := repository.ActivePlan(conn, ticker)
	if err != nil || plan != nil {
		return "active_plan", err
	}
	from, until := planrules.Validity(asOf.Session, asOf.Config.V3.ValidSessions)
	row, err := repository.LatestEarnings(conn, ticker, asOf.Cutoff)
	if err != nil {
		return "", err
	}
	var answer *planrules.Earnings
	if row != nil {
		answer = &planrules.Earnings{Status: row.Status, Date: row.Date}
	}
	invalid, _ := planrules.EarningsFlags(answer, asOf.Session, from, until)
	if slices.Contains(invalid, "earnings_in_validity") {
		return "earnings", nil
	}
	return "", nil
}

// noPlanReason is the sentence for a buy signal that gets no plan, "" when there is none. Once the day's signal is
// stored its outcome decides, so a plan saved from the signal does not turn a later check-up into 「已有计划」; before it
// is stored the rule that will preset the outcome is applied.
func noPlanReason(conn *gorm.DB, ticker string, asOf AsOf) (string, error) {
	stored, err := repository.SignalsOn(conn, asOf.Session)
	if err != nil {
		return "", err
	}
	for _, row := range stored {
		if row.Ticker != ticker || !slices.Contains(signals.BuyKinds, row.Kind) {
			continue
		}
		if row.Outcome != nil && (*row.Outcome == "active_plan" || *row.Outcome == "earnings") {
			return OutcomeText[*row.Outcome], nil
		}
		return "", nil
	}
	outcome, err := blocked(conn, ticker, asOf)
	return OutcomeText[outcome], err
}

// CheckupFor is one stock's check-up. Missing the session's bar gives "no_bar", too little history "insufficient";
// neither is an error.
func CheckupFor(conn *gorm.DB, ticker, role string, asOf AsOf, industry map[string]*Industry,
	spy []indicators.Bar) (Checkup, error) {
	ticker = strings.ToUpper(ticker)
	bars, err := repository.Bars(conn, ticker, asOf.Session, asOf.Cutoff, checkupBars)
	if err != nil {
		return Checkup{}, err
	}
	around, failed := background(conn, ticker, bars, spy, industry, asOf)
	if len(bars) == 0 || !bars[len(bars)-1].Date.Equal(asOf.Session) {
		out := emptyCheckup(ticker, role, asOf.Session, "no_bar",
			fmt.Sprintf(noBarText, asOf.Session.Format(time.DateOnly)), around)
		out.Reasons = append(out.Reasons, failedReasons(failed)...)
		return out, nil
	}
	params, err := SignalParams(asOf.Config)
	if err != nil {
		return Checkup{}, err
	}
	result := checkup.Run(bars, params)
	if result.Close == nil {
		return Checkup{}, errors.New("check-up without a close")
	}
	reasons := append([]string{}, result.Reasons...)
	if slices.ContainsFunc(result.Signals, func(s signals.Signal) bool { return slices.Contains(signals.BuyKinds, s.Kind) }) {
		why, err := noPlanReason(conn, ticker, asOf)
		if err != nil {
			return Checkup{}, err
		}
		if why != "" {
			reasons = append(reasons, why) // the check-up says why this signal gets no plan
		}
	}
	found := []SignalJSON{}
	for _, signal := range result.Signals {
		found = append(found, signalJSON(signal))
	}
	return Checkup{Ticker: ticker, Role: role, Session: indicators.Date(asOf.Session), Status: result.Status,
		Close: priceString(result.Close), ATR: priceString(result.ATR), Trend: result.Trend,
		TrendText: checkup.TrendText[result.Trend], Reasons: append(reasons, failedReasons(failed)...),
		Levels: levelsJSON(checkup.Nearest(result.Levels, result.Close.D(), nearLevels)), Signals: found,
		Background: around}, nil
}

// BenchmarkBars are the benchmark's bars a check-up measures the industry against.
func BenchmarkBars(conn *gorm.DB, asOf AsOf) ([]indicators.Bar, error) {
	return repository.Bars(conn, benchmark, asOf.Session, asOf.Cutoff, spyBars)
}

// RunIndustry is the industry table of the session's latest run, empty when there is none.
func RunIndustry(conn *gorm.DB, session time.Time) (map[string]*Industry, error) {
	run, err := repository.LatestRun(conn, &session)
	if err != nil || run == nil || len(run.Factors) == 0 {
		return map[string]*Industry{}, err
	}
	var factors struct {
		Industry map[string]*Industry `json:"industry"`
	}
	if err := json.Unmarshal(run.Factors, &factors); err != nil {
		return nil, fmt.Errorf("factors of the run: %w", err)
	}
	if factors.Industry == nil {
		factors.Industry = map[string]*Industry{}
	}
	return factors.Industry, nil
}

// BuildCheckups is the check-up of every target, by ticker. One stock failing leaves its own row (status
// "insufficient" with the reason) and does not touch the others.
func BuildCheckups(conn *gorm.DB, asOf AsOf, industry map[string]*Industry) ([]Checkup, error) {
	spy, err := BenchmarkBars(conn, asOf)
	if err != nil {
		return nil, err
	}
	roles, err := Targets(conn)
	if err != nil {
		return nil, err
	}
	rows := []Checkup{}
	for _, ticker := range slices.Sorted(maps.Keys(roles)) {
		var row Checkup
		err := guarded(conn, func(tx *gorm.DB) (err error) {
			row, err = CheckupFor(tx, ticker, roles[ticker], asOf, industry, spy)
			return err
		})
		if err != nil {
			slog.Warn("check-up failed", "ticker", ticker, "error", err)
			message := []rune(err.Error())
			row = emptyCheckup(ticker, roles[ticker], asOf.Session, "insufficient",
				"体检出错："+string(message[:min(len(message), 200)]),
				Background{PE: emptyPE(), Earnings: emptyEarnings(), Industry: emptyIndustry()})
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func optionalDecimal(text *string) (*decimal.Decimal, error) {
	if text == nil {
		return nil, nil
	}
	d, err := decimal.NewFromString(*text)
	return &d, err
}

// RecordSignals stores the day's signals (buy signals of every stock, holding signals of holdings) and presets the
// outcome of a buy signal that cannot become a plan; the rest stay open for the agent. A signal already stored keeps
// its row. Each stock is written in its own savepoint, so one failing stock cannot take the others (or the plan review
// in the same transaction) with it. It returns the signal rows of the session.
func RecordSignals(conn *gorm.DB, asOf AsOf, rows []Checkup) ([]model.Signal, error) {
	saved := []model.Signal{}
	for _, row := range rows {
		if row.Status != "ok" {
			continue
		}
		ticker := strings.ToUpper(row.Ticker)
		var stored []model.Signal
		err := guarded(conn, func(tx *gorm.DB) error {
			var records []model.Signal
			for _, signal := range row.Signals {
				if slices.Contains(signals.HoldKinds, signal.Kind) && row.Role != "holding" {
					continue
				}
				close, err := optionalDecimal(row.Close)
				if err != nil || close == nil {
					return errors.Join(errors.New("a signal without a close"), err)
				}
				stop, err := optionalDecimal(signal.Stop)
				if err != nil {
					return err
				}
				record := model.Signal{Ticker: ticker, Session: row.Session.T(), Kind: signal.Kind, Close: *close, Stop: stop}
				if slices.Contains(signals.BuyKinds, signal.Kind) {
					outcome, err := blocked(tx, ticker, asOf)
					if err != nil {
						return err
					}
					if outcome != "" {
						reason := OutcomeText[outcome]
						record.Outcome, record.OutcomeReason = &outcome, &reason
					}
				}
				records = append(records, record)
			}
			var err error
			stored, err = repository.InsertSignals(tx, records)
			return err
		})
		if err != nil {
			slog.Warn("recording signals failed", "ticker", ticker, "error", err)
			continue
		}
		for _, item := range stored {
			if item.Session.Equal(asOf.Session) {
				saved = append(saved, item)
			}
		}
	}
	return saved, nil
}

const returnPlaces = 6

// FillReturns scores the stored signals whose later bar is now there: the close that many trading days after the
// signal over the signal day's close, minus one. A bar not there yet (or missing) is left for a later run. One stock
// is filled in one savepoint. It returns the number of returns filled.
func FillReturns(conn *gorm.DB, asOf AsOf) (int, error) {
	pending, err := repository.PendingReturns(conn)
	if err != nil {
		return 0, err
	}
	byTicker := map[string][]model.Signal{}
	var order []string
	for _, signal := range pending {
		if byTicker[signal.Ticker] == nil {
			order = append(order, signal.Ticker)
		}
		byTicker[signal.Ticker] = append(byTicker[signal.Ticker], signal)
	}
	filled := 0
	for _, ticker := range order {
		count := 0
		err := guarded(conn, func(tx *gorm.DB) error {
			bars, err := repository.Bars(tx, ticker, asOf.Session, asOf.Cutoff, returnBars)
			if err != nil {
				return err
			}
			closes := map[string]decimal.Decimal{}
			for _, bar := range bars {
				closes[bar.Date.Format(time.DateOnly)] = bar.Close
			}
			for _, signal := range byTicker[ticker] {
				base, found := closes[signal.Session.Format(time.DateOnly)] // the same basis as the later day
				if !found {
					base = signal.Close
				}
				if base.Sign() <= 0 {
					continue
				}
				for _, horizon := range asOf.Config.V3.SignalHorizons {
					have, known := map[int]*decimal.Decimal{5: signal.Ret5, 10: signal.Ret10, 20: signal.Ret20}[horizon]
					if !known {
						return fmt.Errorf("horizon must be one of [5, 10, 20], got %d", horizon)
					}
					if have != nil {
						continue
					}
					day := calendar.AddTradingDays(signal.Session, horizon)
					later, found := closes[day.Format(time.DateOnly)]
					if day.After(asOf.Session) || !found {
						continue
					}
					value := indicators.HalfEven(indicators.Sub(indicators.Div(later, base), indicators.Int(1)), returnPlaces)
					if err := repository.SetReturn(tx, signal.ID, horizon, value); err != nil {
						return err
					}
					count++
				}
			}
			return nil
		})
		if err != nil {
			slog.Warn("filling returns failed", "ticker", ticker, "error", err)
			continue
		}
		filled += count
	}
	return filled, nil
}
