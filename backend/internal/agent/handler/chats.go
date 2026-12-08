package handler

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Chats is GET /api/chats.
func (h *Handler) Chats(c *gin.Context) {
	count, ok := limit(c)
	if !ok {
		return
	}
	var rows []model.ChatSummary
	err := h.read(c, func(tx *gorm.DB) (err error) {
		rows, err = repository.Chats(tx, count)
		return err
	})
	answer(c, gin.H{"chats": rows}, err)
}

// Chat is GET /api/chats/{chat_id}.
func (h *Handler) Chat(c *gin.Context) {
	chatID := c.Param("chat_id")
	var out struct {
		Chat     *model.Chat     `json:"chat"`
		Messages []model.Message `json:"messages"`
	}
	err := h.read(c, func(tx *gorm.DB) (err error) {
		if out.Chat, err = repository.Chat(tx, chatID); err != nil {
			return err
		}
		if out.Chat == nil {
			return pyapi.New("no_chat")
		}
		out.Messages, err = repository.Messages(tx, chatID)
		return err
	})
	answer(c, out, err)
}

var callRef = regexp.MustCompile(`^call:([0-9]+)$`)

// callNumber is the number of a tool call reference, refusing what no BIGINT column could hold.
func callNumber(ref string) (int64, bool) {
	found := callRef.FindStringSubmatch(ref)
	if found == nil {
		return 0, false
	}
	digits := strings.TrimLeft(found[1], "0")
	if digits == "" {
		digits = "0"
	}
	number, err := strconv.ParseUint(digits, 10, 64)
	if err != nil || number > math.MaxInt64 {
		return 0, false
	}
	return int64(number), true
}

// ToolCall is GET /api/chats/{chat_id}/calls?agent_session=&ref=.
func (h *Handler) ToolCall(c *gin.Context) {
	chatID := c.Param("chat_id")
	params := pyapi.NewParams(c)
	agentSession, _ := params.QueryString("agent_session", true)
	ref, _ := params.QueryString("ref", true)
	if err := params.Err(); err != nil {
		pyapi.Fail(c, err)
		return
	}
	var out struct {
		Ref string `json:"ref"`
		*model.ToolCall
	}
	err := h.read(c, func(tx *gorm.DB) (err error) {
		number, ok := callNumber(ref)
		if !ok || !strings.HasPrefix(agentSession, "chat-"+chatID+"-") {
			return pyapi.New("unknown_call")
		}
		out.Ref = ref
		if out.ToolCall, err = repository.ToolCall(tx, agentSession, number); err != nil {
			return err
		}
		if out.ToolCall == nil {
			return pyapi.New("unknown_call")
		}
		return nil
	})
	answer(c, out, err)
}
