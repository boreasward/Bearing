package portfolio

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

// Client reads the portfolio service. An answer other than 200 is a *clients.StatusError.
type Client interface {
	PlanContext(ctx context.Context, session basis.Date, cutoff time.Time) (PlanContext, error)
	// ActivePlans are the pending and open plans, newest first; asking for them needs no configuration.
	ActivePlans(ctx context.Context) ([]PlanRef, error)
	// PlanCard is the card of GET /api/plans, as JSON so it can be embedded exactly as the service wrote it.
	PlanCard(ctx context.Context, id int64, session basis.Date, cutoff time.Time) (json.RawMessage, error)
	Plan(ctx context.Context, id int64) (Plan, error)
	// Tool runs a tool of the service (POST /internal/tools/{name}); a call without an answer is toolapi.ErrUnavailable.
	Tool(ctx context.Context, name string, req toolapi.Request) (toolapi.Result, error)
}

type client struct {
	base  string
	http  *http.Client // reads
	tools *http.Client // tool calls: no limit of their own
}

// readTimeout bounds a read. A tool call has none: the caller's context bounds it, because a write that is given up
// on is still carried out and would then be reported as failed (R4-A6).
var readTimeout = 30 * time.Second

// New reads the service at base ("http://127.0.0.1:8793"). hc may be nil.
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

func at(session basis.Date, cutoff time.Time) string {
	return url.Values{"session": {session.String()}, "cutoff_at": {cutoff.UTC().Format(time.RFC3339Nano)}}.Encode()
}

func (c *client) get(ctx context.Context, path string, into any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+path, nil)
	if err != nil {
		return err
	}
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("portfolio: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("portfolio: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("portfolio: GET %s %w", path,
			&clients.StatusError{Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"), Body: body})
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("portfolio: GET %s: %w", path, err)
	}
	return nil
}

func (c *client) PlanContext(ctx context.Context, session basis.Date, cutoff time.Time) (PlanContext, error) {
	var out PlanContext
	err := c.get(ctx, "/internal/plan-context?"+at(session, cutoff), &out)
	return out, err
}

func (c *client) ActivePlans(ctx context.Context) ([]PlanRef, error) {
	var out struct {
		Plans []PlanRef `json:"plans"`
	}
	err := c.get(ctx, "/internal/active-plans", &out)
	return out.Plans, err
}

func (c *client) PlanCard(ctx context.Context, id int64, session basis.Date, cutoff time.Time) (json.RawMessage, error) {
	var out json.RawMessage
	err := c.get(ctx, "/internal/plans/"+strconv.FormatInt(id, 10)+"/card?"+at(session, cutoff), &out)
	return out, err
}

func (c *client) Plan(ctx context.Context, id int64) (Plan, error) {
	var out Plan
	err := c.get(ctx, "/internal/plans/"+strconv.FormatInt(id, 10), &out)
	return out, err
}
