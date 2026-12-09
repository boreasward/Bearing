package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/clients"
	agentclient "github.com/boreasward/Bearing/backend/internal/clients/agent"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/retrospect"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/scheduler/notify"
	"github.com/boreasward/Bearing/backend/internal/scheduler/repository"
)

// Spec is the runtime, provider and model of a run.
type Spec = agentclient.Spec

// Options are one run's choices.
type Options struct {
	Now     time.Time
	Collect bool
	// Spec is used instead of the settings page's selection, BudgetSeconds instead of the configured budget.
	Spec          *Spec
	BudgetSeconds *int
	// Timeout is the time limit of the whole run, counted from when it holds the lock; 0 is DefaultTimeout.
	Timeout time.Duration
}

// The time each call of a run may take, inside the limit of the whole run. The facts run is a collection of the whole
// market; the session is its budget and some grace to answer; the rest is a call or two that answer from the database.
const (
	factsTimeout  = 45 * time.Minute
	renderTimeout = 2 * time.Minute
	weeklyTimeout = 2 * time.Minute
	sessionGrace  = 5 * time.Minute
	pushTimeout   = 2 * time.Minute
	closeTimeout  = time.Minute
	// margin is what the limit of the whole run leaves over the facts run and the session budget: the rendering, the
	// pushes and the weekly report.
	margin = 15 * time.Minute
)

// DefaultTimeout is the time limit of a run that names none: the facts run, the session budget and a margin.
func DefaultTimeout(cfg config.Assistant) time.Duration {
	return factsTimeout + time.Duration(cfg.V3.BriefBudgetMinutes)*time.Minute + margin
}

// RunResult is what a run came to, with the keys of run_daily in its order. Status is busy, error, draft or final.
type RunResult struct {
	Session      *string `json:"session"`
	Status       string  `json:"status"`
	Attempts     int     `json:"attempts"`
	Complete     bool    `json:"complete"`
	Pushed       bool    `json:"pushed"`
	WeeklyPushed bool    `json:"weekly_pushed"`
	BriefPath    *string `json:"brief_path"`
}

// Deps are what the job works with.
type Deps struct {
	DB *gorm.DB
	// DBMissing says why there is no DB; the run then ends as Unavailable once it has the lock.
	DBMissing string
	// Base is the runtime base of pi.lock (runlock.RuntimeBase), BriefsDir where <session>.md goes.
	Base, BriefsDir string
	Config          config.Assistant
	Research        researchclient.Daily
	Portfolio       portfolioclient.Daily
	Agent           agentclient.Client
	// Services are the base addresses of research, portfolio, agent and marketdata.
	Services map[string]string
	Notify   notify.Sender
	Log      io.Writer
}

// logf is one line of a step. Nothing passed here holds a webhook or a database address.
func (d Deps) logf(step, status, format string, args ...any) {
	if d.Log == nil {
		return
	}
	line := fmt.Sprintf("daily: step=%s status=%s", step, status)
	if format != "" {
		line += " " + fmt.Sprintf(format, args...)
	}
	fmt.Fprintln(d.Log, line)
}

// fail logs the step that failed and says it in the error.
func (d Deps) fail(step string, err error) error {
	d.logf(step, "failed", "%v", err)
	return fmt.Errorf("%s: %w", step, err)
}

func (d Deps) done(step string) { d.logf(step, "ok", "") }

// RunDaily is one day. It holds pi.lock as brief from before the facts run until the last push, and lends it to the
// brief session with a lease. On an error what has been stored stays, and running again converges.
func RunDaily(parent context.Context, d Deps, o Options) (RunResult, error) {
	lease, release, err := runlock.AcquireLease(d.Base)
	var busy *runlock.Busy
	if errors.As(err, &busy) {
		d.logf("lock", "busy", "%s", busy.Kind)
		return RunResult{Status: "busy"}, nil
	}
	if err != nil {
		return RunResult{}, d.fail("lock", err)
	}
	defer release()
	d.done("lock")

	// The limit counts from here: waiting for nothing before the lock. Every call below is bounded by it and by a limit
	// of its own, so that a service that does not answer cannot hold pi.lock for ever.
	limit := o.Timeout
	if limit <= 0 {
		limit = DefaultTimeout(d.Config)
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	result, err := d.runLocked(ctx, o, lease)
	if err != nil && parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		d.logf("timeout", "failed", "limit=%s", limit)
		err = fmt.Errorf("每日任务超过总时限 %s：%w", limit, err)
	}
	return result, err
}

