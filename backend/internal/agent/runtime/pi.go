package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The Pi runtime (runtime/pi.py): one Pi process per turn. Success is judged from the event stream, never from the
// exit status. The field names are those of Pi 1.5.0, recorded in testdata/fixtures/pi_events/.

const (
	pollInterval = 100 * time.Millisecond // how finely a timeout is noticed
	reapWait     = 5 * time.Second        // how long a finished or killed process is waited for
	defaultPiBin = "~/.local/bin/pi"
	toolPrefix   = "mcp__ia__"
)

// PiBinary is the launcher: INVESTMENT_ASSISTANT_PI_BIN, else ~/.local/bin/pi.
func PiBinary() string { return expandUser(envOr("INVESTMENT_ASSISTANT_PI_BIN", defaultPiBin)) }

// live are the Pi processes that are running.
var live = struct {
	sync.Mutex
	running map[*process]bool
}{running: map[*process]bool{}}

// KillAll kills every running Pi process and waits for them; the service calls it before it exits. What they started
// is left to finish: it sees its pipes close.
func KillAll() {
	live.Lock()
	running := slices.Collect(maps.Keys(live.running))
	live.Unlock()
	for _, p := range running {
		p.kill()
	}
}

type pi struct{ binary string }

// NewPi runs the launcher at binary; empty means PiBinary at the time of the turn.
func NewPi(binary string) Runtime { return &pi{binary: binary} }

func (p *pi) Name() string { return "pi" }

// buildEnv is the allow list: HOME, a fixed PATH, the inherited proxy variables and the two PI_ variables; extra last.
func buildEnv(extra map[string]string) []string {
	home := os.Getenv("HOME")
	env := []string{"HOME=" + home, "PATH=" + home + "/.local/bin:/opt/homebrew/bin:/usr/bin:/bin:/usr/sbin:/sbin"}
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.Contains(strings.ToLower(name), "proxy") {
			env = append(env, entry)
		}
	}
	env = append(env, "PI_CODING_AGENT_DIR="+DefaultPiDir(), "PI_SKIP_VERSION_CHECK=1")
	for name, value := range extra {
		env = append(env, name+"="+value) // the last entry of a name wins
	}
	return env
}

func (p *pi) Run(ctx context.Context, in RunInput, out chan<- Event) error {
	binary := p.binary
	if binary == "" {
		binary = PiBinary()
	}
	args := []string{"--mode", "json", "--approve", "--no-extensions", "-e", "builtin:mcp", "--no-skills",
		"--no-prompt-templates", "--no-themes", "--no-context-files", "--tools", toolPrefix + "*",
		"--provider", in.Spec.Provider, "--model", in.Spec.Model}
	if in.SessionID == "" {
		args = append(args, "--no-session")
	} else {
		args = append(args, "--session-dir", filepath.Join(in.Workdir, "sessions"), "--session-id", in.SessionID)
	}
	args = append(args, "--", in.Prompt) // a question may start with "-"; Pi takes everything after "--" as messages

	process, err := start(binary, args, in.Workdir, buildEnv(in.EnvExtra))
	if err != nil {
		return err // as Python words it in the error frame
	}
	defer process.reap() // on every path: Pi never outlives the turn

	total := map[string]int{"input": 0, "output": 0, "total": 0}
	var stopReason, errorMessage string
	finished := runLoop(ctx, process, in.Timeout, out, func(line []byte) {
		record, ok := parseRecord(line)
		if !ok {
			return
		}
		if record.event.Kind == "usage" {
			for key := range total {
				total[key] += record.event.Usage[key]
			}
			stopReason, errorMessage = record.stopReason, record.errorMessage
		}
		out <- record.event
	})
	if !finished {
		return nil
	}
	if stopReason == "error" {
		if errorMessage == "" {
			errorMessage = "error"
		}
		out <- Event{Kind: "error", Text: errorMessage}
		return nil
	}
	out <- Event{Kind: "done", Usage: total}
	return nil
}

// runLoop drains proc.lines until EOF, context cancellation, or timeout. On cancellation or timeout it reaps proc,
// emits the terminal event, and returns false. When the stream closes and proc exits within reapWait it returns true.
func runLoop(ctx context.Context, proc *process, timeout time.Duration, out chan<- Event, onLine func([]byte)) bool {
	cancelled := func() {
		proc.reap()
		out <- Event{Kind: "cancelled"}
	}
	timedOut := func() {
		proc.reap()
		out <- Event{Kind: "error", Text: "timeout"}
	}
	deadline := time.Now().Add(timeout)
	for open := true; open; {
		if ctx.Err() != nil {
			cancelled()
			return false
		}
		select {
		case <-ctx.Done():
		case line, more := <-proc.lines:
			if !more {
				open = false
				break
			}
			onLine(line)
		case <-time.After(pollInterval): // as in Python, a deadline is only noticed while the stream is quiet
			if !time.Now().Before(deadline) {
				timedOut()
				return false
			}
		}
	}
	select { // the stream is closed: the process should be exiting
	case <-proc.exited:
		return true
	case <-time.After(reapWait):
		timedOut()
		return false
	}
}

