package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// The fake runtime (runtime/fake.py): it replays a script — fixed text, tool calls, errors — with no model and no
// subprocess. Without an injected script (see fake_script.go) a turn is just done.

// ScriptItem is either an event or, when Call is set, one tool call.
type ScriptItem struct {
	Kind  string          `json:"kind"`
	Text  string          `json:"text"`
	Usage map[string]int  `json:"usage"`
	Call  string          `json:"call"`
	Args  json.RawMessage `json:"args"`
}

// Script is what the fake replays; Delay passes before every item.
type Script struct {
	Delay time.Duration
	Items []ScriptItem
	// Once: a second run of the same runtime fails instead of replaying (the shadow run of the daily job).
	Once bool
}

// LoadScript reads a script file (the format of contracts/agent/fake_scripts/).
func LoadScript(path string) (Script, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Script{}, err
	}
	var file struct {
		DelaySeconds float64      `json:"delay_seconds"`
		Items        []ScriptItem `json:"items"`
		Once         bool         `json:"once"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return Script{}, fmt.Errorf("%s: %w", path, err)
	}
	return Script{Delay: time.Duration(file.DelaySeconds * float64(time.Second)), Items: file.Items, Once: file.Once}, nil
}

// ToolEnv is the session a tool call runs as.
type ToolEnv struct {
	Session      basis.Date
	CutoffAt     time.Time // the data cutoff, fixed at the first call of the run
	Mode         string    // brief | chat
	AgentSession string
}

// ToolCaller runs one tool and returns its envelope ({"ref", "data"} or {"ref", "error"}).
type ToolCaller func(ctx context.Context, env ToolEnv, tool string, args json.RawMessage) map[string]any

type fakeRuntime struct {
	script Script
	caller ToolCaller
	played atomic.Bool
}

// NewFake replays script; the tool calls in it go through caller.
func NewFake(script Script, caller ToolCaller) Runtime {
	return &fakeRuntime{script: script, caller: caller}
}

func (f *fakeRuntime) Name() string { return "fake" }

func (f *fakeRuntime) Run(ctx context.Context, in RunInput, out chan<- Event) error {
	if f.played.Swap(true) && f.script.Once {
		return errors.New("影子脚本已放完")
	}
	started := time.Now()
	terminal := false
	var env *ToolEnv // read once: one agent session per run
	for _, item := range f.script.Items {
		if ctx.Err() != nil {
			out <- Event{Kind: "cancelled"}
			return nil
		}
		if time.Since(started) >= in.Timeout {
			out <- Event{Kind: "error", Text: "timeout"}
			return nil
		}
		time.Sleep(f.script.Delay) // like Python's sleep, not interrupted: the item still comes, then the cancel
		if item.Call == "" {
			event := Event{Kind: item.Kind, Text: item.Text, Usage: item.Usage}
			terminal = terminal || event.Terminal()
			out <- event
			continue
		}
		if f.caller == nil {
			return errors.New("the fake runtime has no tool caller for the calls of its script")
		}
		if env == nil {
			configured, err := sessionOf(in.Workdir)
			if err != nil {
				return err
			}
			configured.CutoffAt = fakeNow()
			env = &configured
		}
		args := item.Args
		if args == nil {
			args = json.RawMessage("{}")
		}
		out <- Event{Kind: "tool_start", Tool: item.Call}
		envelope := f.caller(context.WithoutCancel(ctx), *env, item.Call, args) // a started call finishes
		ref, _ := envelope["ref"].(string)
		out <- Event{Kind: "tool_end", Tool: item.Call, Ref: ref}
		if failure, _ := envelope["error"].(string); failure != "" {
			out <- Event{Kind: "text", Text: "[" + item.Call + " 失败] " + failure}
		}
	}
	if !terminal {
		out <- Event{Kind: "done"}
	}
	return nil
}

// sessionOf is the session the host has just configured in <workdir>/.pi/mcp.json.
func sessionOf(workdir string) (ToolEnv, error) {
	data, err := os.ReadFile(filepath.Join(workdir, ".pi", "mcp.json"))
	if err != nil {
		return ToolEnv{}, err
	}
	var file mcpFile
	if err := json.Unmarshal(data, &file); err != nil {
		return ToolEnv{}, err
	}
	args := file.Servers.IA.Args
	options := map[string]string{}
	for i := 0; i+1 < len(args); i++ {
		options[args[i]] = args[i+1]
	}
	day, err := time.Parse(time.DateOnly, options["--session"])
	if err != nil {
		return ToolEnv{}, fmt.Errorf("mcp.json: --session: %w", err)
	}
	return ToolEnv{Session: basis.DateOf(day), Mode: options["--mode"], AgentSession: options["--agent-session"]}, nil
}
