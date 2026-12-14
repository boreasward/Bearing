package marketdata

import (
	"context"
	"net/http"
	"time"
)

// FoundationRequest selects explicit securities or core indices for foundation collection.
type FoundationRequest struct {
	Families           []string  `json:"families"`
	Targets            []string  `json:"targets,omitempty"`
	Markets            []string  `json:"markets,omitempty"`
	IncludeCoreIndices bool      `json:"include_core_indices,omitempty"`
	VerifyBackup       bool      `json:"verify_backup,omitempty"`
	Start              string    `json:"start,omitempty"`
	End                string    `json:"end,omitempty"`
	Session            string    `json:"session"`
	Now                time.Time `json:"now"`
	RunID              string    `json:"run_id"`
	Trigger            string    `json:"trigger"`
}

// FoundationClient collects only the multi-market foundation families.
type FoundationClient interface {
	CollectFoundation(context.Context, FoundationRequest) (CollectResponse, error)
}

func NewFoundation(baseURL string, httpClient *http.Client) FoundationClient {
	return New(baseURL, httpClient).(*client)
}

func (c *client) CollectFoundation(ctx context.Context, req FoundationRequest) (out CollectResponse, err error) {
	err = c.post(ctx, "/internal/foundation/collect", req, &out)
	return out, err
}
