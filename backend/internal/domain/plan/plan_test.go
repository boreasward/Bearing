package plan_test

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/account"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

func day(t testing.TB, text string) time.Time {
	t.Helper()
	v, err := time.Parse("2006-01-02", text)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func optionalDay(t testing.TB, text *string) *time.Time {
	if text == nil {
		return nil
	}
	v := day(t, *text)
	return &v
}

func iso(v time.Time) string { return v.Format("2006-01-02") }

func dec(p *string) *decimal.Decimal {
	if p == nil {
		return nil
	}
	v := basis.MustParse(*p)
	return &v
}

func out(p *decimal.Decimal) *basis.Dec {
	if p == nil {
		return nil
	}
	v := basis.D(*p)
	return &v
}

// count is how the golden files write sell_quantity: an integer the check computed is a number, a column value passed
// through is the Decimal text.
func count(p *decimal.Decimal) any {
	if p == nil {
		return nil
	}
	if p.Exponent() == 0 {
		return p.IntPart()
	}
	return basis.D(*p)
}

type planArg struct {
	Kind               string  `json:"kind"`
	EntryLow           *string `json:"entry_low"`
	EntryHigh          *string `json:"entry_high"`
	Stop               *string `json:"stop"`
	InitialStop        *string `json:"initial_stop"`
	Target1            *string `json:"target1"`
	Target2            *string `json:"target2"`
	Target3            *string `json:"target3"`
	Atr                *string `json:"atr"`
	ConfirmedStopOrder *string `json:"confirmed_stop_order"`
	Shares             *int64  `json:"shares"`
	Stage              int     `json:"stage"`
	TrancheShares      *int64  `json:"tranche_shares"`
	SellInstruction    *string `json:"sell_instruction"`
	SellQuantity       *string `json:"sell_quantity"`
	StartSession       string  `json:"start_session"`
	StopHitSession     *string `json:"stop_hit_session"`
	StopQuantityStale  bool    `json:"stop_quantity_stale"`
	ValidFrom          string  `json:"valid_from"`
	ValidUntil         string  `json:"valid_until"`
}

func (a planArg) plan(t testing.TB) plan.Plan {
	return plan.Plan{
		Kind: a.Kind, EntryLow: dec(a.EntryLow), EntryHigh: dec(a.EntryHigh), Stop: dec(a.Stop), InitialStop: dec(a.InitialStop),
		Target1: dec(a.Target1), Target2: dec(a.Target2), Target3: dec(a.Target3), ATR: dec(a.Atr),
		ConfirmedStopOrder: dec(a.ConfirmedStopOrder), Shares: a.Shares, Stage: a.Stage, TrancheShares: a.TrancheShares,
		SellInstruction: a.SellInstruction, SellQuantity: dec(a.SellQuantity), StartSession: day(t, a.StartSession),
		StopHitSession: optionalDay(t, a.StopHitSession), StopQuantityStale: a.StopQuantityStale,
		ValidFrom: day(t, a.ValidFrom), ValidUntil: day(t, a.ValidUntil),
	}
}

type barArg struct{ Open, High, Low, Close string }

func (a *barArg) bar() *plan.Bar {
	if a == nil {
		return nil
	}
	return &plan.Bar{Open: basis.MustParse(a.Open), High: basis.MustParse(a.High), Low: basis.MustParse(a.Low), Close: basis.MustParse(a.Close)}
}

type earningsArg struct {
	Status       string
	EarningsDate *string `json:"earnings_date"`
}

func (a *earningsArg) earnings(t testing.TB) *plan.Earnings {
	if a == nil {
		return nil
	}
	return &plan.Earnings{Status: a.Status, Date: optionalDay(t, a.EarningsDate)}
}

func TestGoldenRuleLevels(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "rule_levels") {
		var args struct {
			RefPrice string `json:"ref_price"`
			Atr      string
		}
		c.Decode(t, &args)
		got := plan.RuleLevels(basis.MustParse(args.RefPrice), basis.MustParse(args.Atr))
		c.Check(t, map[string]any{"entry_low": basis.D(got.EntryLow), "entry_high": basis.D(got.EntryHigh),
			"stop": basis.D(got.Stop), "target1": basis.D(got.Target1)})
	}
}

