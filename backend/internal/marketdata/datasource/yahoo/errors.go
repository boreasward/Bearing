package yahoo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/wnjoon/go-yfinance/pkg/client"
)

// The kinds of failure a caller can tell apart with errors.Is; they match the fetch kinds of the Python adapters.
var (
	ErrEmpty       = errors.New("yahoo: no data")
	ErrRateLimited = errors.New("yahoo: rate limited")
	ErrNetwork     = errors.New("yahoo: network error")
	// ErrTimeout is a network failure that was a timeout.
	ErrTimeout = fmt.Errorf("%w: timeout", ErrNetwork)
)

// transportFailure is how the HTTP layer under go-yfinance (CycleTLS) words a connection that failed: it hands it
// back as an HTTP response with a made-up status code instead of an error.
const transportFailure = "Request returned a Syscall Error"

// fail wraps err with what was being fetched and, when it can be told, its kind.
func fail(what string, err error) error {
	if kind := kindOf(err); kind != nil {
		return fmt.Errorf("%s: %w: %w", what, kind, err)
	}
	return fmt.Errorf("%s: %w", what, err)
}

func kindOf(err error) error {
	var chart *client.ChartAPIError
	var network net.Error
	switch {
	case client.IsRateLimitError(err):
		return ErrRateLimited
	case client.IsNoDataError(err), client.IsInvalidSymbolError(err), client.IsNotFoundError(err):
		return ErrEmpty
	case errors.As(err, &chart) && chart.Code == "Not Found":
		return ErrEmpty
	case client.IsTimeoutError(err), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &network) && network.Timeout():
		return ErrTimeout
	case errors.Is(err, client.ErrNetwork), errors.As(err, &network), strings.Contains(err.Error(), transportFailure):
		return ErrNetwork
	}
	return nil
}

// withProbe gives original the kind that a second request to Yahoo reveals. go-yfinance reports a connection that
// failed as an authentication or parse error, and drops the status of a search altogether.
func withProbe(original error, response *client.Response, probeErr error) error {
	switch {
	case probeErr != nil || response == nil || response.StatusCode <= 0 ||
		strings.Contains(response.Body, transportFailure):
		return fmt.Errorf("%w: %w", client.WrapNetworkError(errors.New("a probe could not connect either")), original)
	case response.StatusCode == 429:
		return fmt.Errorf("%w: %w", client.WrapRateLimitError(), original)
	}
	return original
}
