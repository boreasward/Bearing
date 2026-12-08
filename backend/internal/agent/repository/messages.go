package repository

import (
	"encoding/json"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
)

// Messages lists one chat's messages in conversation order.
func Messages(tx *gorm.DB, chatID string) ([]model.Message, error) {
	return all[model.Message](tx, "SELECT seq, role, content, status, session, agent_session, tool_refs, usage, created_at "+
		"FROM v3_chat_messages WHERE chat_id = ? ORDER BY seq", chatID)
}

// NextMessageSeq is the number of a chat's next message, from 1.
func NextMessageSeq(tx *gorm.DB, chatID string) (int64, error) {
	var seq int64
	err := tx.Raw("SELECT COALESCE(MAX(seq), 0) + 1 FROM v3_chat_messages WHERE chat_id = ?", chatID).Scan(&seq).Error
	return seq, err
}

// InsertMessage stores one message.
func InsertMessage(tx *gorm.DB, m model.NewMessage) error {
	usage, refs := m.Usage, m.ToolRefs
	if usage == nil {
		usage = map[string]int{}
	}
	if refs == nil {
		refs = []string{}
	}
	usageText, err := json.Marshal(usage)
	if err != nil {
		return err
	}
	refsText, err := json.Marshal(refs)
	if err != nil {
		return err
	}
	return tx.Exec("INSERT INTO v3_chat_messages (chat_id, seq, role, content, session, agent_session, status, error, "+
		"usage, tool_refs) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb)", m.ChatID, m.Seq, m.Role, m.Content,
		m.Session, m.AgentSession, m.Status, m.Error, string(usageText), string(refsText)).Error
}
