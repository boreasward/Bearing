package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

// ToolEnv is what the host binds a run of tools to; the model cannot change it.
type ToolEnv struct {
	Session      basis.Date
	CutoffAt     time.Time // fixed when the run starts
	Mode         string    // brief | chat
	AgentSession string
	Cfg          config.Assistant
}

// ToolService is a service that runs the tools whose data it owns.
type ToolService interface {
	Tool(ctx context.Context, name string, req toolapi.Request) (toolapi.Result, error)
}

// Dispatcher checks a call, runs it where it belongs and records it.
type Dispatcher struct {
	DB           *gorm.DB
	Portfolio    ToolService
	Research     ToolService
	KnowledgeDir string // docs/knowledge of the repository, for get_concept

	cards sync.Mutex
	known *catalog
}

// portfolioTools are the tools of the portfolio service; every other remote tool is research's.
var portfolioTools = []string{
	"get_plans", "get_account", "compute_plan_levels", "save_plan", "save_holding_review", "record_trade",
	"record_cash_flow", "record_equity", "confirm_stop_order", "raise_stop", "cancel_plan", "void_record",
}

// citing are the tools that check the citations against the calls of this agent session.
var citing = []string{"save_verdict", "save_plan", "save_holding_review"}

// hostPlanArgs are the numbers of a plan that only the host computes.
var hostPlanArgs = []string{
	"levels", "stop", "target1", "target2", "target3", "shares", "quantity", "max_hold_sessions",
}

// refusal is a failed call: the text of the envelope and the detail that goes with some.
type refusal struct {
	message string
	detail  json.RawMessage
}

func (r *refusal) Error() string { return r.message }

func refuse(format string, args ...any) error { return &refusal{message: fmt.Sprintf(format, args...)} }

// Call runs one tool and returns its envelope: {"ref", "data"}, or {"ref", "error"[, "detail"]}. The data is the JSON
// the record was hashed over. Every call, refused ones too, is one row of v3_tool_calls.
func (d *Dispatcher) Call(ctx context.Context, env ToolEnv, name string, args json.RawMessage) map[string]any {
	object, ok := argumentsOf(args)
	if !ok {
		return d.finish(ctx, env, name, json.RawMessage("{}"), nil, refuse("invalid_argument: arguments 必须是对象"))
	}
	stored := args
	if len(bytes.TrimSpace(stored)) == 0 {
		stored = json.RawMessage("{}")
	}
	data, err := func() (data any, err error) {
		defer func() {
			if failure := recover(); failure != nil {
				err = fmt.Errorf("%v", failure)
			}
		}()
		return d.run(ctx, env, name, object, stored)
	}()
	return d.finish(ctx, env, name, stored, data, err)
}

// argumentsOf reads the arguments as the object they must be; nothing is the empty object.
func argumentsOf(args json.RawMessage) (pyapi.Object, bool) {
	if len(bytes.TrimSpace(args)) == 0 {
		return pyapi.Object{}, true
	}
	if pyapi.KindOf(args) != pyapi.KindObject {
		return pyapi.Object{}, false
	}
	object, err := pyapi.ParseObject(args)
	return object, err == nil
}

func (d *Dispatcher) run(ctx context.Context, env ToolEnv, name string, args pyapi.Object, raw json.RawMessage) (any, error) {
	i := slices.IndexFunc(Defs, func(def Def) bool { return def.Name == name })
	if i < 0 {
		return nil, refuse("unknown_tool")
	}
	if !slices.Contains(Defs[i].Modes, env.Mode) {
		return nil, refuse("not_available_in_mode")
	}
	if err := checkArgs(Defs[i], args); err != nil {
		return nil, err
	}
	switch name {
	case "get_concept":
		id, _ := args.Decoded("concept_id").(string)
		return d.concept(id)
	case "save_summary":
		text, _ := args.Decoded("text").(string)
		return d.saveSummary(ctx, env, text)
	}
	return d.remote(ctx, env, name, raw)
}

// checkArgs holds the arguments to the tool's schema: first the extra names, then the missing ones, then the types.
func checkArgs(def Def, args pyapi.Object) error {
	var schema struct {
		Properties map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(def.Schema, &schema); err != nil {
		return fmt.Errorf("schema of %s: %w", def.Name, err)
	}
	for _, key := range args.Keys {
		if _, ok := schema.Properties[key]; ok {
			continue
		}
		if def.Name == "save_plan" && slices.Contains(hostPlanArgs, key) {
			return refuse("invalid_argument: %s 由宿主计算，agent 不能指定", key)
		}
		return refuse("unknown_argument: %s", key)
	}
	for _, key := range schema.Required {
		if !args.Has(key) {
			return refuse("missing_argument: %s", key)
		}
	}
	for _, key := range args.Keys {
		kind, expected := pyapi.KindOf(args.Raw(key)), schema.Properties[key].Type
		var fits bool
		switch expected {
		case "integer":
			fits = kind == pyapi.KindInt
		case "number":
			fits = kind == pyapi.KindInt || kind == pyapi.KindFloat
		case "boolean":
			fits = kind == pyapi.KindBool
		case "string":
			fits = kind == pyapi.KindString
		case "array":
			fits = kind == pyapi.KindArray
		case "object":
			fits = kind == pyapi.KindObject
		default:
			fits = true
		}
		if !fits {
			return refuse("invalid_argument: %s 的类型需为 %s", key, expected)
		}
	}
	return nil
}

// remote asks the owning service; no answer from it is "unavailable".
func (d *Dispatcher) remote(ctx context.Context, env ToolEnv, name string, args json.RawMessage) (any, error) {
	owner := d.Research
	if slices.Contains(portfolioTools, name) {
		owner = d.Portfolio
	}
	if owner == nil {
		return nil, refuse("unavailable")
	}
	refs := []string{}
	if slices.Contains(citing, name) {
		// the table only grows, so reading before the call is reading in it
		known, err := repository.ToolCallRefs(d.DB.WithContext(ctx), env.AgentSession)
		if err != nil {
			return nil, err
		}
		refs = append(refs, known...)
	}
	result, err := owner.Tool(ctx, name, toolapi.Request{
		Ctx: toolapi.Ctx{
			Session: env.Session.String(), CutoffAt: env.CutoffAt.UTC().Format(time.RFC3339Nano), Mode: env.Mode,
			Origin: env.Mode, AgentSession: env.AgentSession, KnownRefs: refs,
		},
		Args: args,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "agent: tool %s: %v\n", name, err)
		if toolapi.TimedOut(err) { // not "unavailable": the owner may have done it, so it must not just be repeated
			return nil, refuse("timeout")
		}
		return nil, refuse("unavailable")
	}
	if result.Error != "" {
		return nil, &refusal{message: result.Error, detail: result.Detail}
	}
	return result.Data, nil
}

// failureOf is the envelope text of a failed call (the except clauses of dispatch.call).
func failureOf(err error) *refusal {
	var coded *refusal
	if errors.As(err, &coded) {
		return coded
	}
	var refused *pyapi.Error // a ValueError: answered as worded
	if errors.As(err, &refused) {
		message, _, _ := refused.Refusal()
		return &refusal{message: message}
	}
	if toolapi.Unavailable(err) {
		return &refusal{message: "unavailable"}
	}
	return &refusal{message: toolapi.Failure(err)}
}
