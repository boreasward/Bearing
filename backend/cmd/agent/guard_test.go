package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

// the write whose audit row a killed tool process would lose
var trade = map[string]any{"name": "record_trade", "arguments": map[string]any{
	"ticker": "AAPL", "side": "buy", "quantity": 1, "price": 10, "executed_at": "2026-11-04", "request_id": "r1",
	"confirmed": true}}

// processRig is what the process tests share: a seeded database, the compiled agent and the Pi stand-in, and an owning
// service whose writes take a while.
type processRig struct {
	url, work, repo, agent, pi string
	conn                       *gorm.DB
	portfolio, research        *httptest.Server
	written                    chan struct{} // the owning service has done the write and is about to answer
}

func newProcessRig(t *testing.T, takes time.Duration) *processRig {
	t.Helper()
	url, _ := dbtest.SchemaURL(t)
	conn, err := db.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if _, err := db.Migrate(conn, filepath.Join(contracttest.Root(t), "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		string(repoFile(t, "backend", "testdata", "mcp", "seed.sql")),
		"INSERT INTO v3_settings (key, value) VALUES ('runtime', 'pi'), ('provider', 'p'), ('model', 'm') " +
			"ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value",
	} {
		if err := conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	work := t.TempDir()
	repo := filepath.Join(work, "repo")
	for _, dir := range []string{"backend/migrations"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"playbook.md", "instructions.md"} {
		write(t, filepath.Join(repo, "agent", name), string(repoFile(t, "agent", name)))
	}
	rig := &processRig{url: url, work: work, repo: repo, conn: conn, written: make(chan struct{}, 16),
		agent: build(t, filepath.Join(work, "agent"), "./cmd/agent"),
		pi:    build(t, filepath.Join(work, "pi"), "./internal/agent/runtime/testdata/fakepi")}
	rig.portfolio = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rig.written <- struct{}{}
		time.Sleep(takes)
		_, _ = io.WriteString(w, `{"data": {"recorded": true}}`)
	}))
	t.Cleanup(rig.portfolio.Close)
	rig.research = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data": {"complete": false, "items": []}}`)
	}))
	t.Cleanup(rig.research.Close)
	return rig
}

// standIn writes what the Pi stand-in does and returns its home and record file.
func (r *processRig) standIn(t *testing.T, script map[string]any) (home, record string) {
	t.Helper()
	home = t.TempDir()
	record = filepath.Join(home, "record.json")
	script["record"] = record
	data, err := json.Marshal(script)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(home, "fake.json"), string(data))
	return home, record
}

func (r *processRig) env(t *testing.T, piHome, address string) []string {
	t.Helper()
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + r.work, "TMPDIR=" + r.work,
		"INVESTMENT_ASSISTANT_DATABASE_URL=" + r.url, "INVESTMENT_ASSISTANT_CONFIG=" + filepath.Join(r.work, "none.json"),
		"INVESTMENT_ASSISTANT_PI_BIN=" + r.pi, "INVESTMENT_ASSISTANT_PI_DIR=" + piHome,
		"INVESTMENT_ASSISTANT_RUNTIME_BASE=" + filepath.Join(piHome, "runtime"),
		"IA_AGENT_ADDR=" + address, "IA_PORTFOLIO_ADDR=" + strings.TrimPrefix(r.portfolio.URL, "http://"),
		"IA_RESEARCH_ADDR=" + strings.TrimPrefix(r.research.URL, "http://"), "IA_MARKETDATA_ADDR=127.0.0.1:1",
	}
}

type standInRecord struct {
	Pid    int `json:"pid"`
	Server int `json:"server"`
}

func await(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", within, what)
		}
	}
}

func started(t *testing.T, record string) standInRecord {
	t.Helper()
	var out standInRecord
	await(t, "Pi", 10*time.Second, func() bool {
		data, err := os.ReadFile(record)
		return err == nil && json.Unmarshal(data, &out) == nil && out.Pid > 0
	})
	return out
}

func exited(pid int) bool { return syscall.Kill(pid, 0) == syscall.ESRCH }

