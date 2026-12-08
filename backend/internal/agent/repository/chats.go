package repository

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
)

const chatColumns = "id, chat_id, title, runtime, provider, model, read_only, created_at, updated_at"

// Chats lists chats by the time of their last message, or of their creation when they have none.
func Chats(tx *gorm.DB, limit int64) ([]model.ChatSummary, error) {
	return all[model.ChatSummary](tx, "SELECT c.chat_id, c.title, c.created_at, "+
		"COALESCE(MAX(m.created_at), c.created_at) AS last_message_at, c.read_only, c.model "+
		"FROM v3_chats c LEFT JOIN v3_chat_messages m ON m.chat_id = c.chat_id "+
		"GROUP BY c.id ORDER BY last_message_at DESC, c.id DESC LIMIT ?", limit)
}

// Chat is one chat, or nil.
func Chat(tx *gorm.DB, chatID string) (*model.Chat, error) {
	return one[model.Chat](tx, "SELECT "+chatColumns+" FROM v3_chats WHERE chat_id = ?", chatID)
}

// InsertChat stores a new chat and returns the row.
func InsertChat(tx *gorm.DB, chatID, runtime, provider, modelName string) (*model.Chat, error) {
	return one[model.Chat](tx, "INSERT INTO v3_chats (chat_id, title, runtime, provider, model, read_only) "+
		"VALUES (?, '', ?, ?, ?, FALSE) RETURNING "+chatColumns, chatID, runtime, provider, modelName)
}

// SetChatTitle names a chat.
func SetChatTitle(tx *gorm.DB, chatID, title string) error {
	return tx.Exec("UPDATE v3_chats SET title = ?, updated_at = clock_timestamp() WHERE chat_id = ?", title, chatID).Error
}

// TouchChat records that a chat was used now.
func TouchChat(tx *gorm.DB, chatID string) error {
	return tx.Exec("UPDATE v3_chats SET updated_at = clock_timestamp() WHERE chat_id = ?", chatID).Error
}

// FreezeOtherRuntimes makes every chat of another runtime read only.
func FreezeOtherRuntimes(tx *gorm.DB, runtime string) error {
	return tx.Exec("UPDATE v3_chats SET read_only = TRUE, updated_at = clock_timestamp() WHERE runtime <> ?", runtime).Error
}
