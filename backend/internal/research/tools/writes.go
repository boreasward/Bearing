package tools

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/domain/signals"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/model"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

const (
	maxReasons   = 2000
	removeReason = "移出关注名单"
)

var verdicts = []string{"confirm", "veto", "unknown"}

// write runs work in one writing transaction (env.write): everything it changes stays or goes together.
func write(ctx context.Context, db *gorm.DB, work func(tx *gorm.DB) (any, error)) (out any, err error) {
	err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) (err error) {
		out, err = work(tx)
		return err
	})
	return out, err
}

// scopeTickers is reads.scope_tickers: the holdings, the pending plans and the stocks with a buy signal today.
func scopeTickers(tx *gorm.DB, env Env) ([]string, error) {
	plans, err := repository.PlansByStatus(tx, []string{"open", "pending"}, 0)
	if err != nil {
		return nil, err
	}
	var scope []string
	for _, plan := range plans {
		scope = append(scope, plan.Ticker)
	}
	today, err := repository.SignalsOn(tx, env.Session.Time())
	if err != nil {
		return nil, err
	}
	for _, signal := range today {
		if slices.Contains(signals.BuyKinds, signal.Kind) && !slices.Contains(scope, signal.Ticker) {
			scope = append(scope, signal.Ticker)
		}
	}
	return scope, nil
}

type verdictArgs struct {
	ticker, verdict, reasons, counter string
	refs                              []string
}

func readVerdict(args pyapi.Object) (out verdictArgs, err error) {
	if out.ticker, err = tickerArg(args, "ticker"); err != nil {
		return out, err
	}
	out.verdict, _ = stringArg(args, "verdict")
	if !slices.Contains(verdicts, out.verdict) {
		return out, refused("invalid_verdict")
	}
	reasons, ok := stringArg(args, "reasons")
	if n := pyjson.RuneCount(reasons); !ok || n < 1 || n > maxReasons {
		return out, badArgument(fmt.Sprintf("reasons 需为 1–%d 字", maxReasons))
	}
	out.reasons = reasons
	mismatch := badArgument("counter / refs 类型不符")
	if args.Has("counter") {
		if out.counter, ok = stringArg(args, "counter"); !ok {
			return out, mismatch
		}
	}
	out.refs = []string{}
	if value := args.Decoded("refs"); pyapi.Truthy(value) {
		items, ok := value.([]any)
		if !ok {
			return out, mismatch
		}
		for _, item := range items {
			ref, ok := item.(string)
			if !ok {
				return out, mismatch
			}
			out.refs = append(out.refs, ref)
		}
	}
	return out, nil
}

// saveVerdict is save_verdict: the second look at a stock. veto and unknown settle the day's buy signals of the stock;
// a veto also ends its pending plan. The verdict, the signals and the plan are one transaction.
func saveVerdict(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	in, err := readVerdict(args)
	if err != nil {
		return nil, err
	}
	return write(ctx, db, func(tx *gorm.DB) (any, error) {
		scope, err := scopeTickers(tx, env)
		if err != nil {
			return nil, err
		}
		if !identity.InScope(env.Mode, in.ticker, scope) {
			return nil, refused("out_of_scope")
		}
		unknown := slices.ContainsFunc(in.refs, func(ref string) bool { return !slices.Contains(env.KnownRefs, ref) })
		if unknown || (in.verdict != "unknown" && len(in.refs) == 0) {
			return nil, refused("invalid_refs")
		}
		day := env.Session.Time()
		saved, err := repository.UpsertVerdict(tx, repository.NewVerdict{
			Session: day, Ticker: in.ticker, Verdict: in.verdict, Reasons: in.reasons, Counter: in.counter, Refs: in.refs,
			Origin: env.Mode, AgentSession: env.AgentSession,
		})
		if err != nil {
			return nil, err
		}
		if in.verdict == "confirm" {
			return saved, nil
		}
		outcome := "unknown"
		if in.verdict == "veto" {
			outcome = "vetoed"
		}
		if err := repository.SettleSignals(tx, in.ticker, day, outcome, in.reasons); err != nil {
			return nil, err
		}
		plan, err := repository.ActivePlan(tx, in.ticker)
		if err != nil {
			return nil, err
		}
		if in.verdict == "veto" && plan != nil && plan.Status == "pending" {
			if err := repository.VoidPending(tx, plan.ID, day, in.reasons, "agent", in.refs); err != nil {
				return nil, err
			}
		}
		return saved, nil
	})
}

// watchRow is the row watchlist_add answers.
type watchRow struct {
	Ticker    string        `json:"ticker"`
	Status    string        `json:"status"`
	Thesis    *string       `json:"thesis"`
	Tags      []string      `json:"tags"`
	Industry  *string       `json:"industry"`
	ChainNote *string       `json:"chain_note"`
	CreatedAt basis.Instant `json:"created_at"`
	UpdatedAt basis.Instant `json:"updated_at"`
}

func watchItem(w model.WatchlistItem) watchRow {
	return watchRow{Ticker: w.Ticker, Status: w.Status, Thesis: w.Thesis, Tags: append([]string{}, w.Tags...),
		Industry: w.Industry, ChainNote: w.ChainNote, CreatedAt: basis.InstantOf(w.CreatedAt),
		UpdatedAt: basis.InstantOf(w.UpdatedAt)}
}

