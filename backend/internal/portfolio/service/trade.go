package service

// toolsurface.chat.record_trade: a confirmed trade and the plan line it moves.

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/checkup"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/domain/swings"
	"github.com/boreasward/Bearing/backend/internal/domain/targets"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

const (
	adoptedThesis         = "补录持仓，没有入场论点"
	legacyMaxHoldSessions = 20 // v3_plans.max_hold_sessions is still NOT NULL; nothing sells on it
)

var (
	tickerPattern = regexp.MustCompile(`^[A-Z][A-Z0-9.\-]{0,9}$`)
	sideText      = map[string]string{"buy": "买入", "sell": "卖出"}
	exitText      = map[string]string{
		"initial_stop": "初始止损", "trailing_stop": "移动止损", "max_hold": "持有到期", "thesis_broken": "论点失效",
		"trend_broken": "趋势破坏", "manual": "用户自行卖出",
	}
)

// StopOrder is the stop order the user should have at the broker after a buy.
type StopOrder struct {
	Price    basis.Dec `json:"price"`
	Quantity basis.Dec `json:"quantity"`
}

// OverCap is the exposure a buy left above the total cap.
type OverCap struct {
	Pct basis.Dec `json:"pct"`
	Cap basis.Dec `json:"cap"`
}

// Traded is the answer of record_trade.
type Traded struct {
	Trade             model.Trade   `json:"trade"`
	Plan              *PlanView     `json:"plan"`
	StopOrder         *StopOrder    `json:"stop_order"`
	Outcome           *plan.Outcome `json:"outcome"`
	OverCap           *OverCap      `json:"over_cap"`
	StopOrderQuantity *basis.Dec    `json:"stop_order_quantity"`
}

type tradeArgs struct {
	repository.NewTrade
	confirmed bool
	// unknownPlan is a plan_id no bigint can hold: no plan has it, which is said where a plan is looked up
	unknownPlan string
}

// tradeArguments checks the arguments in the order record_trade checks them.
func tradeArguments(body pyapi.Object) (out tradeArgs, err error) {
	ticker, _ := stringArg(body, "ticker")
	out.Ticker = identity.NormalizeTicker(ticker)
	if !tickerPattern.MatchString(out.Ticker) {
		return out, refused("invalid_ticker")
	}
	out.Side, _ = stringArg(body, "side")
	if sideText[out.Side] == "" {
		return out, badArgument("side 必须是 buy 或 sell")
	}
	if out.Quantity, err = positiveArg(body, "quantity"); err != nil {
		return out, err
	}
	if out.Price, err = positiveArg(body, "price"); err != nil {
		return out, err
	}
	out.Fee = basis.Zero()
	if body.Has("fee") {
		if out.Fee, err = decimalArg(body, "fee"); err != nil {
			return out, err
		}
		if out.Fee.Sign() < 0 {
			return out, badArgument("fee 必须大于零")
		}
	}
	if out.RequestID, err = textArg(body, "request_id"); err != nil {
		return out, err
	}
	if out.confirmed, err = confirmedArg(body); err != nil {
		return out, err
	}
	if out.Note, err = noteArg(body, "note"); err != nil {
		return out, err
	}
	if out.ExecutedAt, err = instantArg(body, "executed_at"); err != nil {
		return out, err
	}
	if body.Decoded("plan_id") != nil {
		id, ok := pyapi.Int(body.Raw("plan_id"))
		if !ok {
			return out, badArgument("plan_id 必须是整数")
		}
		if id.IsInt64() {
			value := id.Int64()
			out.PlanID = &value
		} else {
			out.unknownPlan = id.String()
		}
	}
	return out, nil
}

// positions is the FIFO result over the trades; an impossible history is the caller's refusal.
func positions(trades []account.Trade, splits []basis.Split, refusal string) (account.Book, error) {
	built, err := account.Build(trades, splits)
	var position *account.PositionError
	if errors.As(err, &position) {
		return built, refused(refusal + position.Message)
	}
	return built, err
}

