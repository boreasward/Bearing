// Package agent is how other services call the agent service.
package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Client calls the agent service. An answer other than 200 is a *clients.StatusError.
type Client interface {
	// BriefRun runs the brief session of a trading session and returns when it has ended.
	BriefRun(ctx context.Context, session basis.Date) (BriefResult, error)
}

type client struct {
	base string
	http *http.Client
}

// New calls the service at base ("http://127.0.0.1:8794"). hc may be nil; a brief session takes as long as its budget,
// so the default client has no timeout of its own and ctx bounds the call.
func New(base string, hc *http.Client) Client {
	if hc == nil {
		hc = &http.Client{}
	}
	return &client{base: strings.TrimRight(base, "/"), http: hc}
}

func (c *client) BriefRun(ctx context.Context, session basis.Date) (BriefResult, error) {
	const path = "/internal/brief/run"
	sent, err := json.Marshal(map[string]basis.Date{"session": session})
	if err != nil {
		return BriefResult{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(sent))
	if err != nil {
		return BriefResult{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return BriefResult{}, fmt.Errorf("agent: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return BriefResult{}, fmt.Errorf("agent: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return BriefResult{}, fmt.Errorf("agent: POST %s %w", path,
			&clients.StatusError{Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"), Body: body})
	}
	var out BriefResult
	if err := json.Unmarshal(body, &out); err != nil {
		return BriefResult{}, fmt.Errorf("agent: POST %s: %w", path, err)
	}
	return out, nil
}
