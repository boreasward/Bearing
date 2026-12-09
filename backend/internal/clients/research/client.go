// Package research is how other services read the research service: the interface and its HTTP implementation.
package research

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

// Client reads the research service. An answer other than 200 is a *clients.StatusError.
type Client interface {
	// SignalsToday is the day's buy signals as JSON, to be embedded exactly as the service wrote it.
	SignalsToday(ctx context.Context, session basis.Date) (json.RawMessage, error)
	// Tool runs a tool of the service (POST /internal/tools/{name}); a call without an answer is toolapi.ErrUnavailable.
	Tool(ctx context.Context, name string, req toolapi.Request) (toolapi.Result, error)
}

type client struct {
	base  string
	http  *http.Client // reads
	tools *http.Client // tool calls: no limit of their own (ensure_data waits minutes for a collection)
}

// readTimeout bounds a read. A tool call has none: the caller's context bounds it, because a write that is given up
// on is still carried out and would then be reported as failed (R4-A6).
var readTimeout = 30 * time.Second

// New reads the service at base ("http://127.0.0.1:8792"). hc may be nil.
func New(base string, hc *http.Client) Client {
	tools := hc
	if hc == nil {
		hc, tools = &http.Client{Timeout: readTimeout}, &http.Client{}
	}
	return &client{base: strings.TrimRight(base, "/"), http: hc, tools: tools}
}

// Tool asks the service to run the tool.
func (c *client) Tool(ctx context.Context, name string, req toolapi.Request) (toolapi.Result, error) {
	return toolapi.Call(ctx, c.tools, c.base, name, req)
}

func (c *client) SignalsToday(ctx context.Context, session basis.Date) (json.RawMessage, error) {
	path := "/internal/signals/today?session=" + session.String()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return nil, err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, fmt.Errorf("research: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("research: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("research: GET %s %w", path,
			&clients.StatusError{Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"), Body: body})
	}
	var out struct {
		Signals json.RawMessage `json:"signals"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("research: GET %s: %w", path, err)
	}
	return out.Signals, nil
}
