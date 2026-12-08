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
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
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
func RunDaily(ctx context.Context, d Deps, o Options) (RunResult, error) {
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

	if err := d.preflight(ctx, o.Collect); err != nil {
		d.logf("preflight", "failed", "%v", err)
		return RunResult{}, err
	}
	d.done("preflight")

	facts, err := d.Research.FactsRun(ctx, researchclient.FactsRunRequest{Now: o.Now, Trigger: "scheduled", Collect: o.Collect})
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
	closing, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	closed, err := d.Research.CloseUnprocessed(closing, session)
	if err != nil {
		return d.fail("close_unprocessed", err)
	}
	d.logf("close_unprocessed", "ok", "closed=%d", closed)
	return nil
}

// runSession has the agent run the brief session under this run's lock, closes the signals and writes what it came to
// into the brief row. An agent that cannot be asked is a session that failed, not a failed day.
func (d Deps) runSession(ctx context.Context, session basis.Date, spec *Spec, lease runlock.Lease, o Options) (agentclient.BriefResult, error) {
	budget := d.Config.V3.BriefBudgetMinutes * 60
	if o.BudgetSeconds != nil {
		budget = *o.BudgetSeconds
	}
	started := time.Now()
	result, failed := d.Agent.BriefRun(ctx, agentclient.BriefRunRequest{Session: session, Lease: lease.Token, Spec: spec,
		BudgetSeconds: &budget})
	if failed != nil && ctx.Err() == nil {
		d.logf("session", "failed", "%v", failed)
		result = d.lostSession(ctx, session, failed, o)
		result.ElapsedSeconds = time.Since(started).Seconds()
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

// lostSession is the result of a session the agent could not be asked about: the reason, and the agenda as research
// has it.
func (d Deps) lostSession(ctx context.Context, session basis.Date, failed error, o Options) agentclient.BriefResult {
	reason := "agent 服务不可达：" + failed.Error()
	var status *clients.StatusError
	if errors.As(failed, &status) && status.Status == http.StatusConflict {
		reason = "lease_rejected"
	}
	out := agentclient.BriefResult{Error: &reason, Agenda: json.RawMessage("{}")}
	answer, err := d.Research.Tool(ctx, "get_agenda", toolapi.Request{
		Ctx: toolapi.Ctx{Session: session.String(), CutoffAt: o.Now.UTC().Format(time.RFC3339Nano), Mode: "brief",
			Origin: "brief", AgentSession: "brief-" + session.String(), KnownRefs: []string{}},
		Args: json.RawMessage("{}"),
	})
	var agenda struct {
		Complete bool `json:"complete"`
	}
	if err != nil || answer.Error != "" || json.Unmarshal(answer.Data, &agenda) != nil {
		d.logf("session", "failed", "agenda: %v %s", err, answer.Error)
		return out
	}
	out.Agenda, out.Complete = answer.Data, agenda.Complete
	return out
}

// render writes the final brief to path and into the brief row.
func (d Deps) render(ctx context.Context, session basis.Date, path string, o Options) (researchclient.RenderedBrief, error) {
	rendered, err := d.Research.RenderBrief(ctx, session, o.Now, path)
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
	markdown, err := d.Portfolio.Weekly(ctx, session, o.Now, o.Now)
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
