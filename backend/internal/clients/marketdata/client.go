package marketdata

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

var (
	// ErrUnavailable: marketdata's database is not ready.
	ErrUnavailable = errors.New("marketdata: database unavailable")
	// ErrUnreachable: no answer came from marketdata at all (refused, timed out, cut off).
	ErrUnreachable = errors.New("marketdata: unreachable")
)

// Error is a failed answer; its text is marketdata's message.
type Error struct {
	Status  int
	Kind    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// Is matches ErrUnavailable.
func (e *Error) Is(target error) bool {
	return target == ErrUnavailable && e.Kind == KindDatabaseUnavailable
}

// Client calls marketdata.
type Client interface {
	Collect(ctx context.Context, req CollectRequest) (CollectResponse, error)
	BacktestBars(ctx context.Context, req BarsRequest) (BarsResponse, error)
	BacktestSectors(ctx context.Context, req SectorsRequest) (SectorsResponse, error)
}

type client struct {
	base string
	http *http.Client
}

// New is a client of the service at baseURL. A collection takes minutes, so without an httpClient there is no
// deadline but the context's; the service is on loopback, so no proxy.
func New(baseURL string, httpClient *http.Client) Client {
	if httpClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		httpClient = &http.Client{Transport: transport}
	}
	return &client{base: strings.TrimRight(baseURL, "/"), http: httpClient}
}

func (c *client) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := c.http.Do(request)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer response.Body.Close() //nolint:errcheck // read below
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if response.StatusCode != http.StatusOK {
		var failed ErrorBody
		if json.Unmarshal(answer, &failed) != nil || failed.Message == "" {
			failed = ErrorBody{Kind: KindInternal, Message: fmt.Sprintf("marketdata HTTP %d", response.StatusCode)}
		}
		return &Error{Status: response.StatusCode, Kind: failed.Kind, Message: failed.Message}
	}
	return json.Unmarshal(answer, out)
}

func (c *client) Collect(ctx context.Context, req CollectRequest) (out CollectResponse, err error) {
	err = c.post(ctx, "/internal/collect", req, &out)
	return out, err
}

func (c *client) BacktestBars(ctx context.Context, req BarsRequest) (out BarsResponse, err error) {
	err = c.post(ctx, "/internal/backtest/bars", req, &out)
	return out, err
}

func (c *client) BacktestSectors(ctx context.Context, req SectorsRequest) (out SectorsResponse, err error) {
	err = c.post(ctx, "/internal/backtest/sectors", req, &out)
	return out, err
}
