package service

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

const recentOutcomes = 5

// LedgerPosition is one open position of the account view.
type LedgerPosition struct {
	Ticker        string     `json:"ticker"`
	Quantity      basis.Dec  `json:"quantity"`
	AvgCost       basis.Dec  `json:"avg_cost"`
	LastClose     *basis.Dec `json:"last_close"`
	MarketValue   *basis.Dec `json:"market_value"`
	UnrealizedPnl *basis.Dec `json:"unrealized_pnl"`
	UnrealizedPct *basis.Dec `json:"unrealized_pct"`
}

// Ledger is the account ledger as the pages read it.
type Ledger struct {
	Opening      *model.CashFlow  `json:"opening"`
	Cash         *basis.Dec       `json:"cash"`
	Positions    []LedgerPosition `json:"positions"`
	MarketValue  basis.Dec        `json:"market_value"`
	Equity       *basis.Dec       `json:"equity"`
	RealizedPnl  basis.Dec        `json:"realized_pnl"`
	CashNegative bool             `json:"cash_negative"`
	Notes        []string         `json:"notes"`
}

// Reconciliation is the latest reported equity against ours.
type Reconciliation struct {
	AsOf       basis.Date `json:"as_of"`
	Reported   basis.Dec  `json:"reported"`
	Computed   *basis.Dec `json:"computed"`
	Difference *basis.Dec `json:"difference"`
}

// RecentOutcome is the result of a recently closed plan.
type RecentOutcome struct {
	PlanID       int64           `json:"plan_id"`
	Ticker       string          `json:"ticker"`
	EndedSession *basis.Date     `json:"ended_session"`
	Outcome      json.RawMessage `json:"outcome"`
}

// SizingSnapshot is the equity a plan is sized with.
type SizingSnapshot struct {
	ID     *int64     `json:"id"`
	AsOf   basis.Date `json:"as_of"`
	Equity basis.Dec  `json:"equity"`
	Source string     `json:"source"`
}

// AccountView is facts.account.account_view.
type AccountView struct {
	Ledger         Ledger          `json:"ledger"`
	LatestEquity   *model.Equity   `json:"latest_equity"`
	Reconciliation *Reconciliation `json:"reconciliation"`
	RecentOutcomes []RecentOutcome `json:"recent_outcomes"`
	SizingSnapshot *SizingSnapshot `json:"sizing_snapshot"`
}

// DomainTrades turns trade rows into the input of the pure functions.
func DomainTrades(rows []model.Trade) []account.Trade {
	out := make([]account.Trade, len(rows))
	for i, row := range rows {
		out[i] = account.Trade{
			ID: strconv.FormatInt(row.ID, 10), Ticker: row.Ticker, Side: row.Side, Quantity: row.Quantity.Decimal(),
			Price: row.Price.Decimal(), Fee: row.Fee.Decimal(), ExecutedAt: row.ExecutedAt.Time(),
		}
		if row.VoidedAt != nil {
			voided := row.VoidedAt.Time()
			out[i].VoidedAt = &voided
		}
	}
	return out
}

// DomainCashFlows turns cash-flow rows into the input of the pure functions.
func DomainCashFlows(rows []model.CashFlow) []account.CashFlow {
	out := make([]account.CashFlow, len(rows))
	for i, row := range rows {
		out[i] = account.CashFlow{
			ID: row.ID, Kind: row.Kind, Amount: row.Amount.Decimal(), Note: row.Note, EffectiveAt: row.EffectiveAt.Time(),
		}
		if row.VoidedAt != nil {
			voided := row.VoidedAt.Time()
			out[i].VoidedAt = &voided
		}
	}
	return out
}

// CloseValue is Decimal(str(float(close))): the readers of the daily bars take closes as floats, so a stored
// 40.000000 becomes 40.0.
func CloseValue(stored decimal.Decimal) (decimal.Decimal, error) {
	f, _ := stored.Float64()
	return basis.Parse(basis.PyFloatRepr(f))
}

func tickers(trades []model.Trade) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range trades {
		if !seen[t.Ticker] {
			seen[t.Ticker] = true
			out = append(out, t.Ticker)
		}
	}
	sort.Strings(out)
	return out
}

func opt(d *decimal.Decimal) *basis.Dec {
	if d == nil {
		return nil
	}
	v := basis.D(*d)
	return &v
}

