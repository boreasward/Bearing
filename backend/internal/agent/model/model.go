// Package model holds the rows the agent service reads and writes. The JSON tags are the keys of the Python dicts; the
// value types print as Python does.
package model

import (
	"encoding/json"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Chat is a row of v3_chats.
type Chat struct {
	ID        int64         `json:"id"`
	ChatID    string        `json:"chat_id"`
	Title     string        `json:"title"`
	Runtime   string        `json:"runtime"`
	Provider  string        `json:"provider"`
	Model     string        `json:"model"`
	ReadOnly  bool          `json:"read_only"`
	CreatedAt basis.Instant `json:"created_at"`
	UpdatedAt basis.Instant `json:"updated_at"`
}

// ChatSummary is one row of the list of chats.
type ChatSummary struct {
	ChatID        string        `json:"chat_id"`
	Title         string        `json:"title"`
	CreatedAt     basis.Instant `json:"created_at"`
	LastMessageAt basis.Instant `json:"last_message_at"`
	ReadOnly      bool          `json:"read_only"`
	Model         string        `json:"model"`
}

// Message is a row of v3_chat_messages as the chat page shows it.
type Message struct {
	Seq          int64           `json:"seq"`
	Role         string          `json:"role"`
	Content      string          `json:"content"`
	Status       string          `json:"status"`
	Session      *basis.Date     `json:"session"`
	AgentSession *string         `json:"agent_session"`
	ToolRefs     json.RawMessage `json:"tool_refs"`
	Usage        json.RawMessage `json:"usage"`
	CreatedAt    basis.Instant   `json:"created_at"`
}

// ToolCall is a row of v3_tool_calls as the chat page expands it.
type ToolCall struct {
	Tool            string          `json:"tool"`
	Args            json.RawMessage `json:"args"`
	Result          json.RawMessage `json:"result"`
	Error           *string         `json:"error"`
	CalledAt        basis.Instant   `json:"called_at"`
	Truncated       bool            `json:"truncated"`
	ResultAvailable bool            `json:"result_available"`
}

// Brief is a row of v3_briefs (the columns the pages read).
type Brief struct {
	Session        basis.Date
	RunID          *string
	Status         string
	Error          *string
	DraftMd        string
	FinalMd        *string
	Runtime        *string
	Provider       *string
	Model          *string
	Usage          json.RawMessage
	ElapsedSeconds *int64
	PushedErrorAt  *basis.Instant
	PushedFinalAt  *basis.Instant
}

// Run is what the agent service reads of a daily run (v3_runs, written by the research domain).
type Run struct {
	RunID   string
	Session basis.Date
	Status  string
	Market  json.RawMessage
}

// NewMessage is a message to store.
type NewMessage struct {
	ChatID       string
	Seq          int64
	Role         string // user | assistant
	Content      string
	Session      basis.Date
	AgentSession *string
	Status       string // ok | error | cancelled | timeout
	Error        *string
	Usage        map[string]int
	ToolRefs     []string
}
