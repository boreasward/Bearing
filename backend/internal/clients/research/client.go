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
)

// Client reads the research service. An answer other than 200 is a *clients.StatusError.
type Client interface {
	// SignalsToday is the day's buy signals as JSON, to be embedded exactly as the service wrote it.
	SignalsToday(ctx context.Context, session basis.Date) (json.RawMessage, error)
}

type client struct {
	base string
	http *http.Client
}

// New reads the service at base ("http://127.0.0.1:8792"). hc may be nil.
func New(base string, hc *http.Client) Client {
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &client{base: strings.TrimRight(base, "/"), http: hc}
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
