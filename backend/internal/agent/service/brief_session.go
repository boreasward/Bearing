package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	agentclient "github.com/boreasward/Bearing/backend/internal/clients/agent"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

// The brief session (daily/session.py): the agent works through the day's agenda inside a total time budget. A killed,
// failed or timed-out attempt leaves the saved conclusions alone; a retry picks up what the agenda still lists.

const (
	// the agenda decides the scope, not the agent
	taskHeader      = "交易日 %s；先调 `get_agenda`，按它逐项完成；每项完成后再调一次确认"
	budgetExhausted = "预算耗尽"
	leaseLost       = "lease_lost" // the caller no longer holds the runtime lock
	// the pause between attempts keeps a runtime that fails at once from spinning through the budget
	backoffStart = 500 * time.Millisecond
	backoffCap   = 30 * time.Second
	// the longest a reading of the agenda may take
	defaultAgendaTimeout = 10 * time.Second
)

// AgendaSource is the research service, which keeps the agenda (its get_agenda tool).
type AgendaSource interface {
	Tool(ctx context.Context, name string, req toolapi.Request) (toolapi.Result, error)
}

// BriefDeps is what a brief session runs with.
type BriefDeps struct {
	Base     string        // the runtime directory: the lock and the attempts' working directories
	Budget   time.Duration // for all attempts together
	Runtime  runtime.Runtime
	Spec     runtime.Spec
	MCP      runtime.MCPInput
	AgentDir string // agent/ of the repository: instructions.md and playbook.md
	Research AgendaSource
	// AgendaTimeout bounds each reading of the agenda, which is read after the caller has gone away too; 0 is 10 seconds.
	AgendaTimeout time.Duration
	Turns         *Turns // so that a shutdown stops the session
	// Lease, when set, is the caller's lease on the runtime lock: the session takes no lock of its own and starts an
	// attempt only while the lease holds.
	Lease string

	Now  func() time.Time
	Wait func(ctx context.Context, d time.Duration) // nil: sleeps, or returns when ctx ends
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// agendaOf is the day's agenda and whether everything on it is done.
func agendaOf(ctx context.Context, d BriefDeps, session basis.Date) (json.RawMessage, bool, error) {
	// the last agenda is read even when the caller has gone away, but a research that does not answer is not waited for
	limit := cmp.Or(d.AgendaTimeout, defaultAgendaTimeout)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
	defer cancel()
	out, err := d.Research.Tool(ctx, "get_agenda", toolapi.Request{
		Ctx: toolapi.Ctx{Session: session.String(), CutoffAt: d.Now().UTC().Format(time.RFC3339Nano), Mode: "brief",
			Origin: "brief", AgentSession: "brief-" + session.String(), KnownRefs: []string{}},
		Args: json.RawMessage("{}"),
	})
	if err != nil {
		return nil, false, fmt.Errorf("agenda: %w", err)
	}
	if out.Error != "" {
		return nil, false, fmt.Errorf("agenda: %s", out.Error)
	}
	var agenda struct {
		Complete bool `json:"complete"`
	}
	if err := json.Unmarshal(out.Data, &agenda); err != nil {
		return nil, false, fmt.Errorf("agenda: %w", err)
	}
	return out.Data, agenda.Complete, nil
}

// briefPrompt is the workspace files, passed in explicitly, and the fixed task header.
func briefPrompt(agentDir string, session basis.Date) (string, error) {
	prompt := ""
	for _, name := range []string{"instructions.md", "playbook.md"} {
		data, err := os.ReadFile(filepath.Join(agentDir, name))
		if err != nil {
			return "", err
		}
		prompt += identity.Strip(string(data)) + "\n\n"
	}
	return prompt + fmt.Sprintf(taskHeader, session), nil
}

// RunBriefSession runs attempts until the agenda is complete or the budget is gone. Error is the last attempt's reason,
// or that the budget ran out. The runtime lock is held throughout, by this session or by the caller whose lease it
// runs under; *runlock.Busy means another session has it.
func RunBriefSession(ctx context.Context, d BriefDeps, session basis.Date) (agentclient.BriefResult, error) {
	none := agentclient.BriefResult{}
	if d.Lease == "" {
		release, err := runlock.Acquire(d.Base, "brief")
		if err != nil {
			return none, err
		}
		defer release()
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if d.Turns != nil {
		defer d.Turns.register("brief:"+session.String(), cancel)()
	}
	if d.Wait == nil {
		d.Wait = sleep
	}
	prompt, err := briefPrompt(d.AgentDir, session)
	if err != nil {
		return none, err
	}

	started := d.Now()
	result := agentclient.BriefResult{Usage: map[string]int{"input": 0, "output": 0, "total": 0}}
	failure := func(reason string) { result.Error = &reason }
	for {
		agenda, complete, err := agendaOf(ctx, d, session)
		if err != nil {
			return none, err
		}
		result.Agenda, result.Complete = agenda, complete
		if complete {
			break
		}
		remaining := d.Budget - d.Now().Sub(started)
		if remaining <= 0 {
			if result.Error == nil {
				failure(budgetExhausted)
			}
			break
		}
		if d.Lease != "" && !runlock.VerifyLease(d.Base, d.Lease) {
			failure(leaseLost)
			break
		}
		result.Attempts++
		workdir := filepath.Join(d.Base, "briefs", session.String(), fmt.Sprintf("attempt-%d", result.Attempts))
		if err := os.MkdirAll(workdir, 0o755); err != nil {
			return none, err
		}
		surface := d.MCP
		surface.Session, surface.Mode = session, "brief"
		surface.AgentSession = fmt.Sprintf("brief-%s-%d", session, result.Attempts)
		_, cleanup, err := runtime.WriteMCPConfig(workdir, surface)
		if err != nil {
			return none, err
		}
		// each attempt is a new process with no stored conversation
		answer, crashed := func() (*reply, error) {
			defer cleanup() // the file with the database address goes with the attempt
			return consume(ctx, d.Runtime, runtime.RunInput{
				Prompt: prompt, Workdir: workdir, Timeout: min(remaining, d.Budget), Spec: d.Spec, EnvExtra: map[string]string{},
			}, func(runtime.Event) {})
		}()
		for key := range result.Usage {
			result.Usage[key] += answer.usage[key]
		}
		result.Error = nil // the reason is the last attempt's; one that succeeds clears it
		switch terminal := answer.terminal; {
		case crashed != nil:
			failure(crashed.Error())
		case terminal.Kind == "error" && terminal.Text != "":
			failure(terminal.Text)
		case terminal.Kind == "error":
			failure("error")
		case terminal.Kind == "cancelled":
			failure("cancelled")
		}
		if crashed != nil {
			break // the runtime itself cannot run: no use trying again in the same budget
		}
		if ctx.Err() != nil {
			failure("cancelled")
			break
		}
		backoff := backoffCap
		if doublings := result.Attempts - 1; doublings < 6 {
			backoff = backoffStart << doublings
		}
		d.Wait(ctx, min(backoff, max(0, d.Budget-d.Now().Sub(started))))
		if ctx.Err() != nil { // given up during the pause: no runtime process is started only to be killed
			failure("cancelled")
			break
		}
	}
	result.ElapsedSeconds = d.Now().Sub(started).Seconds()
	return result, nil
}

// BriefHost is what a process that can run brief sessions holds: the service and `agent brief run`.
type BriefHost struct {
	DB        *gorm.DB
	Assistant func() (config.Assistant, error)
	Runtimes  func(spec runtime.Spec) (runtime.Runtime, error)
	MCP       runtime.MCPInput
	AgentDir  string
	Research  AgendaSource
	Turns     *Turns
}

// BriefRequest is one asked-for brief session.
type BriefRequest struct {
	Session basis.Date
	Lease   string         // the caller's lease on the runtime lock, if it holds one
	Spec    *runtime.Spec  // instead of the settings page's selection
	Budget  *time.Duration // instead of the configured one
	Now     func() time.Time
}

// RunSelectedBrief runs a brief session with the runtime of the settings page and the budget of the configuration.
// Without a selection, or while another session holds the lock, nothing starts and the error is the refusal to answer;
// so it is for a lease that does not verify (lease_invalid).
func RunSelectedBrief(ctx context.Context, h BriefHost, req BriefRequest) (agentclient.BriefResult, error) {
	none := agentclient.BriefResult{}
	var spec runtime.Spec
	var err error
	if req.Spec != nil {
		spec = *req.Spec
	} else if spec, err = selectedRuntime(h.DB.WithContext(ctx)); err != nil {
		return none, err
	}
	cfg, err := h.Assistant()
	if err != nil {
		return none, err
	}
	base, err := runlock.RuntimeBase(cfg)
	if err != nil {
		return none, err
	}
	// A caller that says it holds the lock and does not (a lease that does not verify) is not let in under a lock of the
	// agent's own: the two services would be on different runtime directories, or the caller lost the lock. Nothing
	// is locked and no runtime is started.
	if req.Lease != "" && !runlock.VerifyLease(base, req.Lease) {
		return none, &pyapi.Error{Status: http.StatusConflict, Code: LeaseInvalidCode}
	}
	lease := req.Lease
	busy := func(holder string) error { return &pyapi.Error{Status: http.StatusConflict, Code: BusyCode(holder)} }
	if holder, held := runlock.Holder(base); held && lease == "" {
		return none, busy(holder)
	}
	run, err := h.Runtimes(spec)
	if err != nil {
		return none, err
	}
	budget := time.Duration(cfg.V3.BriefBudgetMinutes) * time.Minute
	if req.Budget != nil {
		budget = *req.Budget
	}
	now := req.Now
	if now == nil {
		now = time.Now
	}
	result, err := RunBriefSession(ctx, BriefDeps{
		Base: base, Budget: budget, Runtime: run, Spec: spec, Lease: lease,
		MCP: h.MCP, AgentDir: h.AgentDir, Research: h.Research, Turns: h.Turns, Now: now,
	}, req.Session)
	var taken *runlock.Busy
	if errors.As(err, &taken) { // taken between the look and the lock
		holder, _ := runlock.Holder(base)
		return none, busy(holder)
	}
	return result, err
}

// LeaseInvalidCode is the 409 for a lease that does not verify against pi.lock of this agent's runtime directory.
const LeaseInvalidCode = "lease_invalid"

// BusyCode is the refusal for a runtime lock that a session of this kind holds.
func BusyCode(holder string) string {
	if holder == "brief" {
		return "brief_running"
	}
	return "chat_running"
}
