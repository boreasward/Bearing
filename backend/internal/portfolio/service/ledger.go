package service

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// The rows of GET /api/ledger: the fields routes/ledger.py picks.
type (
	LedgerTrade struct {
		ID         int64         `json:"id"`
		Ticker     string        `json:"ticker"`
		Side       string        `json:"side"`
		Quantity   basis.Dec     `json:"quantity"`
		Price      basis.Dec     `json:"price"`
		Fee        basis.Dec     `json:"fee"`
		ExecutedAt basis.Instant `json:"executed_at"`
		PlanID     *int64        `json:"plan_id"`
		Note       string        `json:"note"`
		RequestID  string        `json:"request_id"`
		VoidedBy   *int64        `json:"voided_by"`
		VoidReason *string       `json:"void_reason"`
	}
	LedgerCashFlow struct {
		ID          int64         `json:"id"`
		Kind        string        `json:"kind"`
		Amount      basis.Dec     `json:"amount"`
		EffectiveAt basis.Instant `json:"effective_at"`
		Note        string        `json:"note"`
		VoidedBy    *int64        `json:"voided_by"`
		VoidReason  *string       `json:"void_reason"`
	}
	LedgerEquity struct {
		ID     int64      `json:"id"`
		AsOf   basis.Date `json:"as_of"`
		Equity basis.Dec  `json:"equity"`
		Note   string     `json:"note"`
	}
	LedgerVoid struct {
		ID        int64         `json:"id"`
		Kind      string        `json:"kind"`
		TargetID  int64         `json:"target_id"`
		Reason    string        `json:"reason"`
		CreatedAt basis.Instant `json:"created_at"`
	}
	LedgerPage struct {
		Trades    []LedgerTrade    `json:"trades"`
		CashFlows []LedgerCashFlow `json:"cash_flows"`
		Equity    []LedgerEquity   `json:"equity"`
		Voids     []LedgerVoid     `json:"voids"`
	}
)

// ReadLedgerPage reads the latest limit rows of each table.
func ReadLedgerPage(tx *gorm.DB, limit int) (LedgerPage, error) {
	page := LedgerPage{Trades: []LedgerTrade{}, CashFlows: []LedgerCashFlow{}, Equity: []LedgerEquity{}, Voids: []LedgerVoid{}}
	trades, err := repository.RecentTrades(tx, limit)
	if err != nil {
		return page, err
	}
	for _, t := range trades {
		page.Trades = append(page.Trades, LedgerTrade{t.ID, t.Ticker, t.Side, t.Quantity, t.Price, t.Fee, t.ExecutedAt,
			t.PlanID, t.Note, t.RequestID, t.VoidedBy, t.VoidReason})
	}
	flows, err := repository.RecentCashFlows(tx, limit)
	if err != nil {
		return page, err
	}
	for _, f := range flows {
		page.CashFlows = append(page.CashFlows, LedgerCashFlow{f.ID, f.Kind, f.Amount, f.EffectiveAt, f.Note, f.VoidedBy, f.VoidReason})
	}
	equity, err := repository.RecentEquity(tx, limit)
	if err != nil {
		return page, err
	}
	for _, e := range equity {
		page.Equity = append(page.Equity, LedgerEquity{e.ID, e.AsOf, e.Equity, e.Note})
	}
	voids, err := repository.RecentVoids(tx, limit)
	if err != nil {
		return page, err
	}
	for _, v := range voids {
		page.Voids = append(page.Voids, LedgerVoid{v.ID, v.Kind, v.TargetID, v.Reason, v.CreatedAt})
	}
	return page, nil
}