func (r *processRig) trades(t *testing.T) (rows []string) {
	t.Helper()
	if err := r.conn.Raw("SELECT agent_session || ' ' || seq || ' ' || (result::text) FROM v3_tool_calls " +
		"WHERE tool = 'record_trade' ORDER BY id").Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

// AC-3: however the agent service dies, its Pi is gone within ten seconds; the write that was in flight still gets its
// row of v3_tool_calls, and the tool process then exits.
func TestAgentKilledReapsPi(t *testing.T) {
	rig := newProcessRig(t, 1500*time.Millisecond)
	for name, signal := range map[string]syscall.Signal{
		"SIGKILL": syscall.SIGKILL, "SIGHUP": syscall.SIGHUP, "SIGINT": syscall.SIGINT, "SIGTERM": syscall.SIGTERM,
	} {
		t.Run(name, func(t *testing.T) {
			before := len(rig.trades(t))
			home, record := rig.standIn(t, map[string]any{"hang": true, "call": trade, "call_async": true})
			address := freeAddress(t)
			service := exec.Command(rig.agent)
			service.Dir, service.Stderr, service.Env = rig.repo, os.Stderr, rig.env(t, home, address)
			if err := service.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- service.Wait() }()
			defer func() { _ = service.Process.Kill() }()

			client := &http.Client{Transport: &http.Transport{Proxy: nil}}
			await(t, "the service", 10*time.Second, func() bool {
				response, err := client.Get("http://" + address + "/internal/healthz")
				if err == nil {
					_ = response.Body.Close()
				}
				return err == nil
			})
			response, err := client.Post("http://"+address+"/api/chats", "application/json", strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			var chat struct {
				ChatID string `json:"chat_id"`
			}
			err = json.NewDecoder(response.Body).Decode(&chat)
			_ = response.Body.Close()
			if err != nil || chat.ChatID == "" {
				t.Fatal("no chat", err)
			}
			go func() {
				if turn, err := client.Post("http://"+address+"/api/chats/"+chat.ChatID+"/messages",
					"application/json", strings.NewReader(`{"text": "记一笔"}`)); err == nil {
					_, _ = io.Copy(io.Discard, turn.Body)
					_ = turn.Body.Close()
				}
			}()
			seen := started(t, record)
			select {
			case <-rig.written:
			case <-time.After(10 * time.Second):
				t.Fatal("the write never arrived")
			}

			if err := service.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			await(t, "Pi to be gone", 10*time.Second, func() bool { return exited(seen.Pid) })
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the service did not exit")
			}
			await(t, "the audit row", 10*time.Second, func() bool { return len(rig.trades(t)) == before+1 })
			row := rig.trades(t)[before]
			if !strings.Contains(row, " 1 ") || !strings.Contains(row, "recorded") {
				t.Errorf("row %s", row)
			}
			await(t, "the tool process to exit", 10*time.Second, func() bool { return exited(seen.Server) })
		})
	}
}

// AC-1: a turn that times out while a write is running kills Pi alone; the write and its row both stay.
func TestTimeoutDuringToolCallKeepsAudit(t *testing.T) {
	rig := newProcessRig(t, 6*time.Second)
	home, record := rig.standIn(t, map[string]any{"hang": true, "call": trade, "call_async": true})
	t.Setenv("INVESTMENT_ASSISTANT_PI_DIR", home)
	workdir := t.TempDir()
	day, err := time.Parse(time.DateOnly, "2026-11-04")
	if err != nil {
		t.Fatal(err)
	}
	path, _, err := runtime.WriteMCPConfig(workdir, runtime.MCPInput{Session: basis.DateOf(day), Mode: "chat",
		AgentSession: "timeout-1", DatabaseURL: rig.url, PortfolioAddr: strings.TrimPrefix(rig.portfolio.URL, "http://"),
		ResearchAddr: strings.TrimPrefix(rig.research.URL, "http://"), ConfigPath: filepath.Join(rig.work, "none.json")})
	if err != nil {
		t.Fatal(err)
	}
	// the configuration names the running executable, which here is the test binary: point it at the compiled agent
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, strings.Replace(string(data), self, rig.agent, 1))

	events := make(chan runtime.Event, 64)
	if err := runtime.NewPi(rig.pi).Run(context.Background(), runtime.RunInput{Prompt: "记一笔", Workdir: workdir,
		Timeout: 4 * time.Second, Spec: runtime.Spec{Runtime: "pi", Provider: "p", Model: "m"}}, events); err != nil {
		t.Fatal(err)
	}
	close(events)
	var last runtime.Event
	for event := range events {
		last = event
	}
	if last.Kind != "error" || last.Text != "timeout" {
		t.Fatalf("ended with %+v", last)
	}
	select {
	case <-rig.written:
	default:
		t.Fatal("the write had not started when the turn timed out: the test proves nothing")
	}
	seen := started(t, record)
	await(t, "Pi to be gone", 2*time.Second, func() bool { return exited(seen.Pid) })
	await(t, "the audit row", 15*time.Second, func() bool { return len(rig.trades(t)) == 1 })
	if row := rig.trades(t)[0]; !strings.HasPrefix(row, "timeout-1 1 ") || !strings.Contains(row, "recorded") {
		t.Errorf("row %s", row)
	}
	await(t, "the tool process to exit", 10*time.Second, func() bool { return exited(seen.Server) })
}

