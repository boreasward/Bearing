package repository

import (
	"encoding/json"
	"fmt"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// NewToolCall is the record of one tool call.
type NewToolCall struct {
	AgentSession string
	Mode         string
	Session      basis.Date
	Tool         string
	Args         json.RawMessage
	ResultSha256 *string
	Error        *string
	Result       json.RawMessage
	Truncated    bool
}

// NextToolSeq is the next call number of an agent session, starting at 1.
func NextToolSeq(tx *gorm.DB, agentSession string) (int64, error) {
	var seq int64
	err := tx.Raw("SELECT COALESCE(MAX(seq), 0) + 1 FROM v3_tool_calls WHERE agent_session = ?", agentSession).Row().Scan(&seq)
	return seq, err
}

// InsertToolCall appends the record under its number.
func InsertToolCall(tx *gorm.DB, seq int64, call NewToolCall) error {
	err := tx.Exec("INSERT INTO v3_tool_calls (agent_session, mode, session, seq, tool, args, result_sha256, error, "+
		"result, truncated) VALUES (?, ?, ?, ?, ?, ?::jsonb, ?, ?, ?::jsonb, ?)",
		call.AgentSession, call.Mode, call.Session, seq, call.Tool, string(call.Args), call.ResultSha256, call.Error,
		string(call.Result), call.Truncated).Error
	if err != nil {
		return fmt.Errorf("v3_tool_calls: %w", err)
	}
	return nil
}