func TestGoldenValidity(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "validity") {
		var args struct {
			SignalDate string `json:"signal_date"`
			Sessions   int
		}
		c.Decode(t, &args)
		from, until := plan.Validity(day(t, args.SignalDate), args.Sessions)
		c.Check(t, []string{iso(from), iso(until)})
	}
}

func TestGoldenEarningsFlags(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "earnings_flags") {
		var args struct {
			Row        *earningsArg
			SignalDate string `json:"signal_date"`
			ValidFrom  string `json:"valid_from"`
			ValidUntil string `json:"valid_until"`
		}
		c.Decode(t, &args)
		invalid, warnings := plan.EarningsFlags(args.Row.earnings(t), day(t, args.SignalDate), day(t, args.ValidFrom), day(t, args.ValidUntil))
		c.Check(t, map[string]any{"invalid": invalid, "warnings": warnings})
	}
}

func TestGoldenSize(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "size") {
		var args struct {
			Snapshot *struct {
				ID     *int64
				AsOf   string `json:"as_of"`
				Equity string
			}
			RefPrice    string `json:"ref_price"`
			Stop        string
			EntryHigh   string `json:"entry_high"`
			TickerValue string `json:"ticker_value"`
			TotalValue  string `json:"total_value"`
			Cash        *string
			Params      struct {
				RiskPct   float64 `json:"risk_pct"`
				SingleCap float64 `json:"single_cap"`
				TotalCap  float64 `json:"total_cap"`
			}
		}
		c.Decode(t, &args)
		in := plan.SizeInput{
			RefPrice: basis.MustParse(args.RefPrice), Stop: basis.MustParse(args.Stop), EntryHigh: basis.MustParse(args.EntryHigh),
			TickerValue: basis.MustParse(args.TickerValue), TotalValue: basis.MustParse(args.TotalValue), Cash: dec(args.Cash),
			RiskPct: args.Params.RiskPct, SingleCap: args.Params.SingleCap, TotalCap: args.Params.TotalCap,
		}
		if s := args.Snapshot; s != nil {
			in.Snapshot = &account.Sizing{ID: s.ID, AsOf: day(t, s.AsOf), Equity: basis.MustParse(s.Equity)}
		}
		got, invalid, err := plan.Size(in)
		if err != nil {
			if c.Error == nil {
				t.Errorf("%s: %v", c.Name, err)
			}
			continue
		}
		var asOf *string
		if got.SnapshotAsOf != nil {
			text := iso(*got.SnapshotAsOf)
			asOf = &text
		}
		c.Check(t, map[string]any{
			"sizing": map[string]any{
				"equity": out(got.Equity), "snapshot_id": got.SnapshotID, "snapshot_as_of": asOf, "risk_pct": got.RiskPct,
				"single_cap": got.SingleCap, "total_cap": got.TotalCap, "per_share_risk": basis.D(got.PerShareRisk),
				"risk_amount": out(got.RiskAmount), "shares": got.Shares, "applied_cap": got.AppliedCap, "short": got.Short,
				"short_amount": out(got.ShortAmount), "status": got.Status,
			},
			"invalid": invalid,
		})
	}
}

func TestGoldenPendingCheck(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "pending_check") {
		var args struct {
			Plan     planArg
			Bar      *barArg
			Earnings *earningsArg
			Session  string
		}
		c.Decode(t, &args)
		hit := plan.PendingCheck(args.Plan.plan(t), args.Bar.bar(), args.Earnings.earnings(t), day(t, args.Session))
		var got map[string]any
		if hit != nil {
			got = map[string]any{"event": hit.Event, "reason": hit.Reason}
		}
		c.Check(t, got)
	}
}

