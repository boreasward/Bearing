// Package account holds the account ledger's pure functions (execution/positions.py, execution/account.py; v3.1 spec §8):
// FIFO positions from recorded trades, cash by the §8.2 formula, equity, unrealized and realized profit, the sizing equity
// and reconciliation differences. No SQL here; amounts are Decimal.
package account

import (
	"fmt"
	"sort"
	"time"
	_ "time/tzdata" // the New York session date must not depend on the host having zoneinfo

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

var newYork = mustLocation("America/New_York")

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// Trade is a recorded trade. ID is the text of the row id (Python sorts equal execution times by str(id)).
type Trade struct {
	ID         string
	Ticker     string
	Side       string // "buy" or "sell"
	Quantity   decimal.Decimal
	Price      decimal.Decimal
	Fee        decimal.Decimal
	ExecutedAt time.Time
	VoidedAt   *time.Time
}

// Lot is an open buy lot, carried in the current split basis.
type Lot struct {
	BuyTradeID   string
	Quantity     decimal.Decimal
	CostPerShare decimal.Decimal
	OpenedAt     time.Time
}

// Closed is the matched part of a lot that a sell closed.
type Closed struct {
	BuyTradeID        string
	SellTradeID       string
	Quantity          decimal.Decimal
	EntryCostPerShare decimal.Decimal
	ExitPrice         decimal.Decimal
	OpenedAt          time.Time
	ClosedAt          time.Time
	RealizedPnl       decimal.Decimal
}

// Position is what is left: the quantity, the average cost and when the oldest lot was opened.
type Position struct {
	Quantity decimal.Decimal
	AvgCost  decimal.Decimal
	OpenedAt time.Time
}

// Book is the result of Build.
type Book struct {
	Closed   []Closed
	Open     []Lot
	Position *Position
}

// PositionError is returned when the trades cannot make a legal position (a sell larger than what is held).
type PositionError struct{ Message string }

func (e *PositionError) Error() string { return e.Message }

// zeroIfZero is `Decimal(t.get('fee') or 0)`: a zero fee, whatever its exponent, becomes Decimal(0).
func zeroIfZero(fee decimal.Decimal) decimal.Decimal {
	if fee.IsZero() {
		return basis.Zero()
	}
	return fee
}

// Datable reports whether Build can take the New York date of an instant as Python takes it: datetime has the years 1
// to 9999, and astimezone fails when either the UTC or the New York value is outside them.
func Datable(at time.Time) bool {
	for _, value := range []time.Time{at.UTC(), at.In(newYork)} {
		if year := value.Year(); year < 1 || year > 9999 {
			return false
		}
	}
	return true
}

func session(t Trade) time.Time { return t.ExecutedAt.In(newYork) }

// Build is positions.build: FIFO positions from the recorded trades; voided trades never count. All open lots are carried
// in the current split basis so the cost compares directly with split-adjusted closes. Buy fees raise the cost, sell fees
// reduce the proceeds pro rata to the matched quantity.
func Build(trades []Trade, splits []basis.Split) (Book, error) {
	var live []Trade
	for _, t := range trades {
		if t.VoidedAt == nil {
			live = append(live, t)
		}
	}
	sort.SliceStable(live, func(i, j int) bool {
		if !live[i].ExecutedAt.Equal(live[j].ExecutedAt) {
			return live[i].ExecutedAt.Before(live[j].ExecutedAt)
		}
		return live[i].ID < live[j].ID
	})
	pending := basis.SortSplits(splits)
	var lots []Lot
	closed := []Closed{}

	applySplits := func(through *time.Time) {
		for len(pending) > 0 && (through == nil || !basis.DayBefore(*through, pending[0].Day)) {
			factor := pending[0].Factor
			pending = pending[1:]
			for i := range lots {
				lots[i].Quantity = basis.Mul(lots[i].Quantity, factor)
				lots[i].CostPerShare = basis.MustQuo(lots[i].CostPerShare, factor)
			}
		}
	}

	for _, t := range live {
		day := session(t)
		applySplits(&day)
		qty, price, fee := t.Quantity, t.Price, zeroIfZero(t.Fee)
		if t.Side == "buy" {
			cost, err := basis.Quo(basis.Add(basis.Mul(qty, price), fee), qty)
			if err != nil {
				return Book{}, &PositionError{Message: fmt.Sprintf("buy %s has no quantity", t.ID)}
			}
			lots = append(lots, Lot{BuyTradeID: t.ID, Quantity: qty, CostPerShare: cost, OpenedAt: t.ExecutedAt})
			continue
		}
		held := basis.Zero()
		for _, lot := range lots {
			held = basis.Add(held, lot.Quantity)
		}
		if qty.Cmp(held) > 0 {
			return Book{}, &PositionError{Message: fmt.Sprintf("sell %s exceeds the open position", t.ID)}
		}
		remaining := qty
		for remaining.Sign() > 0 {
			lot := &lots[0]
			matched := lot.Quantity
			if remaining.Cmp(lot.Quantity) < 0 {
				matched = remaining
			}
			proceeds := basis.Sub(basis.Mul(matched, price), basis.MustQuo(basis.Mul(fee, matched), qty))
			closed = append(closed, Closed{
				BuyTradeID: lot.BuyTradeID, SellTradeID: t.ID, Quantity: matched,
				EntryCostPerShare: lot.CostPerShare, ExitPrice: price, OpenedAt: lot.OpenedAt, ClosedAt: t.ExecutedAt,
				RealizedPnl: basis.Sub(proceeds, basis.Mul(matched, lot.CostPerShare)),
			})
			lot.Quantity = basis.Sub(lot.Quantity, matched)
			remaining = basis.Sub(remaining, matched)
			if lot.Quantity.IsZero() {
				lots = lots[1:]
			}
		}
	}
	applySplits(nil)

	if len(lots) == 0 {
		return Book{Closed: closed, Open: []Lot{}}, nil
	}
	quantity := basis.Zero()
	cost := basis.Zero()
	for _, lot := range lots {
		quantity = basis.Add(quantity, lot.Quantity)
	}
	for _, lot := range lots {
		cost = basis.Add(cost, basis.Mul(lot.Quantity, lot.CostPerShare))
	}
	return Book{
		Closed: closed, Open: lots,
		Position: &Position{Quantity: quantity, AvgCost: basis.MustQuo(cost, quantity), OpenedAt: lots[0].OpenedAt},
	}, nil
}
