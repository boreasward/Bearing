package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/agent/service"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
)

// queue holds the events between a turn and its response without bound: a slow or vanished client never stalls the
// turn.
type queue struct {
	mutex  sync.Mutex
	events []runtime.Event
	closed bool
	ready  chan struct{}
}

func (q *queue) signal() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *queue) put(event runtime.Event) {
	q.mutex.Lock()
	q.events = append(q.events, event)
	q.mutex.Unlock()
	q.signal()
}

func (q *queue) close() {
	q.mutex.Lock()
	q.closed = true
	q.mutex.Unlock()
	q.signal()
}

func (q *queue) take() ([]runtime.Event, bool) {
	q.mutex.Lock()
	defer q.mutex.Unlock()
	events := q.events
	q.events = nil
	return events, q.closed
}

// busyCode names who holds the runtime lock.
func busyCode(holder string) string {
	if holder == "brief" {
		return "brief_running"
	}
	return "chat_running"
}

// streamTurn runs one turn and sends its events as server-sent events. When the client goes away the turn is
// cancelled; the handler still waits for it to be recorded.
func streamTurn(c *gin.Context, d service.TurnDeps, chatID, text string) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(c.Request.Context()))
	defer cancel()
	events := &queue{ready: make(chan struct{}, 1)}
	go func() {
		defer events.close()
		err := service.Turn(ctx, d, chatID, text, events.put)
		if err == nil {
			return
		}
		reason := err.Error()
		var busy *runtime.Busy
		if errors.As(err, &busy) { // taken between the preflight and the turn
			holder, _ := runtime.Holder(d.Base)
			reason = busyCode(holder)
		}
		events.put(runtime.Event{Kind: "error", Text: reason})
	}()

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Status(http.StatusOK)
	c.Writer.WriteHeaderNow()
	c.Writer.Flush()
	gone := c.Request.Context().Done()
	for {
		batch, closed := events.take()
		for _, event := range batch {
			_, _ = io.WriteString(c.Writer, sseFrame(event))
			c.Writer.Flush()
		}
		if closed {
			return
		}
		select {
		case <-events.ready:
		case <-gone:
			cancel()
			gone = nil
		}
	}
}

func quoted(text string) string {
	out, _ := pyjson.Dumps(text) // a string always serialises
	return out
}

// sseFrame is one event as the Python route writes it: the data in this key order, with Python's separators.
func sseFrame(event runtime.Event) string {
	if event.Kind == "start" {
		return fmt.Sprintf("event: start\ndata: {\"kind\": \"start\", \"agent_session\": %s}\n\n", quoted(event.Text))
	}
	keys := []string{}
	for _, key := range []string{"input", "output", "total"} {
		if _, found := event.Usage[key]; found {
			keys = append(keys, key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(event.Usage)) {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	usage := make([]string, len(keys))
	for i, key := range keys {
		usage[i] = fmt.Sprintf("%s: %d", quoted(key), event.Usage[key])
	}
	return fmt.Sprintf("event: %s\ndata: {\"kind\": %s, \"text\": %s, \"tool\": %s, \"ref\": %s, \"usage\": {%s}}\n\n",
		event.Kind, quoted(event.Kind), quoted(event.Text), quoted(event.Tool), quoted(event.Ref), strings.Join(usage, ", "))
}
