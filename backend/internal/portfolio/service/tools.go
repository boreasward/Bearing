package service

// The tools of this service (toolsurface/{reads,planning,ledger}.py): the plans, the account and the plan a buy signal
// gets. The agent checks the names, the argument names and types and the mode before it calls.

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/shopspring/decimal"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/plan"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

// ToolFunc runs one tool. A read works in one read-only transaction, a write in its own (env.read / env.write).
type ToolFunc func(db *gorm.DB, env Env, args pyapi.Object) (any, error)

// Tools are the tools this service answers.
var Tools = map[string]ToolFunc{
	"get_plans":           getPlans,
	"get_account":         getAccount,
	"compute_plan_levels": computePlanLevels,
	"save_plan":           savePlan,
	"save_holding_review": saveHoldingReview,
	"record_trade":        RecordTrade,
	"record_cash_flow":    RecordCashFlow,
	"record_equity":       RecordEquity,
	"confirm_stop_order":  ConfirmStopOrder,
	"raise_stop":          RaiseStop,
	"cancel_plan":         CancelPlan,
	"void_record":         VoidRecord,
}

var planStatuses = []string{"pending", "open", "closed", "expired", "invalidated", "replaced", "cancelled"}

var entryTypes = []string{"zone_limit", "breakout_stop", "next_open", "pullback"}

func readOnly(db *gorm.DB, work func(tx *gorm.DB) (any, error)) (out any, err error) {
	err = db.Transaction(func(tx *gorm.DB) (err error) {
		out, err = work(tx)
		return err
	}, &sql.TxOptions{ReadOnly: true})
	return out, err
}

// tickerArg is normalize_ticker.
func tickerArg(args pyapi.Object, name string) (string, error) {
	text, _ := stringArg(args, name)
	ticker := identity.NormalizeTicker(text)
	if !tickerPattern.MatchString(ticker) {
		return "", refused("invalid_ticker")
	}
	return ticker, nil
}

// planWithEvents is a plan view with its change records.
type planWithEvents struct {
	plan   PlanView
	events []model.PlanEvent
}

// MarshalJSON puts the change records beside the plan's keys.
func (p planWithEvents) MarshalJSON() ([]byte, error) {
	data, err := json.Marshal(p.plan)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	events := p.events
	if events == nil {
		events = []model.PlanEvent{}
	}
	if fields["events"], err = json.Marshal(events); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// getPlans is get_plans: every valid plan, or those of a status, a stock or a plan id, each with its change records.
func getPlans(db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	var ticker, status string
	var err error
	if args.Decoded("ticker") != nil {
		if ticker, err = tickerArg(args, "ticker"); err != nil {
			return nil, err
		}
	}
	if args.Decoded("status") != nil {
		text, ok := stringArg(args, "status")
		if !ok {
			return nil, badArgument("status 必须是字符串")
		}
		if !slices.Contains(planStatuses, text) {
			return nil, refused("invalid_status: 需为 " + strings.Join(planStatuses, "、") + " 之一")
		}
		status = text
	}
	byID := args.Decoded("plan_id") != nil
	var id int64
	if byID {
		value, ok := pyapi.Int(args.Raw("plan_id"))
		if !ok {
			return nil, badArgument("plan_id 必须是整数")
		}
		if value.IsInt64() {
			id = value.Int64()
		}
	}
	return readOnly(db, func(tx *gorm.DB) (any, error) {
		var rows []model.Plan
		var one *model.Plan
		var err error
		switch {
		case byID:
			one, err = repository.Plan(tx, id)
		case ticker != "" && status == "":
			one, err = repository.ActivePlan(tx, ticker)
		case status != "":
			rows, err = repository.PlansByStatus(tx, []string{status}, 0)
		default:
			rows, err = repository.PlansByStatus(tx, []string{"pending", "open"}, 0)
		}
		if err != nil {
			return nil, err
		}
		if one != nil {
			rows = []model.Plan{*one}
		}
		out := []planWithEvents{}
		for _, row := range rows {
			if !byID && ticker != "" && row.Ticker != ticker {
				continue
			}
			events, err := repository.Events(tx, row.ID)
			if err != nil {
				return nil, err
			}
			out = append(out, planWithEvents{PlanView{row}, events})
		}
		return map[string]any{"plans": out}, nil
	})
}

// getAccount is get_account: the account view with the exposure.
func getAccount(db *gorm.DB, env Env, _ pyapi.Object) (any, error) {
	return readOnly(db, func(tx *gorm.DB) (any, error) { return ReadAccountPage(tx, env) })
}

// pyFloat prints a float of the configuration as Python does (1.0, not 1).
type pyFloat float64

// MarshalJSON is repr(float).
func (f pyFloat) MarshalJSON() ([]byte, error) { return []byte(basis.PyFloatRepr(float64(f))), nil }

// sizingView is the sizing dict of a plan. text renders its amounts: str(Decimal) in an answer, the plan tables'
// normalised form in the stored column.
func sizingView(s plan.Sizing, text func(decimal.Decimal) string) map[string]any {
	opt := func(d *decimal.Decimal) *string {
		if d == nil {
			return nil
		}
		out := text(*d)
		return &out
	}
	var asOf *string
	if s.SnapshotAsOf != nil {
		out := basis.DateOf(*s.SnapshotAsOf).String()
		asOf = &out
	}
	return map[string]any{
		"equity": opt(s.Equity), "snapshot_id": s.SnapshotID, "snapshot_as_of": asOf,
		"risk_pct": pyFloat(s.RiskPct), "single_cap": pyFloat(s.SingleCap), "total_cap": pyFloat(s.TotalCap),
		"per_share_risk": text(s.PerShareRisk), "risk_amount": opt(s.RiskAmount), "shares": s.Shares,
		"applied_cap": s.AppliedCap, "short": s.Short, "short_amount": opt(s.ShortAmount), "status": s.Status,
	}
}

const (
	incompleteWarning = "有持仓缺日线，仓位占比偏低"
	stopFarText       = "止损较远，股数少"
	noEquityText      = "未提供账户资金，未算股数"
)

// planWarnings are the plan's warnings as stored: the earnings codes the pages know, then the v3.5 sentences.
func planWarnings(p SignalPlanResult) []string {
	out := []string{}
	for _, code := range p.Warnings {
		if code == "stop_far" {
			code = stopFarText
		}
		out = append(out, code)
	}
	if near := p.Levels.NearResistance; near != nil {
		out = append(out, "上方 "+basis.PriceText(*near)+" 处有近阻力")
	}
	if p.Sizing.ShortAmount != nil {
		out = append(out, "钱不够，差 "+basis.MoneyValue(*p.Sizing.ShortAmount).String()+" 美元")
	}
	if p.Sizing.Status == "no_equity" {
		out = append(out, noEquityText)
	}
	if p.Exposure.Incomplete {
		out = append(out, incompleteWarning)
	}
	return out
}

const noRecordedSignal = "no_signal: 当天没有记录在案的买入信号（只认关注名单与持仓上、每日任务记下的信号）"

type planSignal struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	Stop string `json:"stop"`
}