// RecordTrade is record_trade: a buy links, adopts or adds to a plan, a sell moves it towards closing.
func RecordTrade(db *gorm.DB, env Env, body pyapi.Object) (any, error) {
	args, err := tradeArguments(body)
	if err != nil {
		return nil, err
	}
	if !args.confirmed {
		return preview(fmt.Sprintf("将记录成交：%s %s %s 股，价格 %s，时间 %s。确认后写入。", args.Ticker, sideText[args.Side],
			basis.PyString(args.Quantity), basis.PyString(args.Price), basis.Isoformat(args.ExecutedAt)))
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		replayed, err := repository.TradeByRequest(tx, args.RequestID)
		if err != nil {
			return nil, err
		}
		if replayed != nil { // the same request again: the row it wrote, without moving the plan line twice
			return respond(tx, env, *replayed, false)
		}
		if args.unknownPlan != "" {
			return nil, badArgument("plan_id " + args.unknownPlan + " 不存在")
		}
		if args.PlanID != nil {
			linked, err := repository.Plan(tx, *args.PlanID)
			if err != nil {
				return nil, err
			}
			if linked == nil {
				return nil, badArgument("plan_id " + strconv.FormatInt(*args.PlanID, 10) + " 不存在")
			}
			if linked.Ticker != args.Ticker {
				return nil, refused(fmt.Sprintf("plan_ticker_mismatch: plan_id %d 属于 %s，与成交标的 %s 不符",
					*args.PlanID, linked.Ticker, args.Ticker))
			}
		}
		// the new trade is tried against the FIFO book first: selling more than is held writes nothing
		trades, err := repository.Trades(tx, args.Ticker)
		if err != nil {
			return nil, err
		}
		splits, err := repository.SplitEvents(tx, args.Ticker, env.CutoffAt)
		if err != nil {
			return nil, err
		}
		if !account.Datable(args.ExecutedAt) { // positions.build overflows on it; a failure, not a refusal
			return nil, errors.New("date value out of range")
		}
		trial := append(DomainTrades(trades), account.Trade{
			ID: "None", Ticker: args.Ticker, Side: args.Side, Quantity: args.Quantity, Price: args.Price, Fee: args.Fee,
			ExecutedAt: args.ExecutedAt,
		})
		if _, err := positions(trial, splits, "position_invalid: "); err != nil {
			return nil, err
		}
		recorded, err := repository.InsertTrade(tx, args.NewTrade)
		if err != nil {
			return nil, err
		}
		return respond(tx, env, recorded, true)
	})
}

// respond is _respond: it moves the plan line (only for a newly recorded trade) and says what the user has to do.
func respond(tx *gorm.DB, env Env, trade model.Trade, transition bool) (any, error) {
	active, err := repository.ActivePlan(tx, trade.Ticker)
	if err != nil {
		return nil, err
	}
	rows, err := repository.Trades(tx, trade.Ticker)
	if err != nil {
		return nil, err
	}
	splits, err := repository.SplitEvents(tx, trade.Ticker, env.CutoffAt)
	if err != nil {
		return nil, err
	}
	built, err := positions(DomainTrades(rows), splits, "")
	if err != nil {
		return nil, err
	}
	out := Traded{Trade: trade}
	switch {
	case transition && trade.Side == "buy":
		if active, err = bought(tx, env, active, trade, built); err != nil {
			return nil, err
		}
		if out.OverCap, err = recordOverCap(tx, env, trade, active.ID); err != nil {
			return nil, err
		}
	case transition && trade.Side == "sell" && active != nil:
		if err := note(tx, env, active.ID, "sold", "卖出 "+trade.Quantity.String()+" 股 @ "+trade.Price.String(), nil, trade.RequestID); err != nil {
			return nil, err
		}
		switch {
		case active.Status != "open":
		case built.Position == nil:
			if active, out.Outcome, err = closePlan(tx, env, *active, built, DomainTrades(rows), trade.RequestID); err != nil {
				return nil, err
			}
		default:
			if active, out.StopOrderQuantity, err = partialSell(tx, env, *active, trade, built.Position.Quantity); err != nil {
				return nil, err
			}
		}
	}
	out.Plan = planViewOf(active)
	if trade.Side == "buy" && active != nil && active.Stop != nil && built.Position != nil {
		out.StopOrder = &StopOrder{Price: *active.Stop, Quantity: basis.D(built.Position.Quantity)}
	}
	return out, nil
}

// note appends a change record the user's trade caused.
func note(tx *gorm.DB, env Env, planID int64, event, reason string, after object, requestID string) error {
	if after == nil {
		after = object{}
	}
	_, err := addEvent(tx, env, planID, event, reason, object{}, after, requestID)
	return err
}

