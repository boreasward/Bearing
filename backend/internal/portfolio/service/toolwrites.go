package service

// The two writes only the agent makes in this service. Each is one transaction (save_plan's refusals settle the signal
// in a second one, after the first has committed nothing).

import (
	"errors"
	"slices"
	"strings"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/model"
	"github.com/boreasward/Bearing/backend/internal/portfolio/repository"
)

const earningsRefusal = "earnings_in_validity: 财报日落在计划有效期内，不出计划"

var noRoomText = map[string]string{
	"risk":   "每笔风险预算不够买 1 股，不出计划",
	"single": "单只仓位上限内买不了 1 股，不出计划",
}

// scopeTickers is scope_tickers: what a brief may write about.
func scopeTickers(tx *gorm.DB, env Env) ([]string, error) {
	plans, err := repository.PlansByStatus(tx, []string{"open", "pending"}, 0)
	if err != nil {
		return nil, err
	}
	held := make([]string, len(plans))
	for i, row := range plans {
		held[i] = row.Ticker
	}
	signalled, err := repository.BuySignalTickers(tx, env.Session)
	if err != nil {
		return nil, err
	}
	return identity.Scope(held, signalled), nil
}

// savePlan is save_plan. The order of the checks is fixed: scope, the day's confirm verdict, the entry type, a recorded
// buy signal, no valid plan yet, no earnings in the validity window, at least one share. Everything numeric comes from
// SignalPlan.
func savePlan(db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	refs, refsOK := refsArg(args)
	thesis, thesisOK := stringArg(args, "thesis")
	invalidation, invalidationOK := stringArg(args, "invalidation")
	counter, counterOK := optionalText(args, "counter")
	if !thesisOK || !invalidationOK || !counterOK || !refsOK {
		return nil, badArgument("thesis / invalidation / counter / refs 类型不符")
	}
	entryType := "zone_limit"
	if args.Has("entry_type") {
		entryType, _ = stringArg(args, "entry_type")
	}

	// a refusal of the plan is carried out of the transaction: it is answered after the transaction is done
	var refusal *pyapi.Error
	out, err := write(db, func(tx *gorm.DB) (any, error) {
		scope, err := scopeTickers(tx, env)
		if err != nil {
			return nil, err
		}
		if !identity.InScope(env.Mode, ticker, scope) {
			return nil, refused("out_of_scope")
		}
		verdict, err := repository.VerdictOn(tx, env.Session, ticker)
		if err != nil {
			return nil, err
		}
		if verdict != "confirm" {
			return nil, refused("no_confirm_verdict")
		}
		if !slices.Contains(entryTypes, entryType) {
			return nil, refused("invalid_entry_type: 需为 " + strings.Join(entryTypes, "、") + " 之一")
		}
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
		existing, err := repository.ActivePlan(tx, ticker)
		if err != nil {
			return nil, err
		}
		switch {
		case existing != nil:
			refusal = pyapi.WithDetail("active_plan_exists: 该股票已有有效计划", planViewOf(existing))
		case slices.Contains(p.Invalid, "earnings_in_validity"):
			refusal = pyapi.New(earningsRefusal)
		case slices.Contains(p.Invalid, "no_room"):
			text := noRoomText["single"]
			if cap := p.Sizing.AppliedCap; cap != nil && noRoomText[*cap] != "" {
				text = noRoomText[*cap]
			}
			refusal = pyapi.New("no_room: " + text)
		case len(p.Invalid) > 0:
			refusal = pyapi.New("plan_blocked: " + strings.Join(p.Invalid, ", "))
		}
		if refusal != nil {
			return nil, nil
		}
		return insertSignalPlan(tx, env, p, entryType, thesis, invalidation, counter, refs)
	})
	if err != nil {
		return nil, err
	}
	if refusal != nil {
		// the stock has a signal today and gets no plan: it is settled as unknown with the refusal as its reason
		reason, _, _ := refusal.Refusal()
		if _, err := write(db, func(tx *gorm.DB) (any, error) {
			return nil, repository.SetSignalOutcome(tx, ticker, env.Session, "unknown", reason, nil)
		}); err != nil {
			return nil, err
		}
		return nil, refusal
	}
	return out, nil
}