func TestGoldenHoldingCheck(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "holding_check") {
		var args struct {
			Plan       planArg
			Bar        *barArg
			Session    string
			AvgCost    string `json:"avg_cost"`
			Quantity   int64
			TrendBreak *string `json:"trend_break"`
			SwingLow   *string `json:"swing_low"`
			Atr        *string
			SoldSince  int64 `json:"sold_since"`
		}
		c.Decode(t, &args)
		var raw map[string]any
		c.Decode(t, &raw)
		in := plan.HoldingInput{
			Plan: args.Plan.plan(t), Bar: args.Bar.bar(), Session: day(t, args.Session), AvgCost: basis.MustParse(args.AvgCost),
			Quantity: args.Quantity, TrendBreak: args.TrendBreak, SwingLow: dec(args.SwingLow), ATR: dec(args.Atr), SoldSince: args.SoldSince,
		}
		if base, given := raw["base_quantity"]; given {
			if base == nil {
				in.BaseUnknown = true
			} else {
				var typed struct {
					BaseQuantity int64 `json:"base_quantity"`
				}
				c.Decode(t, &typed)
				in.BaseQuantity = &typed.BaseQuantity
			}
		}
		got := plan.HoldingCheck(in)
		events := []map[string]any{}
		for _, e := range got.Events {
			events = append(events, map[string]any{"event": e.Event, "reason": e.Reason, "before": e.Before, "after": e.After})
		}
		result := map[string]any{
			"events": events, "stop": out(got.Stop), "stage": got.Stage, "tranche_shares": got.TrancheShares,
			"sell_instruction": got.SellInstruction, "sell_quantity": count(got.SellQuantity), "unchecked": got.Unchecked,
		}
		if !got.Unchecked {
			result["tranche_unknown"] = got.TrancheUnknown
		}
		c.Check(t, result)
	}
}

func TestGoldenNextAction(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "next_action") {
		var args struct {
			Plan      planArg
			Position  *struct{ Quantity string }
			Unchecked bool
		}
		c.Decode(t, &args)
		var quantity *decimal.Decimal
		if args.Position != nil {
			quantity = dec(&args.Position.Quantity)
		}
		got := plan.NextAction(args.Plan.plan(t), quantity, args.Unchecked)
		c.Check(t, got) // the JSON form of Action is the dict Python returns
	}
}

func TestGoldenCloseOutcome(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "close_outcome") {
		var args struct {
			Plan       planArg
			ClosedLots []struct {
				Quantity          string
				EntryCostPerShare string `json:"entry_cost_per_share"`
				RealizedPnl       string `json:"realized_pnl"`
			} `json:"closed_lots"`
			Trades []struct {
				ID         string
				Side       string
				Price      string
				ExecutedAt string  `json:"executed_at"`
				VoidedAt   *string `json:"voided_at"`
			}
			SessionsSinceStopHit *int `json:"sessions_since_stop_hit"`
		}
		c.Decode(t, &args)
		var lots []account.Closed
		for _, l := range args.ClosedLots {
			lots = append(lots, account.Closed{Quantity: basis.MustParse(l.Quantity),
				EntryCostPerShare: basis.MustParse(l.EntryCostPerShare), RealizedPnl: basis.MustParse(l.RealizedPnl)})
		}
		var trades []account.Trade
		for _, tr := range args.Trades {
			at, err := time.Parse(time.RFC3339, tr.ExecutedAt)
			if err != nil {
				t.Fatal(err)
			}
			trade := account.Trade{ID: tr.ID, Side: tr.Side, Price: basis.MustParse(tr.Price), ExecutedAt: at}
			if tr.VoidedAt != nil {
				trade.VoidedAt = &at
			}
			trades = append(trades, trade)
		}
		c.Check(t, plan.CloseOutcome(args.Plan.plan(t), lots, trades, args.SessionsSinceStopHit))
	}
}

func TestGoldenSplitAdjust(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "split_adjust") {
		var args struct {
			Plan   planArg
			Factor string
		}
		c.Decode(t, &args)
		before, after := plan.SplitAdjust(args.Plan.plan(t), basis.MustParse(args.Factor))
		// Python passes integer columns through as numbers and multiplies them into Decimals.
		asColumns := map[string]any{}
		for key, value := range before {
			if key == "shares" || key == "tranche_shares" {
				asColumns[key] = value.Decimal().IntPart()
			} else {
				asColumns[key] = value
			}
		}
		c.Check(t, map[string]any{"before": asColumns, "after": after})
	}
}

func TestGoldenDeviations(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "deviations") {
		var args struct {
			Plan            planArg
			Price, Quantity string
		}
		c.Decode(t, &args)
		c.Check(t, plan.Deviations(args.Plan.plan(t), basis.MustParse(args.Price), basis.MustParse(args.Quantity)))
	}
}

func TestGoldenHeldSessions(t *testing.T) {
	for _, c := range contracttest.Cases(t, "plan", "held_sessions") {
		var args struct {
			StartSession string `json:"start_session"`
			Session      string
		}
		c.Decode(t, &args)
		c.Check(t, plan.HeldSessions(day(t, args.StartSession), day(t, args.Session)))
	}
}