// bought moves the plan line for a buy: adopt when there is no valid plan, open a pending one, add to an open one.
func bought(tx *gorm.DB, env Env, active *model.Plan, trade model.Trade, built account.Book) (*model.Plan, error) {
	switch {
	case active == nil:
		if built.Position == nil {
			return nil, fmt.Errorf("trade %d is a buy that left no position", trade.ID)
		}
		return adopt(tx, env, trade.Ticker, trade.RequestID, built.Position.AvgCost)
	case active.Status == "pending":
		sentences := plan.Deviations(DomainPlan(*active), trade.Price.Decimal(), trade.Quantity.Decimal())
		updated, err := repository.UpdatePlan(tx, active.ID,
			repository.Field{Column: "status", Value: "open"},
			repository.Field{Column: "start_session", Value: basis.DateOf(trade.ExecutedAt.Time().In(calendar.NewYork()))},
			repository.Field{Column: "reviewed_through", Value: nil})
		if err != nil {
			return nil, err
		}
		if _, err := addEvent(tx, env, updated.ID, "bought", "买入 "+trade.Quantity.String()+" 股 @ "+trade.Price.String(),
			object{"status": "pending"}, object{"status": "open"}, trade.RequestID); err != nil {
			return nil, err
		}
		for _, sentence := range sentences {
			if err := note(tx, env, updated.ID, "deviation", sentence, nil, trade.RequestID); err != nil {
				return nil, err
			}
		}
		return &updated, nil
	}
	return active, note(tx, env, active.ID, "added", "加仓 "+trade.Quantity.String()+" 股 @ "+trade.Price.String(), nil, trade.RequestID)
}

// closePlan ends an open plan whose position is gone.
func closePlan(tx *gorm.DB, env Env, row model.Plan, built account.Book, trades []account.Trade, requestID string) (*model.Plan, *plan.Outcome, error) {
	outcome, stored, err := closeOutcome(row, built.Closed, trades, env)
	if err != nil {
		return nil, nil, err
	}
	reason, known := exitText[outcome.ExitReason]
	if !known {
		reason = outcome.ExitReason
	}
	updated, err := repository.UpdatePlan(tx, row.ID,
		repository.Field{Column: "status", Value: "closed"},
		repository.Field{Column: "ended_session", Value: env.Session},
		repository.Field{Column: "end_reason", Value: reason},
		repository.Field{Column: "outcome", Value: stored})
	if err != nil {
		return nil, nil, err
	}
	_, err = addEvent(tx, env, row.ID, "closed", "已平仓："+reason, object{"status": "open"}, object{"status": "closed"}, requestID)
	return &updated, &outcome, err
}

// partialSell is _partial_sell: a target instruction loses the shares just sold, and a confirmed stop order now covers
// more shares than are held.
func partialSell(tx *gorm.DB, env Env, row model.Plan, trade model.Trade, remaining decimal.Decimal) (*model.Plan, *basis.Dec, error) {
	var fields []repository.Field
	if row.SellInstruction != nil && *row.SellInstruction == "target" && row.SellQuantity != nil {
		left := basis.Sub(row.SellQuantity.Decimal(), trade.Quantity.Decimal())
		if left.Sign() <= 0 { // the instruction and its quantity change together (a table constraint)
			fields = append(fields, repository.Field{Column: "sell_instruction", Value: nil},
				repository.Field{Column: "sell_quantity", Value: nil})
		} else {
			fields = append(fields, repository.Field{Column: "sell_quantity", Value: basis.PyString(left)})
		}
	}
	stale := row.ConfirmedStopOrder != nil
	if stale {
		fields = append(fields, repository.Field{Column: "stop_quantity_stale", Value: true})
	}
	if len(fields) > 0 {
		updated, err := repository.UpdatePlan(tx, row.ID, fields...)
		if err != nil {
			return nil, nil, err
		}
		row = updated
	}
	if !stale {
		return &row, nil, nil
	}
	err := note(tx, env, row.ID, "stop_quantity_stale", "止损单数量需改为 "+basis.QuantityValue(remaining).String()+" 股",
		object{"stop_quantity_stale": true, "quantity": planText(remaining)}, trade.RequestID)
	left := basis.D(remaining)
	return &row, &left, err
}

// recordOverCap records a deviation when the buy leaves the exposure above the cap: this trade at its price, the rest at
// the latest closes, over the ledger's equity.
func recordOverCap(tx *gorm.DB, env Env, trade model.Trade, planID int64) (*OverCap, error) {
	view, err := Account(tx, env)
	if err != nil || view.SizingSnapshot == nil {
		return nil, err
	}
	quantity, price := trade.Quantity.Decimal(), trade.Price.Decimal()
	others, prior := basis.Zero(), basis.Zero()
	for _, p := range view.Ledger.Positions {
		switch {
		case p.Ticker != trade.Ticker && p.MarketValue != nil:
			others = basis.Add(others, p.MarketValue.Decimal())
		case p.Ticker == trade.Ticker && p.LastClose != nil:
			prior = basis.Mul(basis.Sub(p.Quantity.Decimal(), quantity), p.LastClose.Decimal())
		}
	}
	equity := view.SizingSnapshot.Equity.Decimal()
	value := basis.Add(basis.Add(others, prior), basis.Mul(quantity, price))
	row := ComputeExposure(&equity, value, basis.MustParse(basis.PyFloatRepr(env.Cfg.Workbench.TotalCap)), false)
	if row.Pct == nil || row.Pct.Decimal().Cmp(row.Cap) <= 0 {
		return nil, nil
	}
	hundred := basis.FromInt(100)
	sentence := "买入后仓位占比 " + basis.Quantize(basis.Mul(row.Pct.Decimal(), hundred), -1, basis.HalfUp).String() +
		"%，高于上限 " + planText(basis.Mul(row.Cap, hundred)) + "%"
	err = note(tx, env, planID, "deviation", sentence,
		object{"exposure_pct": planText(row.Pct.Decimal()), "cap": planText(row.Cap)}, trade.RequestID)
	return &OverCap{Pct: *row.Pct, Cap: basis.D(row.Cap)}, err
}