// insertSignalPlan writes the plan, its change record and the outcome of the signal.
func insertSignalPlan(tx *gorm.DB, env Env, p SignalPlanResult, entryType, thesis, invalidation, counter string, refs []string) (any, error) {
	var failed error
	text := func(value any) string {
		out, err := planJSON(value)
		failed = errors.Join(failed, err)
		return out
	}
	row := repository.SignalPlan{
		Session: env.Session, ValidFrom: p.ValidFrom, ValidUntil: p.ValidUntil, Ticker: p.Ticker, Origin: env.Origin,
		EntryType: entryType, EntryLow: basis.PyString(p.Levels.EntryLow), EntryHigh: basis.PyString(p.Levels.EntryHigh),
		Stop: basis.PyString(p.Levels.Stop), Target1: basis.PyString(p.Levels.Target1),
		Target2: basis.PyString(p.Levels.Target2), Target3: basis.PyString(p.Levels.Target3), Atr: basis.PyString(p.ATR),
		MaxHoldSessions: legacyMaxHoldSessions, Shares: p.Sizing.Shares, Sizing: text(sizingView(p.Sizing, planText)),
		Warnings: text(planWarnings(p)), Refs: text(refs), TargetSources: text(p.Levels.TargetSources),
		SignalKinds: text(p.SignalKinds), Thesis: thesis, Invalidation: invalidation, Counter: counter,
		AgentSession: env.AgentSession,
	}
	if failed != nil {
		return nil, failed
	}
	saved, err := repository.InsertSignalPlan(tx, row)
	if err != nil {
		return nil, err
	}
	if _, err := repository.InsertEvent(tx, model.PlanEvent{
		PlanID: saved.ID, Session: env.Session, Event: "created", Reason: thesis, Source: "agent",
		Before: []byte(`{}`), After: []byte(`{"status": "pending"}`), Refs: []byte(row.Refs),
	}); err != nil {
		return nil, err
	}
	if err := repository.SetSignalOutcome(tx, p.Ticker, env.Session, "planned", thesis, &saved.ID); err != nil {
		return nil, err
	}
	return planViewOf(&saved), nil
}

var holdingVerdicts = []string{"holds", "broken", "unknown"}

// saveHoldingReview is save_holding_review: the day's second look at an open position; broken is turned into a sell at
// the next open.
func saveHoldingReview(db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	verdict, _ := stringArg(args, "verdict")
	if !slices.Contains(holdingVerdicts, verdict) {
		return nil, refused("invalid_verdict")
	}
	reasons, ok := stringArg(args, "reasons")
	if n := pyjson.RuneCount(reasons); !ok || n < 1 || n > 2000 {
		return nil, badArgument("reasons 需为 1–2000 字")
	}
	counter, ok := optionalText(args, "counter")
	if !ok {
		return nil, badArgument("counter 必须是字符串")
	}
	return write(db, func(tx *gorm.DB) (any, error) {
		row, err := planIDArg(tx, args)
		if err != nil {
			return nil, err
		}
		if row.Status != "open" {
			return nil, refused("not_open")
		}
		refs, ok := refsArg(args)
		if !ok {
			return nil, badArgument("refs 类型不符")
		}
		unknown := slices.ContainsFunc(refs, func(ref string) bool { return !slices.Contains(env.KnownRefs, ref) })
		if unknown || (verdict == "broken" && len(refs) == 0) {
			return nil, refused("invalid_refs")
		}
		refsText, err := planJSON(refs)
		if err != nil {
			return nil, err
		}
		review, err := repository.UpsertHoldingReview(tx, model.HoldingReview{
			PlanID: row.ID, Session: env.Session, Verdict: verdict, Reasons: reasons, Counter: counter,
			Refs: []byte(refsText), AgentSession: env.AgentSession,
		})
		if err != nil {
			return nil, err
		}
		plan := *row
		if verdict == "broken" && (row.SellInstruction == nil || *row.SellInstruction == "target") {
			superseded := row.SellInstruction != nil // a sell of all replaces the partial sell: instruction and quantity together
			fields := []repository.Field{{Column: "sell_instruction", Value: "thesis_broken"}}
			reason, before := "论点失效", object{}
			if superseded {
				fields = append(fields, repository.Field{Column: "sell_quantity", Value: nil})
				var quantity *string
				if row.SellQuantity != nil {
					text := planText(row.SellQuantity.Decimal())
					quantity = &text
				}
				reason, before = "论点失效，卖出全部", object{"sell_instruction": *row.SellInstruction, "sell_quantity": quantity}
			}
			if plan, err = repository.UpdatePlan(tx, row.ID, fields...); err != nil {
				return nil, err
			}
			beforeText, err := planJSON(before)
			if err != nil {
				return nil, err
			}
			if _, err := repository.InsertEvent(tx, model.PlanEvent{
				PlanID: row.ID, Session: env.Session, Event: "sell_instruction", Reason: reason, Source: "agent",
				Before: []byte(beforeText), After: []byte(`{"sell_instruction": "thesis_broken"}`), Refs: []byte(refsText),
			}); err != nil {
				return nil, err
			}
		}
		return map[string]any{"review": review, "plan": planViewOf(&plan)}, nil
	})
}
