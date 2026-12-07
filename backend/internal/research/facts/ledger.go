package facts

// The stored rows as the pure execution functions take them.

import (
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/backtest/execport"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

func execPlan(p model.Plan) execport.Plan {
	return execport.Plan{EntryLow: p.EntryLow, EntryHigh: p.EntryHigh, Stop: p.Stop, Target1: p.Target1, Target2: p.Target2,
		Target3: p.Target3, InitialStop: p.InitialStop, ATR: p.ATR, ConfirmedStopOrder: p.ConfirmedStopOrder,
		Shares: p.Shares, SellQuantity: p.SellQuantity, TrancheShares: p.TrancheShares, Stage: p.Stage,
		SellInstruction: p.SellInstruction, ValidFrom: p.ValidFrom, ValidUntil: p.ValidUntil, StartSession: p.StartSession,
		StopHitSession: p.StopHitSession, StopQuantityStale: p.StopQuantityStale}
}

func execTrades(rows []model.Trade) []execport.Trade {
	out := make([]execport.Trade, len(rows))
	for i, t := range rows {
		out[i] = execport.Trade{ID: t.ID, Ticker: t.Ticker, Side: t.Side, Quantity: t.Quantity, Price: t.Price, Fee: t.Fee,
			ExecutedAt: t.ExecutedAt, PlanID: t.PlanID, VoidedAt: t.VoidedAt}
	}
	return out
}

func execEarnings(row *model.Earnings) *execport.Earnings {
	if row == nil {
		return nil
	}
	return &execport.Earnings{Status: row.Status, Date: row.Date}
}

// splitsOf are a stock's split events known by the cutoff.
func splitsOf(conn *gorm.DB, ticker string, cutoff time.Time) ([]execport.Split, error) {
	rows, err := repository.Splits(conn, ticker, cutoff)
	if err != nil {
		return nil, err
	}
	out := make([]execport.Split, len(rows))
	for i, s := range rows {
		out[i] = execport.Split{Day: s.Day, Factor: s.Factor}
	}
	return out, nil
}
