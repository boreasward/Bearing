package execport

// execution/positions.py: FIFO positions from recorded trades. Voided trades never count. Open lots are carried in the
// current split basis; buy fees raise cost, sell fees reduce proceeds pro rata to the matched quantity.

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
)

// PositionError is a ledger that sells more than it holds.
type PositionError struct{ message string }

func (e *PositionError) Error() string { return e.message }

// Trade is one recorded trade; VoidedAt is the time of its void record.
type Trade struct {
	ID         int64
	Ticker     string
	Side       string // buy / sell
	Quantity   decimal.Decimal
	Price      decimal.Decimal
	Fee        decimal.Decimal
	ExecutedAt time.Time
	PlanID     *int64
	VoidedAt   *time.Time
}

// ClosedLot is one matched sell.
type ClosedLot struct {
	BuyTradeID        int64
	SellTradeID       int64
	Quantity          decimal.Decimal
	EntryCostPerShare decimal.Decimal
	ExitPrice         decimal.Decimal
	OpenedAt          time.Time
	ClosedAt          time.Time
	RealizedPnL       decimal.Decimal
}

// Lot is one open buy.
type Lot struct {
	BuyTradeID   int64
	Quantity     decimal.Decimal
	CostPerShare decimal.Decimal
	OpenedAt     time.Time
}

// Position is the open holding.
type Position struct {
	Quantity decimal.Decimal
	AvgCost  decimal.Decimal
	OpenedAt time.Time
}

// Book is build()'s result; Position is nil without open lots.
type Book struct {
	Closed   []ClosedLot
	Open     []Lot
	Position *Position
}

// session is the New York date of the execution.
func (t Trade) session() time.Time { return calendar.Day(t.ExecutedAt.In(calendar.NewYork())) }

// orZero is Python's `x or 0`: a zero amount loses its decimals.
func orZero(d decimal.Decimal) decimal.Decimal {
	if d.IsZero() {
		return indicators.Zero
	}
	return d
}

// Build matches the trades first in, first out. Trades are processed by (executed_at, str(id)).
func Build(trades []Trade, splits []Split) (Book, error) {
	var live []Trade
	for _, t := range trades {
		if t.VoidedAt == nil {
			live = append(live, t)
		}
	}
	slices.SortStableFunc(live, func(a, b Trade) int {
		return cmp.Or(a.ExecutedAt.Compare(b.ExecutedAt),
			cmp.Compare(strconv.FormatInt(a.ID, 10), strconv.FormatInt(b.ID, 10)))
	})
	pending := slices.Clone(splits)
	slices.SortStableFunc(pending, func(a, b Split) int { return cmp.Or(a.Day.Compare(b.Day), a.Factor.Cmp(b.Factor)) })

	book := Book{Closed: []ClosedLot{}, Open: []Lot{}}
	var lots []Lot
	applySplits := func(through *time.Time) {
		for len(pending) > 0 && (through == nil || !pending[0].Day.After(*through)) {
			factor := pending[0].Factor
			pending = pending[1:]
			for i := range lots {
				lots[i].Quantity = indicators.Mul(lots[i].Quantity, factor)
				lots[i].CostPerShare = indicators.Div(lots[i].CostPerShare, factor)
			}
		}
	}
	held := func() decimal.Decimal {
		total := indicators.Zero
		for _, lot := range lots {
			total = indicators.Add(total, lot.Quantity)
		}
		return total
	}

	for _, t := range live {
		day := t.session()
		applySplits(&day)
		qty, price, fee := t.Quantity, t.Price, orZero(t.Fee)
		if t.Side == "buy" {
			cost := indicators.Div(indicators.Add(indicators.Mul(qty, price), fee), qty)
			lots = append(lots, Lot{BuyTradeID: t.ID, Quantity: qty, CostPerShare: cost, OpenedAt: t.ExecutedAt})
			continue
		}
		if qty.GreaterThan(held()) {
			return Book{}, &PositionError{fmt.Sprintf("sell %d exceeds the open position", t.ID)}
		}
		remaining := qty
		for remaining.Sign() > 0 {
			lot := &lots[0]
			matched := lot.Quantity
			if remaining.LessThan(matched) {
				matched = remaining
			}
			proceeds := indicators.Sub(indicators.Mul(matched, price),
				indicators.Div(indicators.Mul(fee, matched), qty))
			book.Closed = append(book.Closed, ClosedLot{BuyTradeID: lot.BuyTradeID, SellTradeID: t.ID, Quantity: matched,
				EntryCostPerShare: lot.CostPerShare, ExitPrice: price, OpenedAt: lot.OpenedAt, ClosedAt: t.ExecutedAt,
				RealizedPnL: indicators.Sub(proceeds, indicators.Mul(matched, lot.CostPerShare))})
			lot.Quantity = indicators.Sub(lot.Quantity, matched)
			remaining = indicators.Sub(remaining, matched)
			if lot.Quantity.IsZero() {
				lots = lots[1:]
			}
		}
	}
	applySplits(nil)

	if len(lots) == 0 {
		return book, nil
	}
	book.Open = lots
	cost := indicators.Zero
	for _, lot := range lots {
		cost = indicators.Add(cost, indicators.Mul(lot.Quantity, lot.CostPerShare))
	}
	quantity := held()
	book.Position = &Position{Quantity: quantity, AvgCost: indicators.Div(cost, quantity), OpenedAt: lots[0].OpenedAt}
	return book, nil
}
