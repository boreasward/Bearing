package account_test

import (
	"errors"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

type tradeArg struct {
	ID         string
	Ticker     string
	Side       string
	Quantity   string
	Price      string
	Fee        string
	ExecutedAt string  `json:"executed_at"`
	VoidedAt   *string `json:"voided_at"`
}

type splitArg struct{ Day, Factor string }

type flowArg struct {
	ID          int64
	Kind        string
	Amount      string
	Note        string
	EffectiveAt string  `json:"effective_at"`
	VoidedAt    *string `json:"voided_at"`
}

func instant(t testing.TB, text string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func optionalInstant(t testing.TB, text *string) *time.Time {
	if text == nil {
		return nil
	}
	v := instant(t, *text)
	return &v
}

func date(t testing.TB, text string) time.Time {
	t.Helper()
	v, err := time.Parse("2006-01-02", text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func trades(t testing.TB, args []tradeArg) []account.Trade {
	out := make([]account.Trade, len(args))
	for i, a := range args {
		out[i] = account.Trade{ID: a.ID, Ticker: a.Ticker, Side: a.Side, Quantity: basis.MustParse(a.Quantity),
			Price: basis.MustParse(a.Price), Fee: basis.MustParse(a.Fee), ExecutedAt: instant(t, a.ExecutedAt),
			VoidedAt: optionalInstant(t, a.VoidedAt)}
	}
	return out
}

func splits(t testing.TB, args []splitArg) []basis.Split {
	out := make([]basis.Split, len(args))
	for i, a := range args {
		out[i] = basis.Split{Day: date(t, a.Day), Factor: basis.MustParse(a.Factor)}
	}
	return out
}

func iso(v time.Time) string { return pyapi.Isoformat(v) }

func optional(v *decimal.Decimal) *basis.Dec {
	if v == nil {
		return nil
	}
	d := basis.D(*v)
	return &d
}

func TestGoldenBuild(t *testing.T) {
	for _, c := range contracttest.Cases(t, "account", "build") {
		var args struct {
			Trades []tradeArg
			Splits []splitArg
		}
		c.Decode(t, &args)
		book, err := account.Build(trades(t, args.Trades), splits(t, args.Splits))
		if err != nil {
			var positionError *account.PositionError
			if !errors.As(err, &positionError) || c.Error == nil || *c.Error != err.Error() {
				t.Errorf("%s: error %v", c.Name, err)
			}
			continue
		}
		closed := []map[string]any{}
		for _, l := range book.Closed {
			closed = append(closed, map[string]any{
				"buy_trade_id": l.BuyTradeID, "sell_trade_id": l.SellTradeID, "quantity": basis.D(l.Quantity),
				"entry_cost_per_share": basis.D(l.EntryCostPerShare), "exit_price": basis.D(l.ExitPrice),
				"opened_at": iso(l.OpenedAt), "closed_at": iso(l.ClosedAt), "realized_pnl": basis.D(l.RealizedPnl),
			})
		}
		open := []map[string]any{}
		for _, l := range book.Open {
			open = append(open, map[string]any{
				"buy_trade_id": l.BuyTradeID, "quantity": basis.D(l.Quantity), "cost_per_share": basis.D(l.CostPerShare),
				"opened_at": iso(l.OpenedAt),
			})
		}
		var position map[string]any
		if p := book.Position; p != nil {
			position = map[string]any{"quantity": basis.D(p.Quantity), "avg_cost": basis.D(p.AvgCost), "opened_at": iso(p.OpenedAt)}
		}
		c.Check(t, map[string]any{"closed": closed, "open": open, "position": position})
	}
}

func TestGoldenLedger(t *testing.T) {
	for _, c := range contracttest.Cases(t, "account", "ledger") {
		var args struct {
			CashFlows []flowArg `json:"cash_flows"`
			Trades    []tradeArg
			Closes    map[string]string
			Splits    map[string][]splitArg
		}
		c.Decode(t, &args)
		var flows []account.CashFlow
		for _, f := range args.CashFlows {
			flows = append(flows, account.CashFlow{ID: f.ID, Kind: f.Kind, Amount: basis.MustParse(f.Amount), Note: f.Note,
				EffectiveAt: instant(t, f.EffectiveAt), VoidedAt: optionalInstant(t, f.VoidedAt)})
		}
		closes := map[string]decimal.Decimal{}
		for ticker, v := range args.Closes {
			closes[ticker] = basis.MustParse(v)
		}
		bySymbol := map[string][]basis.Split{}
		for ticker, v := range args.Splits {
			bySymbol[ticker] = splits(t, v)
		}
		view, err := account.Ledger(flows, trades(t, args.Trades), closes, bySymbol)
		if err != nil {
			t.Fatalf("%s: %v", c.Name, err)
		}
		var opening map[string]any
		if o := view.Opening; o != nil {
			opening = map[string]any{"id": o.ID, "kind": o.Kind, "amount": basis.D(o.Amount), "note": o.Note,
				"effective_at": iso(o.EffectiveAt), "voided_at": nil}
		}
		positions := []map[string]any{}
		for _, p := range view.Positions {
			positions = append(positions, map[string]any{
				"ticker": p.Ticker, "quantity": basis.D(p.Quantity), "avg_cost": basis.D(p.AvgCost),
				"last_close": optional(p.LastClose), "market_value": optional(p.MarketValue),
				"unrealized_pnl": optional(p.UnrealizedPnl), "unrealized_pct": optional(p.UnrealizedPct),
			})
		}
		c.Check(t, map[string]any{
			"opening": opening, "cash": optional(view.Cash), "positions": positions, "market_value": basis.D(view.MarketValue),
			"equity": optional(view.Equity), "realized_pnl": basis.D(view.RealizedPnl), "cash_negative": view.CashNegative,
			"notes": view.Notes,
		})
	}
}

func TestGoldenSizingSnapshot(t *testing.T) {
	for _, c := range contracttest.Cases(t, "account", "sizing_snapshot") {
		var args struct {
			HasOpening bool    `json:"has_opening"`
			Equity     *string `json:"equity"`
			Latest     *struct {
				ID     int64
				AsOf   string `json:"as_of"`
				Equity string
			}
			AsOf string `json:"as_of"`
		}
		c.Decode(t, &args)
		view := account.LedgerView{}
		if args.HasOpening {
			equity := basis.MustParse(*args.Equity)
			view.Opening, view.Equity = &account.CashFlow{ID: 1}, &equity
		}
		var latest *account.Equity
		if args.Latest != nil {
			latest = &account.Equity{ID: args.Latest.ID, AsOf: date(t, args.Latest.AsOf), Equity: basis.MustParse(args.Latest.Equity)}
		}
		var got map[string]any
		if s := account.SizingSnapshot(view, latest, date(t, args.AsOf)); s != nil {
			got = map[string]any{"id": s.ID, "as_of": s.AsOf.Format("2006-01-02"), "equity": basis.D(s.Equity), "source": s.Source}
		}
		c.Check(t, got)
	}
}

func TestGoldenReconcile(t *testing.T) {
	for _, c := range contracttest.Cases(t, "account", "reconcile") {
		var args struct {
			Reported string
			Computed *string
		}
		c.Decode(t, &args)
		var computed *decimal.Decimal
		if args.Computed != nil {
			v := basis.MustParse(*args.Computed)
			computed = &v
		}
		got := account.Reconcile(basis.MustParse(args.Reported), computed)
		c.Check(t, map[string]any{"reported": basis.D(got.Reported), "computed": optional(got.Computed), "difference": optional(got.Difference)})
	}
}
