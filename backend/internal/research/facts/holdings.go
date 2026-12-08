package facts

// The holdings rows and each holding's next operation (facts/holdings.py, view.plan_actions).

import (
	"cmp"
	"errors"
	"slices"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	ledgers "github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	planrules "github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/research/facts/brief"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

// noStopText is shown for a recorded position that has no stop yet.
const noStopText = "缺日线，未能给出止损"

// actionOrder: unresolved stop, sell instructions, target sales, missing bar, stop order; "keep holding" last.
var actionOrder = map[string]int{"stop_hit_unresolved": 0, "sell_next_open": 1, "target_sell": 2, "unchecked": 3,
	"stop_order": 4}

func byTicker(trades []model.Trade) map[string][]model.Trade {
	out := map[string][]model.Trade{}
	for _, t := range trades {
		out[t.Ticker] = append(out[t.Ticker], t)
	}
	return out
}

// planActions is every open position's operation for the next session, "keep holding" included, in rule order.
func planActions(conn *gorm.DB, asOf AsOf) ([]brief.Action, error) {
	trades, err := repository.Trades(conn, "")
	if err != nil {
		return nil, err
	}
	held := byTicker(trades)
	plans, err := repository.PlansByStatus(conn, []string{"open"}, 0)
	if err != nil {
		return nil, err
	}
	actions := []brief.Action{}
	for _, plan := range plans {
		if held[plan.Ticker] == nil {
			continue
		}
		splits, err := splitsOf(conn, plan.Ticker, asOf.Cutoff)
		if err != nil {
			return nil, err
		}
		book, err := ledgers.Build(execTrades(held[plan.Ticker]), splits)
		var broken *ledgers.PositionError
		if errors.As(err, &broken) {
			continue // a holding that cannot be computed has no operation
		}
		if err != nil {
			return nil, err
		}
		if book.Position == nil {
			continue
		}
		bars, err := repository.Bars(conn, plan.Ticker, asOf.Session, asOf.Cutoff, viewBars)
		if err != nil {
			return nil, err
		}
		unchecked := len(bars) == 0 || !bars[len(bars)-1].Date.Equal(asOf.Session)
		action := planrules.Action{Kind: "unchecked", Text: noStopText}
		if plan.Stop != nil {
			// the stop shown is to the cent: a stored 98.000000 reads 98.00
			shown := execPlan(plan)
			stop := basis.Cent(*plan.Stop)
			shown.Stop = &stop
			if plan.ConfirmedStopOrder != nil {
				confirmed := basis.Cent(*plan.ConfirmedStopOrder)
				shown.ConfirmedStopOrder = &confirmed
			}
			action = planrules.NextAction(shown, &book.Position.Quantity, unchecked)
		}
		row := brief.Action{PlanID: plan.ID, Ticker: plan.Ticker, Kind: action.Kind, Text: action.Text, Stop: decimalOf(action.Stop),
			Quantity: book.Position.Quantity, Reason: action.Reason, StaleQuantity: plan.StopQuantityStale}
		if action.Kind == "target_sell" {
			row.SellQuantity = plan.SellQuantity
		}
		actions = append(actions, row)
	}
	order := func(a brief.Action) int {
		if n, ok := actionOrder[a.Kind]; ok {
			return n
		}
		return len(actionOrder)
	}
	slices.SortStableFunc(actions, func(a, b brief.Action) int { return cmp.Compare(order(a), order(b)) })
	return actions, nil
}

func actionsByTicker(actions []brief.Action) map[string]*brief.NextAction {
	out := map[string]*brief.NextAction{}
	for _, a := range actions {
		out[a.Ticker] = &brief.NextAction{Kind: a.Kind, Text: a.Text, Stop: a.Stop, Reason: a.Reason,
			SellQuantity: a.SellQuantity, StaleQuantity: a.StaleQuantity}
	}
	return out
}

// ActionsByTicker is the operation of each holding row.
func ActionsByTicker(conn *gorm.DB, asOf AsOf) (map[string]*brief.NextAction, error) {
	actions, err := planActions(conn, asOf)
	return actionsByTicker(actions), err
}

func stopOrderStatus(plan *model.Plan) string {
	if plan == nil || plan.ConfirmedStopOrder == nil {
		return "none"
	}
	if plan.Stop != nil && plan.ConfirmedStopOrder.LessThan(*plan.Stop) {
		return "needs_raise"
	}
	return "confirmed"
}

// HoldingsView is one row per open position, by ticker; a fully sold stock drops out and a sell beyond the position
// marks that stock position_invalid without touching the rest. plans maps a ticker to its active plan.
func HoldingsView(conn *gorm.DB, asOf AsOf, plans map[string]model.Plan,
	actions map[string]*brief.NextAction) ([]brief.Holding, error) {
	in, err := readLedgerInputs(conn, asOf)
	if err != nil {
		return nil, err
	}
	return holdingRows(in, plans, actions)
}

func holdingRows(in ledgerInputs, plans map[string]model.Plan,
	actions map[string]*brief.NextAction) ([]brief.Holding, error) {
	held := byTicker(in.trades)
	rows := []brief.Holding{}
	for _, ticker := range in.tickers {
		book, err := ledgers.Build(execTrades(held[ticker]), in.splits[ticker])
		var broken *ledgers.PositionError
		if errors.As(err, &broken) {
			rows = append(rows, brief.Holding{Ticker: ticker, Error: "position_invalid"})
			continue
		}
		if err != nil {
			return nil, err
		}
		if book.Position == nil {
			continue
		}
		quantity, cost := book.Position.Quantity, book.Position.AvgCost
		row := brief.Holding{Ticker: ticker, Quantity: &quantity, AvgCost: &cost, NextAction: actions[ticker],
			StopOrderStatus: "none"}
		var plan *model.Plan
		if found, ok := plans[ticker]; ok {
			plan = &found
			row.Stop, row.PlanID, row.Kind, row.Trailing = plan.Stop, &plan.ID, &plan.Kind, plan.Trailing
			row.StopOrderStatus = stopOrderStatus(plan)
		}
		if close, ok := in.closes[ticker]; ok {
			last, average := indicators.Float(close), indicators.Float(cost)
			pnl := last/average - 1
			unrealized := indicators.Float(quantity) * (last - average)
			row.LastClose, row.PnLPct, row.UnrealizedPnL = &last, &pnl, &unrealized
			if row.Stop != nil {
				toStop := (last - indicators.Float(*row.Stop)) / last
				row.ToStopPct = &toStop
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func decimalOf(d *basis.Dec) *decimal.Decimal {
	if d == nil {
		return nil
	}
	v := d.Decimal()
	return &v
}

// sum is the total of the values that are there.
func sum(values []*decimal.Decimal) decimal.Decimal {
	total := indicators.Zero
	for _, v := range values {
		if v != nil {
			total = indicators.Add(total, *v)
		}
	}
	return total
}

// Holds reports whether the ledger shows an open position in the stock. A ledger that cannot be computed shows none, as
// watchlist_remove reads it.
func Holds(conn *gorm.DB, ticker string, cutoff time.Time) (bool, error) {
	trades, err := repository.Trades(conn, ticker)
	if err != nil {
		return false, err
	}
	splits, err := splitsOf(conn, ticker, cutoff)
	if err != nil {
		return false, err
	}
	book, err := ledgers.Build(execTrades(trades), splits)
	var broken *ledgers.PositionError
	if errors.As(err, &broken) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return book.Position != nil, nil
}
