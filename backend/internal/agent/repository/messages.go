package repository

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
)

// Messages lists one chat's messages in conversation order.
func Messages(tx *gorm.DB, chatID string) ([]model.Message, error) {
	return all[model.Message](tx, "SELECT seq, role, content, status, session, agent_session, tool_refs, usage, created_at "+
		"FROM v3_chat_messages WHERE chat_id = ? ORDER BY seq", chatID)
}
