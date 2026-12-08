package handler

import (
	"bytes"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/model"
	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	"github.com/boreasward/Bearing/backend/internal/domain/identity"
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

// CreateChat is POST /api/chats; the body is optional and ignored.
func (h *Handler) CreateChat(c *gin.Context) {
	data, err := io.ReadAll(c.Request.Body)
	if err != nil {
		answer(c, nil, err)
		return
	}
	if sent := bytes.TrimSpace(data); len(sent) > 0 && string(sent) != "null" {
		c.Request.Body = io.NopCloser(bytes.NewReader(data))
		if _, refused := pyapi.DecodeObjectBody(c.Request); refused != nil {
			pyapi.Fail(c, refused)
			return
		}
	}
	var out struct {
		ChatID   string `json:"chat_id"`
		ReadOnly bool   `json:"read_only"`
	}
	err = h.write(c, func(tx *gorm.DB) error {
		chat, err := service.StartChat(tx)
		if err != nil {
			return err
		}
		out.ChatID, out.ReadOnly = chat.ChatID, chat.ReadOnly
		return nil
	})
	answer(c, out, err)
}

// PostMessage is POST /api/chats/{chat_id}/messages: the refusals first, then the turn as server-sent events.
func (h *Handler) PostMessage(c *gin.Context) {
	chatID := c.Param("chat_id")
	body, refused := pyapi.DecodeObjectBody(c.Request)
	if refused != nil {
		pyapi.Fail(c, refused)
		return
	}
	cfg, err := h.config()
	if err != nil {
		answer(c, nil, err)
		return
	}
	var chat *model.Chat
	err = h.read(c, func(tx *gorm.DB) (err error) {
		if chat, err = repository.Chat(tx, chatID); err != nil {
			return err
		}
		switch {
		case chat == nil:
			return pyapi.New("no_chat")
		case chat.ReadOnly: // an old chat of another runtime can be read, not continued
			return &pyapi.Error{Status: http.StatusConflict, Code: "chat_read_only"}
		}
		latest, err := repository.LatestOKRun(tx)
		if err == nil && latest == nil {
			err = pyapi.New("no_run")
		}
		return err
	})
	if err != nil {
		answer(c, nil, err)
		return
	}
	text, isText := body.Decoded("text").(string)
	if !isText || identity.Strip(text) == "" {
		pyapi.Fail(c, pyapi.BadArgument("text 必须是非空字符串"))
		return
	}
	base, err := runtime.RuntimeBase(cfg)
	if err != nil {
		answer(c, nil, err)
		return
	}
	if holder, held := runtime.Holder(base); held {
		pyapi.Fail(c, &pyapi.Error{Status: http.StatusConflict, Code: service.BusyCode(holder)})
		return
	}
	run, err := h.Runtimes(runtime.Spec{Runtime: chat.Runtime, Provider: chat.Provider, Model: chat.Model})
	if err != nil {
		answer(c, nil, err)
		return
	}
	streamTurn(c, service.TurnDeps{DB: h.DB, Base: base, Timeout: time.Duration(cfg.V3.ChatTurnSeconds) * time.Second,
		Runtime: run, MCP: h.MCP, Playbook: h.Playbook, Turns: h.Turns}, chatID, text)
}

// CancelTurn is POST /api/chats/{chat_id}/cancel.
func (h *Handler) CancelTurn(c *gin.Context) {
	h.Turns.Cancel(c.Param("chat_id"))
	pyapi.OK(c, gin.H{"cancelled": true})
}
