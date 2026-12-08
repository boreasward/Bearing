package facts

// The stored rows as the pure execution functions take them.

import (
	"strconv"
	"time"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	ledgers "github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
	planrules "github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

func int64Of(n *int) *int64 {
	if n == nil {
		return nil
	}
	out := int64(*n)
	return &out
}

func execPlan(p model.Plan) planrules.Plan {
	out := planrules.Plan{Kind: p.Kind, EntryLow: p.EntryLow, EntryHigh: p.EntryHigh, Stop: p.Stop, Target1: p.Target1,
		Target2: p.Target2, Target3: p.Target3, InitialStop: p.InitialStop, ATR: p.ATR,
		ConfirmedStopOrder: p.ConfirmedStopOrder, Shares: int64Of(p.Shares), SellQuantity: p.SellQuantity,
		TrancheShares: int64Of(p.TrancheShares), Stage: p.Stage, SellInstruction: p.SellInstruction,
		ValidFrom: p.ValidFrom, ValidUntil: p.ValidUntil, StopHitSession: p.StopHitSession,
		StopQuantityStale: p.StopQuantityStale}
	if p.StartSession != nil {
		out.StartSession = *p.StartSession
	}
	return out
}

// execTrades keys the trades by their id as text: the position book orders same-instant trades by that text.
func execTrades(rows []model.Trade) []ledgers.Trade {
	out := make([]ledgers.Trade, len(rows))
	for i, t := range rows {
		out[i] = ledgers.Trade{ID: strconv.FormatInt(t.ID, 10), Ticker: t.Ticker, Side: t.Side, Quantity: t.Quantity,
			Price: t.Price, Fee: t.Fee, ExecutedAt: t.ExecutedAt, VoidedAt: t.VoidedAt}
	}
	return out
}

func execEarnings(row *model.Earnings) *planrules.Earnings {
	if row == nil {
		return nil
	}
	return &planrules.Earnings{Status: row.Status, Date: row.Date}
}

// ohlc is a day of the bars as the plan rules read it.
func ohlc(bar *indicators.Bar) *planrules.Bar {
	if bar == nil {
		return nil
	}
	return &planrules.Bar{Open: bar.Open, High: bar.High, Low: bar.Low, Close: bar.Close}
}

// splitsOf are a stock's split events known by the cutoff.
func splitsOf(conn *gorm.DB, ticker string, cutoff time.Time) ([]basis.Split, error) {
	rows, err := repository.Splits(conn, ticker, cutoff)
	if err != nil {
		return nil, err
	}
	out := make([]basis.Split, len(rows))
	for i, s := range rows {
		out[i] = basis.Split{Day: s.Day, Factor: s.Factor}
	}
	return out, nil
}

// barsAsOf is basis.BarsAsOf on the stored bars: the bars in the share basis of day.
func barsAsOf(bars []indicators.Bar, splits []basis.Split, day time.Time) []indicators.Bar {
	if basis.FactorAfter(splits, day).Equal(basis.FromInt(1)) {
		return bars
	}
	floats := make([]basis.Bar, len(bars))
	for i, b := range bars {
		floats[i] = basis.Bar{PriceDate: b.Date, Open: indicators.Float(b.Open), High: indicators.Float(b.High),
			Low: indicators.Float(b.Low), Close: indicators.Float(b.Close), AdjClose: indicators.Float(b.AdjClose),
			Volume: b.Volume}
	}
	moved := make([]indicators.Bar, len(bars))
	for i, m := range basis.BarsAsOf(floats, splits, day) {
		b := bars[i]
		b.Open, b.High, b.Low = indicators.FromFloat(m.Open), indicators.FromFloat(m.High), indicators.FromFloat(m.Low)
		b.Close, b.AdjClose = indicators.FromFloat(m.Close), indicators.FromFloat(m.AdjClose)
		b.Volume = m.Volume
		moved[i] = b
	}
	return moved
}

// plainValues turns the plan rules' typed decimals into plain ones, which the event columns write normalised as
// core/dbutil does.
func plainValues(values map[string]any) map[string]any {
	for key, value := range values {
		if d, ok := value.(basis.Dec); ok {
			values[key] = d.Decimal()
		}
	}
	return values
}

// splitValues are split_adjust's two sides as Python types them: the share counts before the split are the stored
// integers, everything else a Decimal.
func splitValues(before, after map[string]basis.Dec) (map[string]any, map[string]any) {
	old, changed := map[string]any{}, map[string]any{}
	for key, value := range before {
		var plain any = value.Decimal()
		if key == "shares" || key == "tranche_shares" {
			plain = value.Decimal().IntPart()
		}
		old[key] = plain
	}
	for key, value := range after {
		changed[key] = decimal.Decimal(value.Decimal())
	}
	return old, changed
}