// dailyBars are the bars the readings take, as stored.
func dailyBars(rows []model.Bar) ([]retrospect.Bar, error) {
	out := make([]retrospect.Bar, len(rows))
	for i, row := range rows {
		out[i] = retrospect.Bar{Date: row.PriceDate.Time(), Volume: row.Volume}
		for _, price := range []struct {
			into  *decimal.Decimal
			value decimal.Decimal
		}{{&out[i].Open, row.Open}, {&out[i].High, row.High}, {&out[i].Low, row.Low}, {&out[i].Close, row.Close}} {
			value, err := basis.CloseValue(price.value)
			if err != nil {
				return nil, err
			}
			*price.into = value
		}
	}
	return out, nil
}

// adopt is _adopt: an open plan for a buy that had none. The stop is 2 ATR under the latest close and the three targets
// follow the signal plans' rules, measured from the higher of the cost and the close; without 15 bars there are no
// levels. The opening buy's request id goes into the record, which is how the retrospect finds that trade.
func adopt(tx *gorm.DB, env Env, ticker, requestID string, avgCost decimal.Decimal) (*model.Plan, error) {
	rows, err := repository.ReadBars(tx, ticker, env.Session, env.CutoffAt, repository.BarLimit)
	if err != nil {
		return nil, err
	}
	bars, err := dailyBars(rows)
	if err != nil {
		return nil, err
	}
	validFrom, validUntil := plan.Validity(env.Session.Time(), env.Cfg.V3.ValidSessions)
	fields := repository.NewPlan{
		Session: env.Session, ValidFrom: basis.DateOf(validFrom), ValidUntil: basis.DateOf(validUntil), Ticker: ticker,
		Thesis: adoptedThesis, AgentSession: env.AgentSession, MaxHoldSessions: legacyMaxHoldSessions,
	}
	if err := adoptedLevels(env, bars, avgCost, &fields); err != nil {
		return nil, err
	}
	row, err := repository.InsertAdoptedPlan(tx, fields)
	if err != nil {
		return nil, err
	}
	record, err := newEvent(env, row.ID, "adopted", "没有有效计划的买入，补录为已买入持仓", object{}, object{"status": "open"}, requestID)
	if err != nil {
		return nil, err
	}
	record.Source = "host"
	_, err = repository.InsertEvent(tx, record)
	return &row, err
}

func adoptedLevels(env Env, bars []retrospect.Bar, avgCost decimal.Decimal, fields *repository.NewPlan) error {
	if len(bars) == 0 {
		return nil
	}
	history := indicatorBars(bars)
	atr := indicators.ATR14(history)
	if atr == nil || atr.Sign() <= 0 {
		return nil
	}
	params, err := signals.Default().With(env.Cfg.V3.Signals)
	if err != nil {
		return refused(err.Error())
	}
	var levels []targets.Level
	for _, level := range checkup.KeyLevels(history, swings.Find(history, params.SwingK), atr, params) {
		levels = append(levels, targets.Level{Price: level.Price.D(), Kind: level.Kind})
	}
	closing := bars[len(bars)-1].Close
	rules := plan.RuleLevels(closing, *atr)
	cost := closing
	if avgCost.Sign() > 0 {
		cost = avgCost
	}
	picked := targets.AdoptedTargets(cost, closing, rules.Stop, *atr, levels, checkup.LevelText)
	// a table constraint: the entry band lies below the first target
	entryHigh := decimal.Min(rules.EntryHigh, basis.Cent(basis.Sub(picked.Target1, basis.MustParse("0.01"))))
	text := func(d decimal.Decimal) *string {
		s := basis.PyString(d)
		return &s
	}
	sources, err := planJSON(picked.TargetSources)
	if err != nil {
		return err
	}
	fields.EntryLow, fields.EntryHigh = text(decimal.Min(rules.EntryLow, entryHigh)), text(entryHigh)
	fields.Stop, fields.Atr, fields.TargetSources = text(rules.Stop), text(*atr), &sources
	fields.Target1, fields.Target2, fields.Target3 = text(picked.Target1), text(picked.Target2), text(picked.Target3)
	return nil
}