// runLocked is the run from the preflight on, under the lock and inside the time limit.
func (d Deps) runLocked(ctx context.Context, o Options, lease runlock.Lease) (RunResult, error) {
	if err := d.preflight(ctx, o.Collect); err != nil {
		d.logf("preflight", "failed", "%v", err)
		return RunResult{}, err
	}
	d.done("preflight")

	factsCtx, stopFacts := context.WithTimeout(ctx, factsTimeout)
	facts, err := d.Research.FactsRun(factsCtx, researchclient.FactsRunRequest{Now: o.Now, Trigger: "scheduled", Collect: o.Collect})
	stopFacts()
	if err != nil {
		if reason, ok := databaseRefused(err); ok {
			d.logf("facts", "failed", "%s", reason)
			return RunResult{}, &Unavailable{Reason: reason}
		}
		return RunResult{}, d.fail("facts", err)
	}
	var session basis.Date
	if err := json.Unmarshal([]byte(`"`+facts.Session+`"`), &session); err != nil {
		return RunResult{}, d.fail("facts", err)
	}
	d.logf("facts", "ok", "session=%s facts=%s", facts.Session, facts.Status)

	if facts.Status == "error" {
		return d.errorDay(ctx, session, facts, o)
	}
	spec := o.Spec
	if spec == nil {
		selected, err := repository.CurrentSpec(d.DB.WithContext(ctx))
		if err != nil {
			return RunResult{}, d.fail("brief_row", err)
		}
		spec = (*Spec)(selected)
	}
	return d.briefDay(ctx, session, facts, spec, lease, o)
}

// databaseRefused reads the 503 research answers when the facts job cannot use the database.
func databaseRefused(err error) (string, bool) {
	var status *clients.StatusError
	if !errors.As(err, &status) || status.Status != http.StatusServiceUnavailable {
		return "", false
	}
	var body struct{ Error, Detail string }
	if json.Unmarshal(status.Body, &body) != nil || body.Error != "database_unavailable" {
		return "", false
	}
	return body.Detail, true
}

func (d Deps) upsert(ctx context.Context, row repository.BriefRow) (pushedError, pushedFinal bool, err error) {
	saved, err := repository.UpsertBrief(d.DB.WithContext(ctx), row)
	if err != nil {
		return false, false, d.fail("brief_row", err)
	}
	d.done("brief_row")
	return saved.PushedErrorAt != nil, saved.PushedFinalAt != nil, nil
}

// errorDay stores the error brief and pushes the notice once. There is no weekly report, and none is made up later.
func (d Deps) errorDay(ctx context.Context, session basis.Date, facts researchclient.FactsRunResult, o Options) (RunResult, error) {
	reason := ""
	if facts.Error != nil {
		reason = *facts.Error
	}
	result := RunResult{Session: &facts.Session, Status: "error", BriefPath: &facts.DraftPath}
	pushed, _, err := d.upsert(ctx, repository.BriefRow{Session: session, RunID: facts.RunID, Status: "error",
		Error: facts.Error, DraftMD: facts.DraftMD})
	if err != nil || pushed {
		return result, err
	}
	if err := d.push(ctx, session, "错误通知", "pushed_error_at", errorNotice(reason, facts.DraftMD), o); err != nil {
		return result, err
	}
	result.Pushed = true
	return result, nil
}

// briefDay is a day whose facts are in: with a model the session confirms them, without one the brief stays a draft
// and is not pushed. The weekly report goes out either way.
func (d Deps) briefDay(ctx context.Context, session basis.Date, facts researchclient.FactsRunResult, spec *Spec,
	lease runlock.Lease, o Options) (RunResult, error) {
	result := RunResult{Session: &facts.Session, Status: "draft"}
	row := repository.BriefRow{Session: session, RunID: facts.RunID, Status: "draft", DraftMD: facts.DraftMD}
	if spec != nil {
		row.Runtime, row.Provider, row.Model = &spec.Runtime, &spec.Provider, &spec.Model
	}
	_, pushed, err := d.upsert(ctx, row)
	if err != nil {
		return result, err
	}
	if spec == nil {
		// nobody looked at the day's buy signals
		if err := d.closeSignals(ctx, session); err != nil {
			return result, err
		}
	} else {
		ended, err := d.runSession(ctx, session, spec, lease, o)
		if err != nil {
			return result, err
		}
		result.Status, result.Attempts, result.Complete = "final", ended.Attempts, ended.Complete
	}

	path := filepath.Join(d.BriefsDir, facts.Session+".md")
	rendered, err := d.render(ctx, session, path, o)
	if err != nil {
		return result, err
	}
	result.BriefPath = &path
	if spec != nil && !pushed {
		if err := d.push(ctx, session, "简报", "pushed_final_at", strings.Join(rendered.DiscordLines, "\n"), o); err != nil {
			return result, err
		}
		result.Pushed = true
	}
	result.WeeklyPushed, err = d.weekly(ctx, session, o)
	return result, err
}