// confirmation reads the request id every watchlist write carries.
func confirmation(args pyapi.Object) (requestID string, err error) {
	requestID, _ = stringArg(args, "request_id")
	if requestID == "" {
		return "", badArgument("request_id 必须是非空字符串")
	}
	return requestID, nil
}

func confirmed(args pyapi.Object) (bool, error) {
	value, ok := args.Decoded("confirmed").(bool)
	if !ok {
		return false, badArgument("confirmed 必须是布尔值")
	}
	return value, nil
}

// noteArg is an optional free text, stripped as Python strips it.
func noteArg(args pyapi.Object, name string) (string, error) {
	if !args.Has(name) {
		return "", nil
	}
	text, ok := stringArg(args, name)
	if !ok {
		return "", badArgument("note 必须是字符串")
	}
	return strings.TrimFunc(text, func(r rune) bool { return unicode.IsSpace(r) || (r >= 0x1c && r <= 0x1f) }), nil
}

// watchlistAdd is watchlist_add: it says what it would do until confirmed, and refuses past the cap.
func watchlistAdd(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	if _, err := confirmation(args); err != nil {
		return nil, err
	}
	var thesis, industry, chain string
	for _, note := range []struct {
		name string
		into *string
	}{{"thesis", &thesis}, {"industry", &industry}, {"chain_note", &chain}} {
		if *note.into, err = noteArg(args, note.name); err != nil {
			return nil, err
		}
	}
	yes, err := confirmed(args)
	if err != nil {
		return nil, err
	}
	if !yes {
		var parts []string
		for _, part := range [][2]string{{"行业", industry}, {"链条位置", chain}, {"论点", thesis}} {
			if part[1] != "" {
				parts = append(parts, part[0]+"："+part[1])
			}
		}
		suffix := ""
		if len(parts) > 0 {
			suffix = "（" + strings.Join(parts, "；") + "）"
		}
		return map[string]any{"write": false, "preview": "将把 " + ticker + " 加入关注名单" + suffix + "。确认后写入。"}, nil
	}
	cap := env.Cfg.V3.WatchCap
	return write(ctx, db, func(tx *gorm.DB) (any, error) {
		active, err := repository.ActiveWatch(tx)
		if err != nil {
			return nil, err
		}
		if len(active) >= cap && !slices.ContainsFunc(active, func(w model.WatchlistItem) bool { return w.Ticker == ticker }) {
			return nil, refused(fmt.Sprintf("watch_cap: 关注名单已满（%d 只）", cap))
		}
		status := "active"
		change := repository.WatchChange{Ticker: ticker, Status: &status}
		for _, field := range []struct {
			text string
			into ***string
		}{{thesis, &change.Thesis}, {industry, &change.Industry}, {chain, &change.ChainNote}} {
			if field.text != "" {
				value := &field.text
				*field.into = &value
			}
		}
		item, err := repository.UpsertWatch(tx, change)
		if err != nil {
			return nil, watchFailure(err)
		}
		return map[string]any{"item": watchItem(item)}, nil
	})
}

// blockers is the pending plan of a stock about to be removed; a holding refuses the removal.
func blockers(tx *gorm.DB, env Env, ticker string) (*model.Plan, error) {
	held := refused("holding_exists: 这只股票有持仓，不能移出关注名单")
	plan, err := repository.ActivePlan(tx, ticker)
	if err != nil {
		return nil, err
	}
	if plan != nil && plan.Status == "open" {
		return nil, held
	}
	holding, err := facts.Holds(tx, ticker, env.CutoffAt)
	if err != nil {
		return nil, err
	}
	if holding {
		return nil, held
	}
	return plan, nil
}

// watchlistRemove is watchlist_remove: it says what it would do until confirmed; the pending plan is voided with the
// name, in one transaction.
func watchlistRemove(ctx context.Context, db *gorm.DB, env Env, args pyapi.Object) (any, error) {
	ticker, err := tickerArg(args, "ticker")
	if err != nil {
		return nil, err
	}
	requestID, err := confirmation(args)
	if err != nil {
		return nil, err
	}
	yes, err := confirmed(args)
	if err != nil {
		return nil, err
	}
	if !yes {
		return readOnly(ctx, db, func(tx *gorm.DB) (any, error) {
			pending, err := blockers(tx, env, ticker)
			if err != nil {
				return nil, err
			}
			extra := ""
			if pending != nil {
				extra = fmt.Sprintf("，并作废它的待入场计划 %d", pending.ID)
			}
			return map[string]any{"write": false, "preview": "将把 " + ticker + " 从关注名单移除" + extra + "。确认后写入。"}, nil
		})
	}
	return write(ctx, db, func(tx *gorm.DB) (any, error) {
		pending, err := blockers(tx, env, ticker)
		if err != nil {
			return nil, err
		}
		var voided *int64
		if pending != nil {
			if err := repository.VoidPending(tx, pending.ID, env.Session.Time(), removeReason, "user", []string{requestID}); err != nil {
				return nil, err
			}
			voided = &pending.ID
		}
		deleted, err := repository.DeleteWatch(tx, ticker)
		if err != nil {
			return nil, watchFailure(err)
		}
		return map[string]any{"ticker": ticker, "deleted": deleted, "plan_voided": voided}, nil
	})
}

// watchFailure tells the two kinds of error of the watch list writes apart: what they check themselves is a ValueError
// and is answered as worded; a database error is the tool's ordinary failure.
func watchFailure(err error) error {
	var server *pgconn.PgError
	if errors.As(err, &server) || toolapi.Unavailable(err) {
		return err
	}
	return refused(err.Error())
}
