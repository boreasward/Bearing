package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	agentclient "github.com/boreasward/Bearing/backend/internal/clients/agent"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

var briefDay = basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC))

// briefs is a brief session over the MCP seed: the real tool surface and services, a clock that only moves when the
// session waits, and the runtime a test gives.
type briefs struct {
	t      *testing.T
	conn   *gorm.DB
	deps   service.BriefDeps
	tools  runtime.ToolCaller
	waited []time.Duration
	now    time.Time
}

func newBriefs(t *testing.T) *briefs {
	t.Helper()
	b := &briefs{t: t, conn: contracttest.MCPSeededDB(t), now: contracttest.SeedNow}
	now := func() time.Time { return contracttest.SeedNow }
	assistant := func() (config.Assistant, error) { return config.DefaultAssistant(), nil }
	owner := httptest.NewServer(portfolio.New(portfolio.Deps{DB: b.conn, Now: now, Assistant: assistant}))
	t.Cleanup(owner.Close)
	facts := httptest.NewServer(research.New(research.Deps{DB: b.conn, Now: now, Assistant: assistant,
		Portfolio: portfolioclient.New(owner.URL, nil)}))
	t.Cleanup(facts.Close)
	mcpInput := runtime.MCPInput{DatabaseURL: "postgresql://test@127.0.0.1:55433/unused",
		PortfolioAddr: strings.TrimPrefix(owner.URL, "http://"), ResearchAddr: strings.TrimPrefix(facts.URL, "http://")}
	b.tools = agent.ToolCaller(agent.Deps{DB: b.conn, Assistant: assistant, MCP: mcpInput,
		Knowledge: filepath.Join(contracttest.Root(t), "docs", "knowledge")})
	b.deps = service.BriefDeps{
		Base: filepath.Join(t.TempDir(), "runtime"), Budget: 20 * time.Minute, MCP: mcpInput,
		AgentDir: filepath.Join(contracttest.Root(t), "agent"), Research: researchclient.New(facts.URL, nil),
		Spec: runtime.Spec{Runtime: "fake", Provider: "p", Model: "m"}, Turns: service.NewTurns(),
		Now: func() time.Time { return b.now },
		Wait: func(_ context.Context, d time.Duration) {
			b.waited = append(b.waited, d)
			b.now = b.now.Add(d)
		},
	}
	return b
}

func (b *briefs) run() agentclient.BriefResult {
	b.t.Helper()
	result, err := service.RunBriefSession(context.Background(), b.deps, briefDay)
	if err != nil {
		b.t.Fatal(err)
	}
	return result
}

func (b *briefs) agenda() string {
	b.t.Helper()
	out, err := b.deps.Research.Tool(context.Background(), "get_agenda", toolapi.Request{Ctx: toolapi.Ctx{
		Session: "2026-11-04", CutoffAt: "2026-11-05T03:30:00Z", Mode: "brief", Origin: "brief"}, Args: json.RawMessage("{}")})
	if err != nil || out.Error != "" {
		b.t.Fatal(err, out.Error)
	}
	return string(out.Data)
}

func (b *briefs) scalar(query string, args ...any) (n int) {
	b.t.Helper()
	if err := b.conn.Raw(query, args...).Scan(&n).Error; err != nil {
		b.t.Fatal(err)
	}
	return n
}