// closeSignals marks the buy signals still without an outcome. It is done even when the run is being stopped: they
// would stay open for ever otherwise.
func (d Deps) closeSignals(ctx context.Context, session basis.Date) error {
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()
	closed, err := d.Research.CloseUnprocessed(closing, session)
	if err != nil {
		return d.fail("close_unprocessed", err)
	}
	d.logf("close_unprocessed", "ok", "closed=%d", closed)
	return nil
}

// runSession has the agent run the brief session under this run's lock, closes the signals and writes what it came to
// into the brief row. An agent that cannot be asked ends the run as AgentUnavailable, before any of that.
func (d Deps) runSession(ctx context.Context, session basis.Date, spec *Spec, lease runlock.Lease, o Options) (agentclient.BriefResult, error) {
	budget := d.Config.V3.BriefBudgetMinutes * 60
	if o.BudgetSeconds != nil {
		budget = *o.BudgetSeconds
	}
	// the agent answers when the session has ended: its budget, and grace for the attempt in flight to be stopped
	sessionCtx, stopSession := context.WithTimeout(ctx, time.Duration(budget)*time.Second+sessionGrace)
	result, failed := d.Agent.BriefRun(sessionCtx, agentclient.BriefRunRequest{Session: session, Lease: lease.Token, Spec: spec,
		BudgetSeconds: &budget})
	stopSession()
	if ctx.Err() == nil {
		// An agent that cannot be asked, or that says it was stopped, did not run a session that failed: it did not
		// run one. The day is left as it was (nothing closed, finalised or pushed), so that running again does it.
		// A runtime that would not start inside the agent is a session that failed, and ends the day below.
		switch {
		case failed != nil:
			d.logf("session", "failed", "%v", failed)
			return result, &AgentUnavailable{Reason: failed.Error()}
		case result.Error != nil && *result.Error == "cancelled":
			d.logf("session", "failed", "cancelled")
			return result, &AgentUnavailable{Reason: "agent 中途停止了会话（cancelled）"}
		}
	}
	if err := d.closeSignals(ctx, session); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, d.fail("session", err)
	}
	// the row first, then the rendering: the footer's usage and time come from it
	usage := map[string]int{"input": 0, "output": 0, "total": 0}
	for name, count := range result.Usage {
		usage[name] = count
	}
	encoded, err := json.Marshal(usage)
	if err != nil {
		return result, d.fail("session", err)
	}
	agenda := string(result.Agenda)
	if agenda == "" || agenda == "null" {
		agenda = "{}"
	}
	if _, err := repository.UpdateBrief(d.DB.WithContext(ctx), session, repository.BriefFields{"status": "final",
		"usage": string(encoded), "elapsed_seconds": result.ElapsedSeconds, "agenda": agenda, "error": result.Error}); err != nil {
		return result, d.fail("brief_row", err)
	}
	if failed == nil {
		d.logf("session", "ok", "attempts=%d complete=%t", result.Attempts, result.Complete)
	}
	return result, nil
}

// render writes the final brief to path and into the brief row.
func (d Deps) render(ctx context.Context, session basis.Date, path string, o Options) (researchclient.RenderedBrief, error) {
	renderCtx, stopRender := context.WithTimeout(ctx, renderTimeout)
	defer stopRender()
	rendered, err := d.Research.RenderBrief(renderCtx, session, o.Now, path)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(path), 0o755)
	}
	if err == nil {
		err = os.WriteFile(path, []byte(rendered.Markdown), 0o644)
	}
	if err == nil {
		_, err = repository.UpdateBrief(d.DB.WithContext(ctx), session, repository.BriefFields{"final_md": rendered.Markdown})
	}
	if err != nil {
		return rendered, d.fail("render", err)
	}
	d.done("render")
	return rendered, nil
}

// weekly stores and pushes the week's report on the last session of a week, once.
func (d Deps) weekly(ctx context.Context, session basis.Date, o Options) (bool, error) {
	if !retrospect.IsWeekEnd(session.Time()) {
		return false, nil
	}
	// a message that has gone out is the last thing a run past its limit does: the next one is not started
	if err := ctx.Err(); err != nil {
		return false, d.fail("weekly", err)
	}
	weeklyCtx, stopWeekly := context.WithTimeout(ctx, weeklyTimeout)
	defer stopWeekly()
	markdown, err := d.Portfolio.Weekly(weeklyCtx, session, o.Now, o.Now)
	if err != nil {
		return false, d.fail("weekly", err)
	}
	saved, err := repository.UpdateBrief(d.DB.WithContext(ctx), session, repository.BriefFields{"weekly_md": markdown})
	if err != nil {
		return false, d.fail("weekly", err)
	}
	d.done("weekly")
	if saved.PushedWeeklyAt != nil {
		return false, nil
	}
	if err := d.push(ctx, session, "周报", "pushed_weekly_at", markdown, o); err != nil {
		return false, err
	}
	return true, nil
}
