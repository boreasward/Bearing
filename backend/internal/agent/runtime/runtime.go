package runtime

import (
	"context"
	"time"
)

// Event is one event of a conversation turn.
type Event struct {
	Kind  string         // start text tool_start tool_end usage done error cancelled
	Text  string         // the agent session of start, a text delta, why an error
	Tool  string         // of tool_start and tool_end
	Ref   string         // call:N of tool_end, empty when the tool surface answered none
	Usage map[string]int // input output total, of usage and done
}

// Terminal reports an event that ends a turn.
func (e Event) Terminal() bool { return e.Kind == "done" || e.Kind == "error" || e.Kind == "cancelled" }

// Spec is which runtime, provider and model a conversation uses.
type Spec struct{ Runtime, Provider, Model string }

// RunInput is one turn.
type RunInput struct {
	Prompt    string
	Workdir   string
	SessionID string // "" runs without a session (--no-session)
	Timeout   time.Duration
	Spec      Spec
	EnvExtra  map[string]string
}

// Runtime hands a prompt to an agent and streams its answer.
type Runtime interface {
	Name() string
	// Run sends the events of one turn to out, ending with one terminal event, and does not close out. Cancelling ctx
	// is how a turn is cancelled, so the caller keeps receiving until Run returns. The error means the runtime could
	// not run at all.
	Run(ctx context.Context, in RunInput, out chan<- Event) error
}