func text(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

type attempt func(ctx context.Context, in runtime.RunInput, out chan<- runtime.Event) error

func (a attempt) Name() string { return "fake" }
func (a attempt) Run(ctx context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
	return a(ctx, in, out)
}

// scripts replays one script per attempt, through the real tool surface; the last one repeats.
func (b *briefs) scripts(each ...runtime.Script) runtime.Runtime {
	n := 0
	return attempt(func(ctx context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
		script := each[min(n, len(each)-1)]
		n++
		return runtime.NewFake(script, b.tools).Run(ctx, in, out)
	})
}

func call(tool, args string) runtime.ScriptItem {
	return runtime.ScriptItem{Call: tool, Args: json.RawMessage(args)}
}

func script(items ...runtime.ScriptItem) runtime.Script { return runtime.Script{Items: items} }

var boom = runtime.ScriptItem{Kind: "error", Text: "boom"}

func TestBriefSessionCompletes(t *testing.T) {
	b := newBriefs(t)
	file, err := runtime.LoadScript(filepath.Join(contracttest.Root(t), "backend", "testdata", "agent", "fake_scripts", "brief_agenda.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prompt, workdir, session string
	var timeout time.Duration
	replay := b.scripts(file)
	b.deps.Runtime = attempt(func(ctx context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
		prompt, workdir, session, timeout = in.Prompt, in.Workdir, in.SessionID, in.Timeout
		return replay.Run(ctx, in, out)
	})
	result := b.run()
	if !result.Complete || result.Attempts != 1 || result.Error != nil ||
		result.Usage["input"] != 100 || result.Usage["output"] != 20 || result.Usage["total"] != 120 {
		t.Errorf("result %+v error %s", result, text(result.Error))
	}
	if err := contracttest.Equivalent([]byte(b.agenda()), result.Agenda); err != nil {
		t.Errorf("agenda:\n%v", err)
	}
	if n := b.scalar("SELECT count(*) FROM v3_tool_calls WHERE agent_session = 'brief-2026-11-04-1' AND error IS NULL"); n != 6 {
		t.Errorf("%d successful calls of the first attempt", n)
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(b.deps.AgentDir, name))
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(data))
	}
	want := read("instructions.md") + "\n\n" + read("playbook.md") + "\n\n交易日 2026-11-04；先调 `get_agenda`，按它逐项完成；每项完成后再调一次确认"
	if prompt != want {
		t.Errorf("prompt ends %q", prompt[max(0, len(prompt)-200):])
	}
	if workdir != filepath.Join(b.deps.Base, "briefs", "2026-11-04", "attempt-1") || session != "" || timeout != 20*time.Minute {
		t.Errorf("workdir %s, session %q, timeout %v", workdir, session, timeout)
	}
	if _, err := os.Stat(filepath.Join(workdir, ".pi", "mcp.json")); err != nil {
		t.Error(err)
	}
	// a second run of a finished day starts nothing
	if again := b.run(); !again.Complete || again.Attempts != 0 || again.Usage["total"] != 0 {
		t.Errorf("again %+v", again)
	}
}

func TestBriefSessionRetriesOnlyUndone(t *testing.T) {
	b := newBriefs(t)
	var seen []string
	each := b.scripts(
		script(call("save_summary", `{"text":"先写总结"}`), boom),
		script(call("get_market", `{}`), call("save_holding_review", `{"plan_id":1,"verdict":"holds","reasons":"仍成立","refs":["call:1"]}`), boom),
		script(call("get_checkup", `{"ticker":"MSFT"}`),
			call("save_verdict", `{"ticker":"MSFT","verdict":"unknown","reasons":"看不清"}`), runtime.ScriptItem{Kind: "done"}),
	)
	b.deps.Runtime = attempt(func(ctx context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
		seen = append(seen, b.agenda())
		return each.Run(ctx, in, out)
	})
	result := b.run()
	if !result.Complete || result.Attempts != 3 || result.Error != nil {
		t.Errorf("result %+v error %s", result, text(result.Error))
	}
	if len(seen) != 3 || !strings.Contains(seen[1], `"summary_done":true`) ||
		!strings.Contains(seen[1], `"done":false,"plan_id":1`) && !strings.Contains(seen[1], `"plan_id":1,"ticker":"AAPL","done":false`) {
		t.Fatalf("agendas at the start of the attempts: %v", seen)
	}
	if !strings.Contains(seen[2], `"done":true`) {
		t.Errorf("the review of the second attempt is not on the third agenda: %s", seen[2])
	}
	if n := b.scalar("SELECT count(*) FROM v3_briefs WHERE summary = '先写总结'"); n != 1 {
		t.Errorf("the saved summary is gone")
	}
	if got := b.waited; len(got) != 3 || got[0] != 500*time.Millisecond || got[1] != time.Second || got[2] != 2*time.Second {
		t.Errorf("waited %v", got)
	}
}

func TestBriefSessionStops(t *testing.T) {
	t.Run("the budget runs out", func(t *testing.T) {
		b := newBriefs(t)
		b.deps.Budget = 2 * time.Minute
		var timeouts []time.Duration
		b.deps.Runtime = attempt(func(_ context.Context, in runtime.RunInput, out chan<- runtime.Event) error {
			timeouts = append(timeouts, in.Timeout)
			out <- runtime.Event{Kind: "usage", Usage: map[string]int{"input": 1, "output": 1, "total": 2}}
			out <- runtime.Event{Kind: "done"}
			return nil
		})
		result := b.run()
		var waited []float64
		var total time.Duration
		for _, d := range b.waited {
			waited = append(waited, d.Seconds())
			total += d
		}
		want := []float64{0.5, 1, 2, 4, 8, 16, 30, 30, 28.5} // doubling, 30 at most, the last cut to what is left
		got, _ := json.Marshal(waited)
		expected, _ := json.Marshal(want)
		if string(got) != string(expected) || total != 2*time.Minute {
			t.Errorf("waited %s", got)
		}
		if result.Complete || result.Attempts != 9 || text(result.Error) != "预算耗尽" || result.Usage["total"] != 18 ||
			result.ElapsedSeconds != 120 {
			t.Errorf("result %+v error %s", result, text(result.Error))
		}
		if timeouts[0] != 2*time.Minute || timeouts[1] != 2*time.Minute-500*time.Millisecond {
			t.Errorf("an attempt gets what is left of the budget: %v", timeouts)
		}
	})
	t.Run("the last attempt's reason stands", func(t *testing.T) {
		b := newBriefs(t)
		b.deps.Budget = time.Second
		b.deps.Runtime = b.scripts(script(boom))
		if result := b.run(); text(result.Error) != "boom" || result.Attempts != 2 {
			t.Errorf("result %+v error %s", result, text(result.Error))
		}
	})
	t.Run("the runtime cannot start", func(t *testing.T) {
		b := newBriefs(t)
		b.deps.Runtime = attempt(func(context.Context, runtime.RunInput, chan<- runtime.Event) error {
			return errors.New("pi: no such file")
		})
		result := b.run()
		if result.Attempts != 1 || result.Complete || text(result.Error) != "pi: no such file" || len(b.waited) != 0 {
			t.Errorf("result %+v error %s, waited %v", result, text(result.Error), b.waited)
		}
	})
	t.Run("cancelled between two attempts", func(t *testing.T) {
		b := newBriefs(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started := 0
		b.deps.Runtime = attempt(func(_ context.Context, _ runtime.RunInput, out chan<- runtime.Event) error {
			started++
			out <- runtime.Event{Kind: "done"}
			return nil
		})
		b.deps.Wait = func(context.Context, time.Duration) { cancel() } // the caller gives up during the pause
		result, err := service.RunBriefSession(ctx, b.deps, briefDay)
		if err != nil {
			t.Fatal(err)
		}
		if started != 1 || result.Attempts != 1 || text(result.Error) != "cancelled" {
			t.Errorf("%d started, result %+v error %s", started, result, text(result.Error))
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		b := newBriefs(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		b.deps.Runtime = attempt(func(_ context.Context, _ runtime.RunInput, out chan<- runtime.Event) error {
			cancel()
			out <- runtime.Event{Kind: "cancelled"}
			return nil
		})
		result, err := service.RunBriefSession(ctx, b.deps, briefDay)
		if err != nil || result.Attempts != 1 || text(result.Error) != "cancelled" || result.Complete {
			t.Errorf("result %+v error %s %v", result, text(result.Error), err)
		}
	})
	t.Run("another session holds the lock", func(t *testing.T) {
		b := newBriefs(t)
		release, err := runlock.Acquire(b.deps.Base, "chat")
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		b.deps.Runtime = attempt(func(context.Context, runtime.RunInput, chan<- runtime.Event) error {
			t.Error("the runtime started")
			return nil
		})
		var busy *runlock.Busy
		if _, err := service.RunBriefSession(context.Background(), b.deps, briefDay); !errors.As(err, &busy) {
			t.Errorf("err %v", err)
		}
	})
}

// R4-A3: under the caller's lease the session takes no lock of its own, and starts no further attempt once the lease
// is gone.
func TestBriefRunLease(t *testing.T) {
	quiet := func(started *int) runtime.Runtime {
		return attempt(func(_ context.Context, _ runtime.RunInput, out chan<- runtime.Event) error {
			*started++
			out <- runtime.Event{Kind: "done"}
			return nil
		})
	}
	t.Run("runs under the lease", func(t *testing.T) {
		b := newBriefs(t)
		lease, release, err := runlock.AcquireLease(b.deps.Base)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		started := 0
		b.deps.Lease, b.deps.Runtime, b.deps.Budget = lease.Token, quiet(&started), time.Second
		result := b.run()
		if started == 0 || result.Attempts != started {
			t.Errorf("%d started, result %+v", started, result)
		}
		if kind, held := runlock.Holder(b.deps.Base); !held || kind != "brief" {
			t.Errorf("the caller's lock was let go: %q %v", kind, held)
		}
		if !runlock.VerifyLease(b.deps.Base, lease.Token) {
			t.Error("the lease no longer verifies")
		}
	})
	t.Run("lease lost between two attempts", func(t *testing.T) {
		b := newBriefs(t)
		lease, release, err := runlock.AcquireLease(b.deps.Base)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		started := 0
		b.deps.Lease, b.deps.Runtime = lease.Token, quiet(&started)
		b.deps.Wait = func(context.Context, time.Duration) { release() }
		result := b.run()
		if started != 1 || result.Attempts != 1 || text(result.Error) != "lease_lost" || result.Complete {
			t.Errorf("%d started, result %+v error %s", started, result, text(result.Error))
		}
	})
	t.Run("a lease that does not verify starts nothing", func(t *testing.T) {
		b := newBriefs(t)
		started := 0
		b.deps.Lease, b.deps.Runtime = "not-a-token", quiet(&started)
		result := b.run()
		if started != 0 || result.Attempts != 0 || text(result.Error) != "lease_lost" {
			t.Errorf("%d started, result %+v error %s", started, result, text(result.Error))
		}
	})
}

// R5-S4: a request that brings a lease the lock does not verify is refused with lease_invalid. The agent does not
// take pi.lock for a caller that says it holds it: that is how two services on different runtime directories would
// both run Pi.
func TestBriefRunLeaseInvalid(t *testing.T) {
	base := filepath.Join(t.TempDir(), "runtime")
	t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", base)
	started := 0
	host := service.BriefHost{
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
		Runtimes: func(runtime.Spec) (runtime.Runtime, error) {
			started++
			return nil, errors.New("must not start")
		},
	}
	spec := runtime.Spec{Runtime: "fake", Provider: "p", Model: "m"}
	check := func(when string) {
		t.Helper()
		_, err := service.RunSelectedBrief(context.Background(), host, service.BriefRequest{Session: briefDay,
			Lease: strings.Repeat("0", 64), Spec: &spec})
		var refused *pyapi.Error
		if !errors.As(err, &refused) || refused.Status != 409 || refused.Code != service.LeaseInvalidCode ||
			service.LeaseInvalidCode != "lease_invalid" {
			t.Errorf("%s: %v", when, err)
		}
		if started != 0 {
			t.Errorf("%s: a runtime was asked for", when)
		}
	}
	check("nobody holds pi.lock")
	if kind, held := runlock.Holder(base); held {
		t.Errorf("the agent took pi.lock for the caller (%s)", kind)
	}
	release, err := runlock.Acquire(base, "brief")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	check("another session holds pi.lock") // still lease_invalid, not brief_running
}

func TestTurnsClosed(t *testing.T) {
	turns := service.NewTurns()
	if turns.Closed() {
		t.Error("a new registry is closed")
	}
	turns.Shutdown()
	if !turns.Closed() {
		t.Error("a registry that was shut down is not closed")
	}
}

// R5-S2: the agenda is read after the caller has gone away too, but not for ever: a research that does not answer
// ends the session within AgendaTimeout.
func TestAgendaBoundedAfterCancel(t *testing.T) {
	b := newBriefs(t)
	b.deps.Research = hangingAgenda{}
	b.deps.AgendaTimeout = 200 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := service.RunBriefSession(ctx, b.deps, briefDay)
		done <- err
	}()
	cancel()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "agenda") {
			t.Errorf("err = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the session is still waiting for the agenda a second after the caller left")
	}
}

// hangingAgenda is a research that never answers get_agenda until its caller gives up.
type hangingAgenda struct{}

func (hangingAgenda) Tool(ctx context.Context, _ string, _ toolapi.Request) (toolapi.Result, error) {
	<-ctx.Done()
	return toolapi.Result{}, ctx.Err()
}
