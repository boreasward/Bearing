// Package httpx is the external request policy "fetch-1" of investment_assistant/core/http.py: tight timeouts, a
// bounded retry, per-attempt records, and the failure kinds stored in data_fetch_runs.
package httpx

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"syscall"
	"time"
)

// PolicyVersion is stamped on the fetch records.
const PolicyVersion = "fetch-1"

const (
	connectTimeout = 10 * time.Second
	totalTimeout   = 30 * time.Second
	// RetryAfterCap bounds how long a 429 makes one target wait in total.
	RetryAfterCap = 10 * time.Second
	// HardDeadline is the cut-off around a library that takes no context (Python's YF_HARD_DEADLINE_S).
	HardDeadline = 35 * time.Second
)

// Kind is why a fetch failed.
type Kind string

// The failure kinds; Python's ERROR_KINDS.
const (
	Timeout Kind = "timeout"
	Network Kind = "network"
	HTTP5xx Kind = "http_5xx"
	HTTP429 Kind = "http_429"
	HTTP4xx Kind = "http_4xx"
	Empty   Kind = "empty"
	Parse   Kind = "parse"
	Other   Kind = "other"
)

// Policy is how one target is fetched. Backoff holds one wait per retry.
type Policy struct {
	Connect, Total time.Duration
	Backoff        []time.Duration
	// UnsentOnly is for a request that may not be sent twice (retry_post=False): it is retried only when it provably
	// never left (no connection, no name) or the server said 429.
	UnsentOnly bool
}

// Default is connect 10 s, total 30 s, two retries after 2 s and 8 s.
func Default() Policy {
	return Policy{Connect: connectTimeout, Total: totalTimeout, Backoff: []time.Duration{2 * time.Second, 8 * time.Second}}
}

// Once is Default without a retry.
func Once() Policy {
	p := Default()
	p.Backoff = nil
	return p
}

// retryable reports whether a failure of this kind and status (0 = none) may be tried again.
func retryable(kind Kind, status int) bool {
	switch kind {
	case Timeout, Network:
		return true
	case HTTP5xx, HTTP429:
		return status == 0 || status == 429 || status == 500 || status == 502 || status == 503 || status == 504
	}
	return false
}

// KindForStatus classifies an HTTP status.
func KindForStatus(status int) Kind {
	switch {
	case status == 429:
		return HTTP429
	case status >= 500:
		return HTTP5xx
	case status >= 400:
		return HTTP4xx
	}
	return Other
}

// Classify maps an error to its kind and HTTP status (0 = none).
func Classify(err error) (Kind, int) {
	var failure *Error
	if errors.As(err, &failure) {
		return failure.Kind, failure.Status
	}
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return Timeout, 0
	}
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &mismatch) {
		return Parse, 0
	}
	var address *url.Error
	var operation *net.OpError
	var certificate *tls.CertificateVerificationError
	if errors.As(err, &address) || errors.As(err, &operation) || errors.As(err, &certificate) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE) {
		return Network, 0
	}
	return Other, 0
}

// neverSent reports whether the failure proves the request did not leave the machine: the dial itself failed, to the
// server or to the proxy.
func neverSent(err error) bool {
	for current := err; current != nil; current = errors.Unwrap(current) {
		if operation, ok := current.(*net.OpError); ok && operation.Op == "dial" {
			return true
		}
		if _, ok := current.(*net.DNSError); ok {
			return true
		}
	}
	return false
}