// process is a started Pi, with its stdout as lines.
type process struct {
	guard  *guarded
	lines  chan []byte
	exited chan struct{}
	stop   chan struct{}
	stdout *os.File
	once   sync.Once
}

func start(binary string, args []string, dir string, env []string) (*process, error) {
	read, write, err := os.Pipe() // an own pipe: Wait must not close it while lines are still being read
	if err != nil {
		return nil, err
	}
	guard, err := startGuarded(binary, args, dir, env, write)
	_ = write.Close()
	if err != nil {
		_ = read.Close()
		return nil, err
	}
	p := &process{guard: guard, lines: make(chan []byte, 64), exited: make(chan struct{}),
		stop: make(chan struct{}), stdout: read}
	live.Lock()
	live.running[p] = true
	live.Unlock()
	go func() {
		_ = guard.cmd.Wait()
		close(p.exited)
	}()
	go func() {
		defer close(p.lines)
		reader := bufio.NewReader(read)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				select {
				case p.lines <- line:
				case <-p.stop:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return p, nil
}

// kill ends Pi, as proc.kill() does, and waits for it.
func (p *process) kill() {
	_ = p.guard.lifeline.Close() // closing twice is only an error
	select {
	case <-p.exited:
	case <-time.After(reapWait):
		_ = p.guard.cmd.Process.Kill()
	}
}

// reap kills Pi if it is still running and lets go of its output, once.
func (p *process) reap() {
	p.once.Do(func() {
		p.kill()
		live.Lock()
		delete(live.running, p)
		live.Unlock()
		close(p.stop)
		_ = p.stdout.Close() // also ends the reader when something Pi started still holds the pipe
	})
}

// piRecord is one line of the stream that means something to the host.
type piRecord struct {
	event        Event
	stopReason   string
	errorMessage string
}

// parseRecord reads one JSONL record; a diagnostic or broken line is skipped.
func parseRecord(line []byte) (piRecord, bool) {
	var event map[string]any
	if !utf8.Valid(line) || json.Unmarshal(line, &event) != nil {
		return piRecord{}, false
	}
	switch kind, _ := event["type"].(string); kind {
	case "message_update":
		update, _ := event["assistantMessageEvent"].(map[string]any)
		delta, _ := update["delta"].(string)
		if update["type"] != "text_delta" || delta == "" {
			return piRecord{}, false
		}
		return piRecord{event: Event{Kind: "text", Text: delta}}, true
	case "tool_execution_start", "tool_execution_end":
		name := ""
		if value := event["toolName"]; value != nil {
			name = fmt.Sprint(value)
		}
		name = strings.TrimPrefix(name, toolPrefix)
		if kind == "tool_execution_start" {
			return piRecord{event: Event{Kind: "tool_start", Tool: name}}, true
		}
		return piRecord{event: Event{Kind: "tool_end", Tool: name, Ref: refOf(event["result"])}}, true
	case "message_end":
		message, _ := event["message"].(map[string]any)
		if message["role"] != "assistant" {
			return piRecord{}, false
		}
		usage, _ := message["usage"].(map[string]any)
		out := piRecord{event: Event{Kind: "usage", Usage: map[string]int{
			"input": intOf(usage["input"]), "output": intOf(usage["output"]), "total": intOf(usage["totalTokens"]),
		}}}
		out.stopReason, _ = message["stopReason"].(string)
		out.errorMessage, _ = message["errorMessage"].(string)
		return out, true
	}
	return piRecord{}, false
}

// refOf is the call:N of the first text envelope in a tool result that carries one.
func refOf(result any) string {
	body, _ := result.(map[string]any)
	content, _ := body["content"].([]any)
	for _, item := range content {
		entry, _ := item.(map[string]any)
		text, isText := entry["text"].(string)
		if entry["type"] != "text" || !isText {
			continue
		}
		var envelope map[string]any
		if json.Unmarshal([]byte(text), &envelope) != nil {
			continue
		}
		if ref, ok := envelope["ref"].(string); ok && strings.HasPrefix(ref, "call:") {
			return ref
		}
	}
	return ""
}

// intOf is int(value or 0).
func intOf(value any) int {
	switch v := value.(type) {
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}
