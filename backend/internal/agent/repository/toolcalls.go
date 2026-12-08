package repository

import (
	"strconv"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
)

// ToolCall is the call of a session with a number, or nil. The number is compared as BIGINT: the column is INT, and a
// reference beyond it names a call that does not exist, not a failure.
func ToolCall(tx *gorm.DB, agentSession string, seq int64) (*model.ToolCall, error) {
	return one[model.ToolCall](tx, "SELECT tool, args, result, error, called_at, truncated, "+
		"result IS NOT NULL AS result_available FROM v3_tool_calls WHERE agent_session = ? AND seq = ?::bigint", agentSession, seq)
}

// ToolCallRefs are the citation ids of one agent session's calls: "call:1", "call:2", ...
func ToolCallRefs(tx *gorm.DB, agentSession string) ([]string, error) {
	numbers, err := all[struct{ Seq int64 }](tx, "SELECT seq FROM v3_tool_calls WHERE agent_session = ? ORDER BY seq", agentSession)
	if err != nil {
		return nil, err
	}
	refs := make([]string, len(numbers))
	for i, row := range numbers {
		refs[i] = "call:" + strconv.FormatInt(row.Seq, 10)
	}
	return refs, nil
}