// Book is the ledger computed over the database together with the pure function's view of it.
type Book struct {
	View    account.LedgerView
	Splits  map[string][]basis.Split
	Closes  map[string]decimal.Decimal
	Opening *model.CashFlow
}

// ReadBook runs the ledger pure function over cash flows, trades, latest closes and splits.
func ReadBook(tx *gorm.DB, env Env) (Book, error) {
	trades, err := repository.Trades(tx, "")
	if err != nil {
		return Book{}, err
	}
	book := Book{Closes: map[string]decimal.Decimal{}, Splits: map[string][]basis.Split{}}
	for _, ticker := range tickers(trades) {
		bars, err := repository.ReadBars(tx, ticker, env.Session, env.CutoffAt, repository.BarLimit)
		if err != nil {
			return Book{}, err
		}
		if len(bars) > 0 {
			if book.Closes[ticker], err = CloseValue(bars[len(bars)-1].Close); err != nil {
				return Book{}, err
			}
		}
		if book.Splits[ticker], err = repository.SplitEvents(tx, ticker, env.CutoffAt); err != nil {
			return Book{}, err
		}
	}
	flows, err := repository.CashFlows(tx)
	if err != nil {
		return Book{}, err
	}
	book.View, err = account.Ledger(DomainCashFlows(flows), DomainTrades(trades), book.Closes, book.Splits)
	if err != nil {
		return Book{}, ledgerError(err)
	}
	if o := book.View.Opening; o != nil {
		for i := range flows {
			if flows[i].ID == o.ID {
				book.Opening = &flows[i]
			}
		}
	}
	return book, nil
}

// ledgerError keeps a PositionError (a ValueError in Python) as the 400 the routes answer for it.
func ledgerError(err error) error {
	var position *account.PositionError
	if errors.As(err, &position) {
		return refused(position.Message)
	}
	return err
}

// Account is account_view.
func Account(tx *gorm.DB, env Env) (AccountView, error) {
	book, err := ReadBook(tx, env)
	if err != nil {
		return AccountView{}, err
	}
	return accountView(tx, env, book)
}

func accountView(tx *gorm.DB, env Env, book Book) (AccountView, error) {
	view := book.View
	out := AccountView{
		Ledger: Ledger{
			Opening: book.Opening, Cash: opt(view.Cash), Positions: []LedgerPosition{}, MarketValue: basis.D(view.MarketValue),
			Equity: opt(view.Equity), RealizedPnl: basis.D(view.RealizedPnl), CashNegative: view.CashNegative, Notes: view.Notes,
		},
		RecentOutcomes: []RecentOutcome{},
	}
	for _, p := range view.Positions {
		out.Ledger.Positions = append(out.Ledger.Positions, LedgerPosition{
			Ticker: p.Ticker, Quantity: basis.D(p.Quantity), AvgCost: basis.D(p.AvgCost), LastClose: opt(p.LastClose),
			MarketValue: opt(p.MarketValue), UnrealizedPnl: opt(p.UnrealizedPnl), UnrealizedPct: opt(p.UnrealizedPct),
		})
	}
	latest, err := repository.LatestEquity(tx)
	if err != nil {
		return AccountView{}, err
	}
	var latestDomain *account.Equity
	if latest != nil {
		out.LatestEquity = latest
		r := account.Reconcile(latest.Equity.Decimal(), view.Equity)
		out.Reconciliation = &Reconciliation{AsOf: latest.AsOf, Reported: basis.D(r.Reported), Computed: opt(r.Computed), Difference: opt(r.Difference)}
		latestDomain = &account.Equity{ID: latest.ID, AsOf: latest.AsOf.Time(), Equity: latest.Equity.Decimal()}
	}
	closed, err := repository.PlansByStatus(tx, []string{"closed"}, recentOutcomes)
	if err != nil {
		return AccountView{}, err
	}
	for _, p := range closed {
		outcome := p.Outcome
		if len(outcome) == 0 || string(outcome) == "null" {
			outcome = json.RawMessage(`{}`)
		}
		out.RecentOutcomes = append(out.RecentOutcomes, RecentOutcome{p.ID, p.Ticker, p.EndedSession, outcome})
	}
	if s := account.SizingSnapshot(view, latestDomain, env.Session.Time()); s != nil {
		out.SizingSnapshot = &SizingSnapshot{ID: s.ID, AsOf: basis.DateOf(s.AsOf), Equity: basis.D(s.Equity), Source: s.Source}
	}
	return out, nil
}
