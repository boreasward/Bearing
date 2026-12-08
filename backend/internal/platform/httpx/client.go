package httpx

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// NewClient is a standard client that follows policy: connect and total timeouts (the total covers reading the
// body), the proxy of the environment (HTTP_PROXY / HTTPS_PROXY / NO_PROXY) and no hidden retries.
func NewClient(policy Policy) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = http.ProxyFromEnvironment
	transport.DialContext = (&net.Dialer{Timeout: policy.Connect, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = policy.Connect
	return &http.Client{Transport: transport, Timeout: policy.Total}
}

// Read is one GET. Anything but 200 is a classified error "http <status>: <first 300 characters>".
func Read(ctx context.Context, client *http.Client, address string, headers map[string]string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("read body: %w", &url.Error{Op: "Get", URL: "body", Err: err})
	}
	if response.StatusCode != http.StatusOK {
		return nil, StatusError(response.StatusCode,
			fmt.Sprintf("http %d: %s", response.StatusCode, truncate(string(body), 300)),
			response.Header.Get("Retry-After"))
	}
	return body, nil
}

// Request configures GetJSON. A zero Policy means Default.
type Request struct {
	Params  url.Values
	Headers map[string]string
	Policy  Policy
	Target  string
	Sleep   func(time.Duration)
	Redact  func(string) string // scrubs secrets from the error text
	Client  *http.Client        // nil: one built from Policy
}

// GetJSON is data/http.py get_json: GET under the policy and decode into out.
func GetJSON(ctx context.Context, address string, out any, opts Request) ([]Attempt, error) {
	policy := opts.Policy
	if policy.Total == 0 {
		policy = Default()
	}
	client := opts.Client
	if client == nil {
		client = NewClient(policy)
		defer client.CloseIdleConnections()
	}
	full := address
	if len(opts.Params) > 0 {
		full += "?" + opts.Params.Encode()
	}
	target := opts.Target
	if target == "" {
		target = address
	}
	fetched, err := Fetch(ctx, target, func() (struct{}, error) {
		body, err := Read(ctx, client, full, opts.Headers)
		if err != nil {
			if failure, ok := err.(*Error); ok && opts.Redact != nil {
				failure.Message = opts.Redact(failure.Message)
			}
			return struct{}{}, err
		}
		if err := json.Unmarshal(body, out); err != nil {
			failure := NewError("bad json: "+err.Error(), Parse)
			failure.Status = http.StatusOK
			return struct{}{}, failure
		}
		return struct{}{}, nil
	}, policy, opts.Sleep)
	if err != nil {
		failure := err.(*Error)
		if opts.Redact != nil {
			failure.Message = opts.Redact(failure.Message)
		}
		return failure.Attempts, failure
	}
	return fetched.Attempts, nil
}