// planLevels is the answer of compute_plan_levels.
type planLevels struct {
	Ticker         string            `json:"ticker"`
	Session        basis.Date        `json:"session"`
	Close          string            `json:"close"`
	ATR            string            `json:"atr"`
	Signals        []planSignal      `json:"signals"`
	SignalKinds    []string          `json:"signal_kinds"`
	Levels         map[string]string `json:"levels"`
	TargetSources  []string          `json:"target_sources"`
	Risk           string            `json:"risk"`
	NearResistance *string           `json:"near_resistance"`
	ValidFrom      basis.Date        `json:"valid_from"`
	ValidUntil     basis.Date        `json:"valid_until"`
	Shares         *int64            `json:"shares"`
	Sizing         map[string]any    `json:"sizing"`
	Short          bool              `json:"short"`
	ShortAmount    any               `json:"short_amount"`
	Exposure       ExposurePayload   `json:"exposure"`
	Invalid        []string          `json:"invalid"`
	Warnings       []string          `json:"warnings"`
	EntryTypes     []string          `json:"entry_types"`
}

// computePlanLevels is compute_plan_levels.
func computePlanLevels(db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	return readOnly(db, func(tx *gorm.DB) (any, error) {
		recorded, err := repository.HasBuySignal(tx, ticker, env.Session)
		if err != nil {
			return nil, err
		}
		if !recorded {
			return nil, refused(noRecordedSignal)
		}
		p, err := SignalPlan(tx, env, ticker)
		if err != nil {
			return nil, err
		}
		sizing := sizingView(p.Sizing, basis.PyString)
		out := planLevels{
			Ticker: ticker, Session: env.Session, Close: basis.PriceText(p.Close), ATR: basis.PriceText(p.ATR),
			Signals: []planSignal{}, SignalKinds: p.SignalKinds,
			Levels: map[string]string{
				"entry_low": basis.PriceText(p.Levels.EntryLow), "entry_high": basis.PriceText(p.Levels.EntryHigh),
				"stop": basis.PriceText(p.Levels.Stop), "target1": basis.PriceText(p.Levels.Target1),
				"target2": basis.PriceText(p.Levels.Target2), "target3": basis.PriceText(p.Levels.Target3),
			},
			TargetSources: p.Levels.TargetSources, Risk: basis.PriceText(p.Levels.Risk),
			ValidFrom: p.ValidFrom, ValidUntil: p.ValidUntil, Shares: p.Sizing.Shares, Sizing: sizing,
			Short: p.Sizing.Short, ShortAmount: sizing["short_amount"], Exposure: p.Exposure.Payload(),
			Invalid: p.Invalid, Warnings: planWarnings(p), EntryTypes: entryTypes,
		}
		for _, s := range p.Signals {
			out.Signals = append(out.Signals, planSignal{s.Kind, signals.NameOf(s.Kind), basis.PriceText(s.Stop.D())})
		}
		if near := p.Levels.NearResistance; near != nil {
			text := basis.PriceText(*near)
			out.NearResistance = &text
		}
		return out, nil
	})
}

// planIDArg is _plan_or_error.
func planIDArg(tx *gorm.DB, args pyapi.Object) (*model.Plan, error) {
	value, ok := pyapi.Int(args.Raw("plan_id"))
	if !ok {
		return nil, badArgument("plan_id 必须是整数")
	}
	row, err := (*model.Plan)(nil), error(nil)
	if value.IsInt64() {
		row, err = repository.Plan(tx, value.Int64())
	}
	if err == nil && row == nil {
		err = refused("unknown_plan")
	}
	return row, err
}

// refsArg is list(refs or []) of strings; ok is false when something in it is not a string.
func refsArg(args pyapi.Object) ([]string, bool) {
	out := []string{}
	switch value := args.Decoded("refs").(type) {
	case nil:
	case []any:
		for _, item := range value {
			text, ok := item.(string)
			if !ok {
				return nil, false
			}
			out = append(out, text)
		}
	default:
		return nil, !pyapi.Truthy(value)
	}
	return out, true
}

// optionalText is a string parameter with the default "".
func optionalText(args pyapi.Object, name string) (string, bool) {
	if !args.Has(name) {
		return "", true
	}
	return stringArg(args, name)
}
