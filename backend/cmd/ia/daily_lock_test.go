package main

// The daily job against the other ways into a session, each a process of its own: one lock, both languages. The
// gateway, the agent, the scheduler and ia are compiled; research and portfolio are stand-ins that can hold a step.
// Every Pi is the stand-in of the agent's tests.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

const lockSession = "2026-11-06" // a Friday: the weekly report is a step too

type lockRig struct {
	t                            *testing.T
	url, work, repo, runtime     string
	python, ia, agent, pi, piDir string
	conn                         *gorm.DB
	agentAddr, gatewayAddr       string
	schedulerAddr, pythonAddr    string
	chat, sink                   string
	environment                  []string

	mu       sync.Mutex
	complete bool                     // what get_agenda says
	holds    map[string]chan struct{} // step → closed when the test lets it go on
	reached  map[string]bool
	asked    []string
}

func python(t *testing.T) string {
	t.Helper()
	interpreter := os.Getenv("IA_TEST_PYTHON")
	if interpreter == "" {
		t.Skip("IA_TEST_PYTHON is not set: no Python interpreter to compare with")
	}
	return interpreter
}

// ownDatabase is a database of its own: the Python page service cannot be pointed at a schema.
func ownDatabase(t *testing.T) (string, *gorm.DB) {
	t.Helper()
	const name = "p5_lock"
	admin, _ := dbtest.Schema(t)
	drop := "DROP DATABASE IF EXISTS " + name + " WITH (FORCE)"
	for _, statement := range []string{drop, "CREATE DATABASE " + name} {
		if err := admin.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		if err := admin.Exec(drop).Error; err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	parsed, err := url.Parse(os.Getenv(dbtest.URLEnv))
	if err != nil {
		t.Fatal(err)
	}
	parsed.Path = "/" + name
	conn, err := db.Open(parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	})
	return parsed.String(), conn
}

func buildBinary(t *testing.T, out, pkg string, args ...string) string {
	t.Helper()
	command := exec.Command("go", append(append([]string{"build"}, args...), "-o", out, pkg)...)
	command.Dir = filepath.Join(contracttest.Root(t), "backend")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build %s: %v\n%s", pkg, err, output)
	}
	return out
}

func freeAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func until(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(within); !ok(); time.Sleep(25 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %s waiting for %s", within, what)
		}
	}
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func newLockRig(t *testing.T) *lockRig {
	t.Helper()
	r := &lockRig{t: t, python: python(t), holds: map[string]chan struct{}{}, reached: map[string]bool{}}
	r.url, r.conn = ownDatabase(t)
	root := contracttest.Root(t)
	if _, err := db.Migrate(r.conn, filepath.Join(root, "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	seed, err := os.ReadFile(filepath.Join(root, "contracts", "mcp", "seed.sql"))
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{string(seed),
		"INSERT INTO v3_settings (key, value) VALUES ('runtime', 'pi'), ('provider', 'p'), ('model', 'm') " +
			"ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value"} {
		if err := r.conn.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}
	r.work = t.TempDir()
	r.repo, r.runtime, r.piDir = filepath.Join(r.work, "repo"), filepath.Join(r.work, "runtime"), filepath.Join(r.work, "pi-home")
	for _, dir := range []string{"backend/migrations"} {
		if err := os.MkdirAll(filepath.Join(r.repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"playbook.md", "instructions.md"} {
		content, err := os.ReadFile(filepath.Join(root, "agent", name))
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(r.repo, "agent", name), string(content))
	}
	r.ia = buildBinary(t, filepath.Join(r.work, "ia"), "./cmd/ia", "-tags", "fakescript")
	r.agent = buildBinary(t, filepath.Join(r.work, "agent"), "./cmd/agent")
	r.pi = buildBinary(t, filepath.Join(r.work, "pi"), "./internal/agent/runtime/testdata/fakepi")
	gateway := buildBinary(t, filepath.Join(r.work, "gateway"), "./cmd/gateway")
	scheduler := buildBinary(t, filepath.Join(r.work, "scheduler"), "./cmd/scheduler", "-tags", "fakescript") // for the sink

	others := httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(func() {
		r.releaseAll()
		others.Close()
	})
	address := strings.TrimPrefix(others.URL, "http://")
	r.agentAddr, r.gatewayAddr, r.schedulerAddr, r.pythonAddr = freeAddr(t), freeAddr(t), freeAddr(t), freeAddr(t)
	r.sink = filepath.Join(r.work, "sink")
	if err := syscall.Mkfifo(r.sink, 0o600); err != nil { // a push waits until the test reads it
		t.Fatal(err)
	}
	_, gatewayPort, _ := net.SplitHostPort(r.gatewayAddr)
	r.environment = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + r.work, "TMPDIR=" + r.work, "PYTHONDONTWRITEBYTECODE=1",
		"INVESTMENT_ASSISTANT_DATABASE_URL=" + r.url, "INVESTMENT_ASSISTANT_CONFIG=" + filepath.Join(r.work, "none.json"),
		"INVESTMENT_ASSISTANT_PI_BIN=" + r.pi, "INVESTMENT_ASSISTANT_PI_DIR=" + r.piDir,
		"INVESTMENT_ASSISTANT_RUNTIME_BASE=" + r.runtime,
		"IA_AGENT_ADDR=" + r.agentAddr, "IA_RESEARCH_ADDR=" + address, "IA_PORTFOLIO_ADDR=" + address,
		"IA_MARKETDATA_ADDR=" + address, "IA_SCHEDULER_ADDR=" + r.schedulerAddr, "IA_SERVER_PORT=" + gatewayPort,
		"IA_PYTHON_UPSTREAM=http://127.0.0.1:1", "IA_STATIC_DIR=" + r.work, "SERVER_PWD=pw", "HERMES_DASHBOARD_USER=u",
		"IA_DAILY_NOW=2026-11-07T03:30:00Z", "IA_NOTIFY_SINK=" + r.sink,
	}
	r.start(r.repo, r.agentAddr, r.agent)
	r.start(r.repo, r.gatewayAddr, gateway)
	r.start(r.repo, r.schedulerAddr, scheduler)
	host, port, _ := net.SplitHostPort(r.pythonAddr)
	r.start(root, r.pythonAddr, r.python, "-c", "import uvicorn; from investment_assistant.api.app import create_app; "+
		"uvicorn.run(create_app(), host='"+host+"', port="+port+", log_level='warning')")

	status, body := r.post("http://"+r.gatewayAddr+"/api/chats", `{}`)
	var chat struct {
		ChatID string `json:"chat_id"`
	}
	if err := json.Unmarshal([]byte(body), &chat); err != nil || chat.ChatID == "" {
		t.Fatalf("no chat: %d %s", status, body)
	}
	r.chat = chat.ChatID
	return r
}

// start runs a service until the test ends and waits until it listens.
func (r *lockRig) start(dir, address, name string, args ...string) {
	r.t.Helper()
	service := exec.Command(name, args...)
	var log bytes.Buffer
	service.Dir, service.Env, service.Stderr, service.Stdout = dir, r.environment, &log, &log
	if err := service.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() {
		_ = service.Process.Signal(os.Interrupt)
		_ = service.Wait()
		if r.t.Failed() {
			r.t.Logf("%s:\n%s", filepath.Base(name), log.String())
		}
	})
	until(r.t, filepath.Base(name), 30*time.Second, func() bool {
		connection, err := net.DialTimeout("tcp", address, time.Second)
		if err == nil {
			_ = connection.Close()
		}
		return err == nil
	})
}

func (r *lockRig) hold(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.holds[step] = make(chan struct{})
}

func (r *lockRig) wait(step string) {
	r.mu.Lock()
	held := r.holds[step]
	r.reached[step] = true
	r.mu.Unlock()
	if held != nil {
		<-held
	}
}

func (r *lockRig) release(step string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if held := r.holds[step]; held != nil {
		close(held)
		delete(r.holds, step)
	}
}

func (r *lockRig) releaseAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for step, held := range r.holds {
		close(held)
		delete(r.holds, step)
	}
}

func (r *lockRig) at(step string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reached[step]
}