// A signal to the tool surface itself (its group being stopped) does not cut the call in flight short either.
func TestMCPSignalFinishesTheCall(t *testing.T) {
	rig := newProcessRig(t, time.Second)
	envFile := filepath.Join(rig.work, "ia.env")
	write(t, envFile, "INVESTMENT_ASSISTANT_DATABASE_URL='"+rig.url+"'\nIA_PORTFOLIO_ADDR='"+
		strings.TrimPrefix(rig.portfolio.URL, "http://")+"'\n")
	for name, signal := range map[string]syscall.Signal{
		"SIGHUP": syscall.SIGHUP, "SIGINT": syscall.SIGINT, "SIGTERM": syscall.SIGTERM,
	} {
		t.Run(name, func(t *testing.T) {
			before := len(rig.trades(t))
			server := exec.Command(rig.agent, "mcp", "--session", "2026-11-04", "--mode", "chat", "--agent-session",
				"signal-"+name, "--env-file", envFile)
			server.Dir, server.Stderr, server.Env = rig.repo, os.Stderr, []string{"HOME=" + rig.work}
			in, err := server.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			out, err := server.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := server.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = server.Process.Kill() }()
			params, err := json.Marshal(trade)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.WriteString(in, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":`+
				string(params)+"}\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case <-rig.written:
			case <-time.After(10 * time.Second):
				t.Fatal("the write never arrived")
			}
			if err := server.Process.Signal(signal); err != nil {
				t.Fatal(err)
			}
			reply, err := bufio.NewReader(out).ReadString('\n')
			if err != nil || !strings.Contains(reply, `\"ref\": \"call:1\"`) {
				t.Fatalf("reply %q %v", reply, err)
			}
			if err := server.Wait(); err != nil {
				t.Fatalf("exit: %v", err)
			}
			if len(rig.trades(t)) != before+1 {
				t.Errorf("rows %v", rig.trades(t))
			}
		})
	}
}

// AC-3: `agent brief run` stops its session on SIGHUP like on SIGINT, and leaves no Pi behind.
func TestBriefCommandHandlesSIGHUP(t *testing.T) {
	rig := newProcessRig(t, 0)
	home, record := rig.standIn(t, map[string]any{"hang": true})
	command := exec.Command(rig.agent, "brief", "run", "--session", "2026-11-04")
	var out bytes.Buffer
	command.Dir, command.Stderr, command.Stdout = rig.repo, os.Stderr, &out
	command.Env = rig.env(t, home, "127.0.0.1:0")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	defer func() { _ = command.Process.Kill() }()
	seen := started(t, record)
	if err := command.Process.Signal(syscall.SIGHUP); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("brief run did not stop")
	}
	await(t, "Pi to be gone", 10*time.Second, func() bool { return exited(seen.Pid) })
	if !strings.Contains(out.String(), `"error":"cancelled"`) {
		t.Errorf("printed %q", out.String())
	}
}
