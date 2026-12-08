package research

// The calls of the daily job. They have no timeout of their own: a facts run waits for the day's collection, and the
// caller's context bounds them.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

// Daily is a Client that can also run the steps of the daily job research owns.
type Daily interface {
	Client
	FactsRun(ctx context.Context, req FactsRunRequest) (FactsRunResult, error)
	// RenderBrief is the final brief of the session's stored run, and its Discord lines.
	RenderBrief(ctx context.Context, session basis.Date, cutoff time.Time, briefPath string) (RenderedBrief, error)
	// CloseUnprocessed marks the day's buy signals that nothing settled and says how many.
	CloseUnprocessed(ctx context.Context, session basis.Date) (int, error)
}

// NewDaily is New with the calls of the daily job.
func NewDaily(base string, hc *http.Client) Daily { return New(base, hc).(*client) }

// FactsRunRequest is what ia facts run takes.
type FactsRunRequest struct {
	Now     time.Time `json:"now"`
	Trigger string    `json:"trigger"` // scheduled or manual_batch
	Collect bool      `json:"collect"`
}

// FactsRunResult is what the facts job says and the draft it wrote.
type FactsRunResult struct {
	Session   string  `json:"session"`
	Status    string  `json:"status"` // ok or error
	RunID     string  `json:"run_id"`
	DraftPath string  `json:"draft_path"`
	DraftMD   string  `json:"draft_md"`
	Error     *string `json:"error"`
	// Raw is the answer as sent, with every key of the job's result.
	Raw json.RawMessage `json:"-"`
}

// RenderedBrief is the final brief of a day.
type RenderedBrief struct {
	Markdown     string   `json:"markdown"`
	DiscordLines []string `json:"discord_lines"`
}

func (c *client) post(ctx context.Context, path string, body any) ([]byte, error) {
	sent, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(sent))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.tools.Do(request)
	if err != nil {
		return nil, fmt.Errorf("research: %w", err)
	}
	defer response.Body.Close()
	answered, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("research: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("research: POST %s %w", path, &clients.StatusError{
			Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"), Body: answered})
	}
	return answered, nil
}

func (c *client) call(ctx context.Context, path string, body, into any) error {
	answered, err := c.post(ctx, path, body)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(answered, into); err != nil {
		return fmt.Errorf("research: POST %s: %w", path, err)
	}
	return nil
}

func (c *client) FactsRun(ctx context.Context, req FactsRunRequest) (FactsRunResult, error) {
	var out FactsRunResult
	answered, err := c.post(ctx, "/internal/facts/run", req)
	if err != nil {
		return out, err
	}
	if err := json.Unmarshal(answered, &out); err != nil {
		return out, fmt.Errorf("research: POST /internal/facts/run: %w", err)
	}
	out.Raw = answered
	return out, nil
}

func (c *client) RenderBrief(ctx context.Context, session basis.Date, cutoff time.Time, briefPath string) (RenderedBrief, error) {
	var out RenderedBrief
	err := c.call(ctx, "/internal/brief/render",
		map[string]any{"session": session, "cutoff_at": cutoff, "brief_path": briefPath}, &out)
	return out, err
}

func (c *client) CloseUnprocessed(ctx context.Context, session basis.Date) (int, error) {
	var out struct {
		Closed int `json:"closed"`
	}
	err := c.call(ctx, "/internal/signals/close-unprocessed", map[string]any{"session": session}, &out)
	return out.Closed, err
}