// serve is research, portfolio and marketdata.
func (r *lockRig) serve(w http.ResponseWriter, request *http.Request) {
	_, _ = io.Copy(io.Discard, request.Body)
	w.Header().Set("Content-Type", "application/json")
	r.mu.Lock()
	r.asked = append(r.asked, request.URL.Path)
	r.mu.Unlock()
	out := map[string]any{"status": "ok"}
	switch request.URL.Path {
	case "/internal/dbid":
		print, err := db.Fingerprint(r.conn)
		if err != nil {
			r.t.Error(err)
		}
		out = map[string]any{"fingerprint": print}
	case "/internal/facts/run": // the collection and the facts
		r.wait("facts")
		if err := r.conn.Exec("INSERT INTO v3_runs (run_id, session, trigger, status, draft_md, started_at, finished_at) "+
			"VALUES ('lock-run', ?, 'scheduled', 'ok', 'd', now(), now()) ON CONFLICT (run_id) DO NOTHING", lockSession).Error; err != nil {
			r.t.Error(err)
		}
		out = map[string]any{"session": lockSession, "status": "ok", "run_id": "lock-run", "draft_md": "d",
			"draft_path": filepath.Join(r.runtime, "briefs", lockSession+".draft.md")}
	case "/internal/tools/get_agenda": // asked by the agent's session
		r.wait("session")
		r.mu.Lock()
		out = map[string]any{"data": map[string]any{"complete": r.complete}}
		r.mu.Unlock()
	case "/internal/signals/close-unprocessed":
		out = map[string]any{"closed": 0}
	case "/internal/brief/render":
		r.wait("render")
		out = map[string]any{"markdown": "m\n", "discord_lines": []string{"x"}}
	case "/internal/weekly":
		r.wait("weekly")
		out = map[string]any{"markdown": "w\n"}
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (r *lockRig) post(url, body string) (int, string) {
	r.t.Helper()
	request, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		r.t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.SetBasicAuth("u", "pw")
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{Proxy: nil}}
	response, err := client.Do(request)
	if err != nil {
		r.t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		r.t.Fatal(err)
	}
	return response.StatusCode, string(data)
}

// command runs a command to its end.
func (r *lockRig) command(dir, name string, args ...string) (int, string, string) {
	r.t.Helper()
	command := exec.Command(name, args...)
	var out, errOut bytes.Buffer
	command.Dir, command.Env, command.Stdout, command.Stderr = dir, r.environment, &out, &errOut
	err := command.Run()
	var exited *exec.ExitError
	if err != nil && !errors.As(err, &exited) {
		r.t.Fatal(err)
	}
	return command.ProcessState.ExitCode(), out.String(), errOut.String()
}

type daily struct {
	command     *exec.Cmd
	out, errOut bytes.Buffer
	done        chan error
}

func (r *lockRig) startDaily() *daily {
	r.t.Helper()
	d := &daily{command: exec.Command(r.ia, "daily", "run"), done: make(chan error, 1)}
	d.command.Dir, d.command.Env, d.command.Stdout, d.command.Stderr = r.repo, r.environment, &d.out, &d.errOut
	if err := d.command.Start(); err != nil {
		r.t.Fatal(err)
	}
	go func() { d.done <- d.command.Wait() }()
	r.t.Cleanup(func() { _ = d.command.Process.Kill() })
	return d
}

// drain reads one pushed message from the pipe the sink writes to. It reads until the sink closes its end: stopping
// at the newline would let the next drain open the pipe while this writer is still open, see only that writer
// close, and get EOF, with the next message then going to nobody.
func (r *lockRig) drain() {
	r.t.Helper()
	pipe, err := os.Open(r.sink)
	if err != nil {
		r.t.Fatal(err)
	}
	defer pipe.Close()
	if message, err := io.ReadAll(pipe); err != nil || !bytes.HasSuffix(message, []byte("\n")) {
		r.t.Fatalf("pushed %q, %v", message, err)
	}
}

// chatsRefused sends a message through each way into a chat while step of the job is running.
func (r *lockRig) chatsRefused(step string) {
	r.t.Helper()
	for name, url := range map[string]string{"gateway": "http://" + r.gatewayAddr, "python page service": "http://" + r.pythonAddr} {
		status, body := r.post(url+"/api/chats/"+r.chat+"/messages", `{"text":"在吗"}`)
		if status != 409 || !strings.Contains(body, "brief_running") {
			r.t.Errorf("%s, chat through the %s: %d %s", step, name, status, body)
		}
	}
}

// refused is every other way into a session, tried while step of the job is running.
func (r *lockRig) refused(step string) {
	r.t.Helper()
	root := contracttest.Root(r.t)
	r.chatsRefused(step)
	if code, out, errOut := r.command(root, r.python, "-m", "investment_assistant.daily", "run", "--no-collect"); code != 3 ||
		!strings.Contains(out, `"status": "busy"`) {
		r.t.Errorf("%s, the Python daily run: %d %s %s", step, code, out, errOut)
	}
	if code, out, errOut := r.command(r.repo, r.ia, "daily", "run"); code != 3 || !strings.Contains(out, `"status": "busy"`) {
		r.t.Errorf("%s, a second ia daily run: %d %s %s", step, code, out, errOut)
	}
	if status, body := r.post("http://"+r.schedulerAddr+"/internal/daily/run", `{}`); status != 409 {
		r.t.Errorf("%s, the trigger: %d %s", step, status, body)
	}
	for _, body := range []string{`{"session":"` + lockSession + `"}`, `{"session":"` + lockSession + `","lease":"guessed"}`} {
		if status, answer := r.post("http://"+r.agentAddr+"/internal/brief/run", body); status != 409 {
			r.t.Errorf("%s, a brief session without the lease: %d %s", step, status, answer)
		}
	}
	if code, out, errOut := r.command(r.repo, r.agent, "brief", "run", "--session", lockSession); code == 0 {
		r.t.Errorf("%s, agent brief run: %d %s %s", step, code, out, errOut)
	}
}

// AC-29 and AC-30.
func TestGoDailyBlocksEveryone(t *testing.T) {
	r := newLockRig(t)
	r.complete = true
	for _, step := range []string{"facts", "session", "render", "weekly"} {
		r.hold(step)
	}
	d := r.startDaily()
	for _, step := range []string{"facts", "session", "render"} {
		until(t, step, 30*time.Second, func() bool { return r.at(step) })
		r.refused(step)
		r.release(step)
	}
	until(t, "the final brief", 30*time.Second, func() bool {
		var n int
		r.conn.Raw("SELECT count(*) FROM v3_briefs WHERE final_md IS NOT NULL").Scan(&n)
		return n == 1
	})
	r.refused("push")
	r.drain()
	until(t, "weekly", 30*time.Second, func() bool { return r.at("weekly") })
	r.refused("weekly")
	r.release("weekly")
	r.drain()
	if err := <-d.done; err != nil || !strings.Contains(d.out.String(), `"status": "final"`) {
		t.Fatalf("%v %s %s", err, d.out.String(), d.errOut.String())
	}
}

// AC-71: the same when the run, and so the lock, is the scheduler service's.
func TestSchedulerRunBlocksChats(t *testing.T) {
	r := newLockRig(t)
	r.complete = true
	r.hold("facts")
	answered := make(chan string, 1)
	go func() {
		request, err := http.NewRequest(http.MethodPost, "http://"+r.schedulerAddr+"/internal/daily/run", strings.NewReader(`{}`))
		if err != nil {
			answered <- err.Error()
			return
		}
		client := &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{Proxy: nil}}
		response, err := client.Do(request)
		if err != nil {
			answered <- err.Error()
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		answered <- response.Status + " " + string(body)
	}()
	until(t, "facts", 30*time.Second, func() bool { return r.at("facts") })
	r.chatsRefused("facts, run by the scheduler")
	r.release("facts")
	r.drain() // the brief
	r.drain() // the weekly report
	if got := <-answered; !strings.HasPrefix(got, "200 ") || !strings.Contains(got, `"status":"final"`) {
		t.Errorf("the run: %s", got)
	}
}

// AC-31.
func TestPythonHoldsGoRefused(t *testing.T) {
	r := newLockRig(t)
	for _, kind := range []string{"brief", "chat"} {
		holder := exec.Command(r.python, "-c", "import sys; from investment_assistant.runtime import lock\n"+
			"with lock.acquire('"+kind+"'):\n    print('held', flush=True)\n    sys.stdin.read()")
		holder.Dir, holder.Env, holder.Stderr = contracttest.Root(t), r.environment, os.Stderr
		in, err := holder.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := holder.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := holder.Start(); err != nil {
			t.Fatal(err)
		}
		if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || line != "held\n" {
			t.Fatalf("%q %v", line, err)
		}
		code, stdout, errOut := r.command(r.repo, r.ia, "daily", "run")
		_ = in.Close()
		_ = holder.Wait()
		if code != 3 || stdout != `{"session": null, "status": "busy", "attempts": 0, "complete": false, "pushed": false, `+
			`"weekly_pushed": false, "brief_path": null}`+"\n" {
			t.Errorf("%s: %d %q %s", kind, code, stdout, errOut)
		}
	}
	var rows int
	r.conn.Raw("SELECT count(*) FROM v3_briefs").Scan(&rows)
	_, err := os.Stat(filepath.Join(r.runtime, "briefs"))
	r.mu.Lock()
	defer r.mu.Unlock()
	if rows != 0 || !os.IsNotExist(err) || len(r.asked) != 0 {
		t.Errorf("%d rows, briefs %v, asked %v", rows, err, r.asked)
	}
}

// AC-32: the process that holds the lock is killed during the session.
func TestInitiatorKilled(t *testing.T) {
	r := newLockRig(t)
	record := filepath.Join(r.work, "record.json")
	put(t, filepath.Join(r.piDir, "fake.json"), `{"hang": true, "record": "`+record+`"}`)
	d := r.startDaily()
	var pi struct {
		Pid int `json:"pid"`
	}
	until(t, "Pi", 30*time.Second, func() bool {
		data, err := os.ReadFile(record)
		return err == nil && json.Unmarshal(data, &pi) == nil && pi.Pid > 0
	})
	if err := d.command.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-d.done
	until(t, "Pi to be gone", 10*time.Second, func() bool { return syscall.Kill(pi.Pid, 0) == syscall.ESRCH })

	r.mu.Lock()
	r.complete = true
	r.mu.Unlock()
	again := r.startDaily()
	r.drain() // the brief
	r.drain() // the weekly report
	if err := <-again.done; err != nil || !strings.Contains(again.out.String(), `"status": "final"`) {
		t.Fatalf("%v %s %s", err, again.out.String(), again.errOut.String())
	}
}
