package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/runlock"
)

// StartChat opens a chat on the stored runtime settings (runtime/chat.start_chat); no_runtime_selected unless all
// three are set.
func StartChat(tx *gorm.DB) (*model.Chat, error) {
	spec, err := selectedRuntime(tx)
	if err != nil {
		return nil, err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, err
	}
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80 // uuid4().hex
	return repository.InsertChat(tx, hex.EncodeToString(id), spec.Runtime, spec.Provider, spec.Model)
}

// selectedRuntime is the runtime of the settings page; refused until all three of its values are chosen.
func selectedRuntime(tx *gorm.DB) (runtime.Spec, error) {
	stored, err := repository.Settings(tx)
	if err != nil {
		return runtime.Spec{}, err
	}
	spec := runtime.Spec{Runtime: stored["runtime"], Provider: stored["provider"], Model: stored["model"]}
	if spec.Runtime == "" || spec.Provider == "" || spec.Model == "" {
		return runtime.Spec{}, pyapi.New("no_runtime_selected")
	}
	return spec, nil
}

// TurnDeps is what one turn is run with.
type TurnDeps struct {
	DB       *gorm.DB
	Base     string // the runtime directory: pi.lock and the chats' working directories
	Timeout  time.Duration
	Runtime  runtime.Runtime
	MCP      runtime.MCPInput // the connection settings; the session is filled in per turn
	Playbook string           // the path of agent/playbook.md
	Turns    *Turns
}

// Turn is one user turn (runtime/chat.turn): the question is stored, the runtime's events are handed to emit, and the
// answer is stored with how it ended. The turn holds the runtime lock throughout; *runlock.Busy means another session
// has it and nothing was written. Cancelling ctx, like Turns.Cancel, ends the turn as cancelled.
func Turn(ctx context.Context, d TurnDeps, chatID, text string, emit func(runtime.Event)) error {
	db := d.DB.WithContext(context.WithoutCancel(ctx)) // a cancelled turn is still recorded

	var chat *model.Chat
	var latest *model.Run
	err := db.Transaction(func(tx *gorm.DB) (err error) {
		if chat, err = repository.Chat(tx, chatID); err != nil {
			return err
		}
		switch {
		case chat == nil:
			return errors.New("no_chat")
		case chat.ReadOnly:
			return errors.New("chat_read_only")
		}
		if latest, err = repository.LatestOKRun(tx); err == nil && latest == nil {
			err = errors.New("no_run")
		}
		return err
	}, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}

	release, err := runlock.Acquire(d.Base, "chat")
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer d.Turns.register(chatID, cancel)()

	// read and written under the lock, so that two sends cannot take the same number or the same configuration
	seq, err := repository.NextMessageSeq(db, chatID)
	if err != nil {
		return err
	}
	agentSession := fmt.Sprintf("chat-%s-%d", chatID, seq)
	workdir := filepath.Join(d.Base, "chats", chatID)
	mcp := d.MCP
	mcp.Session, mcp.Mode, mcp.AgentSession = latest.Session, "chat", agentSession
	_, cleanup, err := runtime.WriteMCPConfig(workdir, mcp)
	if err != nil {
		return err
	}
	defer cleanup() // the file with the database address goes with the turn
	prompt := text
	if seq == 1 { // the first turn carries the playbook
		playbook, err := os.ReadFile(d.Playbook)
		if err != nil {
			return err
		}
		prompt = identity.Strip(string(playbook)) + "\n\n" + text
	}

	err = db.Transaction(func(tx *gorm.DB) error {
		if err := repository.InsertMessage(tx, model.NewMessage{ChatID: chatID, Seq: seq, Role: "user", Content: text,
			Session: latest.Session, Status: "ok"}); err != nil {
			return err
		}
		if seq == 1 {
			if err := repository.SetChatTitle(tx, chatID, titleOf(text)); err != nil {
				return err
			}
		}
		return repository.TouchChat(tx, chatID)
	})
	if err != nil {
		return err
	}
	emit(runtime.Event{Kind: "start", Text: agentSession})

	answer, err := consume(ctx, d.Runtime, runtime.RunInput{
		Prompt: prompt, Workdir: workdir, SessionID: "chat-" + chatID, Timeout: d.Timeout,
		Spec:     runtime.Spec{Runtime: chat.Runtime, Provider: chat.Provider, Model: chat.Model},
		EnvExtra: map[string]string{},
	}, emit)
	if err != nil {
		return err
	}
	return record(db, chatID, agentSession, latest.Session, answer)
}

// reply is what a turn collected from the runtime.
type reply struct {
	content  strings.Builder
	toolRefs []string
	usage    map[string]int
	terminal runtime.Event
}

func consume(ctx context.Context, r runtime.Runtime, in runtime.RunInput, emit func(runtime.Event)) (*reply, error) {
	out := &reply{usage: map[string]int{"input": 0, "output": 0, "total": 0},
		terminal: runtime.Event{Kind: "error", Text: "runtime_ended_without_terminal"}}
	events := make(chan runtime.Event)
	failed := make(chan error, 1)
	go func() {
		defer close(events)
		defer func() {
			if panicked := recover(); panicked != nil {
				failed <- fmt.Errorf("%v", panicked)
			}
		}()
		failed <- r.Run(ctx, in, events)
	}()
	for event := range events {
		switch {
		case event.Kind == "text":
			out.content.WriteString(event.Text)
		case event.Kind == "tool_end" && event.Ref != "":
			out.toolRefs = append(out.toolRefs, event.Ref)
		case event.Kind == "usage":
			for key := range out.usage {
				out.usage[key] += event.Usage[key]
			}
		}
		if event.Terminal() {
			out.terminal = event
		}
		emit(event)
	}
	return out, <-failed
}

func record(db *gorm.DB, chatID, agentSession string, session basis.Date, answer *reply) error {
	status, reason := statusOf(answer.terminal)
	return db.Transaction(func(tx *gorm.DB) error {
		seq, err := repository.NextMessageSeq(tx, chatID)
		if err != nil {
			return err
		}
		if err := repository.InsertMessage(tx, model.NewMessage{ChatID: chatID, Seq: seq, Role: "assistant",
			Content: answer.content.String(), Session: session, AgentSession: &agentSession, Status: status,
			Error: reason, Usage: answer.usage, ToolRefs: answer.toolRefs}); err != nil {
			return err
		}
		return repository.TouchChat(tx, chatID)
	})
}

// statusOf is the status and the reason of the answer row.
func statusOf(terminal runtime.Event) (string, *string) {
	reason := terminal.Text
	switch {
	case terminal.Kind == "done":
		return "ok", nil
	case terminal.Kind == "cancelled":
		return "cancelled", nil
	case reason == "timeout":
		return "timeout", &reason
	case reason == "":
		reason = "error"
	}
	return "error", &reason
}

// titleOf is the title a chat takes from its first question: 30 characters, with an ellipsis when cut.
func titleOf(text string) string {
	runes := []rune(identity.Strip(text))
	if len(runes) <= 30 {
		return string(runes)
	}
	return string(runes[:30]) + "…"
}
