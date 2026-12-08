package portfolio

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

// Daily is a Client that can also write the weekly report of the daily job.
type Daily interface {
	Client
	// Weekly is the report of the week that ends on weekEnd, from what was known at cutoff; asOf is said in the footer.
	Weekly(ctx context.Context, weekEnd basis.Date, cutoff, asOf time.Time) (string, error)
}

// NewDaily is New with the calls of the daily job.
func NewDaily(base string, hc *http.Client) Daily { return New(base, hc).(*client) }

func (c *client) Weekly(ctx context.Context, weekEnd basis.Date, cutoff, asOf time.Time) (string, error) {
	const path = "/internal/weekly"
	sent, err := json.Marshal(map[string]any{"week_end": weekEnd, "cutoff_at": cutoff, "as_of": asOf})
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(sent))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.tools.Do(request) // no timeout of its own, like the other steps of the job
	if err != nil {
		return "", fmt.Errorf("portfolio: %w", err)
	}
	defer response.Body.Close()
	answered, err := io.ReadAll(response.Body)
	if err != nil {
		return "", fmt.Errorf("portfolio: %w", err)
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("portfolio: POST %s %w", path, &clients.StatusError{
			Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"), Body: answered})
	}
	var out struct {
		Markdown string `json:"markdown"`
	}
	if err := json.Unmarshal(answered, &out); err != nil {
		return "", fmt.Errorf("portfolio: POST %s: %w", path, err)
	}
	return out.Markdown, nil
}
