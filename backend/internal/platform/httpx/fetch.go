package httpx

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Attempt is one try of a target. Kind is empty and Status 200 for the try that succeeded; Status 0 means no answer.
type Attempt struct {
	N         int
	Kind      Kind
	Status    int
	ElapsedMS int
	Source    string // the data source that was asked, set by callers that have several
}

// Error is a target that could not be fetched (Python's FetchError). Returned from inside a Fetch callable without
// attempts it is one classified failure that may be retried; with attempts it is final.
type Error struct {
	Message    string
	Kind       Kind
	Status     int // 0 = none
	Attempts   []Attempt
	Target     string
	RetryAfter *time.Duration
	TotalMS    *int // wall clock of the whole fetch, backoff waits included
}

func (e *Error) Error() string { return e.Message }

// ElapsedMS is TotalMS, or the sum of the attempts for an error built by hand.
func (e *Error) ElapsedMS() int {
	if e.TotalMS != nil {
		return *e.TotalMS
	}
	sum := 0
	for _, a := range e.Attempts {
		sum += a.ElapsedMS
	}
	return sum
}

// NewError is a classified failure.
func NewError(message string, kind Kind) *Error { return &Error{Message: message, Kind: kind} }

// StatusError is a classified HTTP failure; retryAfter is the Retry-After header, or "".
func StatusError(status int, message, retryAfter string) *Error {
	e := &Error{Message: message, Kind: KindForStatus(status), Status: status}
	if wait, ok := ParseRetryAfter(retryAfter); ok {
		e.RetryAfter = &wait
	}
	return e
}

// ParseRetryAfter reads delta-seconds or an HTTP date.
func ParseRetryAfter(value string) (time.Duration, bool) {
	text := strings.TrimSpace(value)
	if text == "" {
		return 0, false
	}
	if seconds, err := strconv.ParseFloat(text, 64); err == nil {
		return max(0, time.Duration(seconds*float64(time.Second))), true
	}
	when, err := http.ParseTime(text)
	if err != nil {
		return 0, false
	}
	return max(0, time.Until(when)), true
}

// Fetched is a successful fetch.
type Fetched[T any] struct {
	Value     T
	Attempts  []Attempt
	ElapsedMS int
}

// Fetch calls fn under policy: retryable kinds are tried again after the backoff, the rest fail at once. A 429 waits
// min(Retry-After, backoff) and never more than RetryAfterCap in total. The error is always an *Error.
func Fetch[T any](target string, fn func() (T, error), policy Policy, sleep func(time.Duration)) (Fetched[T], error) {
	if sleep == nil {
		sleep = time.Sleep
	}
	var attempts []Attempt
	started := time.Now()
	var waited429 time.Duration
	for n := 1; ; n++ {
		began := time.Now()
		value, err := fn()
		if err == nil {
			attempts = append(attempts, Attempt{N: n, Status: 200, ElapsedMS: millis(time.Since(began))})
			return Fetched[T]{Value: value, Attempts: attempts, ElapsedMS: millis(time.Since(started))}, nil
		}
		kind, status := Classify(err)
		var inner *Error
		isFetch := errors.As(err, &inner)
		if isFetch && len(inner.Attempts) > 0 {
			if inner.Target == "" {
				inner.Target = target
			}
			return Fetched[T]{}, inner
		}
		attempts = append(attempts, Attempt{N: n, Kind: kind, Status: status, ElapsedMS: millis(time.Since(began))})
		var retryAfter *time.Duration
		if isFetch {
			retryAfter = inner.RetryAfter
		}
		if n <= len(policy.Backoff) && retryable(kind, status) {
			delay := policy.Backoff[n-1]
			if kind == HTTP429 {
				if retryAfter != nil {
					delay = min(delay, *retryAfter)
				}
				delay = max(0, min(delay, RetryAfterCap-waited429))
				waited429 += delay
			}
			sleep(delay)
			continue
		}
		total := millis(time.Since(started))
		return Fetched[T]{}, &Error{
			Message: message(kind, status, err, isFetch, policy, n), Kind: kind, Status: status,
			Attempts: attempts, Target: target, RetryAfter: retryAfter, TotalMS: &total,
		}
	}
}

func millis(d time.Duration) int { return int(d.Round(time.Millisecond) / time.Millisecond) }

// message is what is stored as the failure reason. Texts of connection errors repeat the request URL (API keys), so
// only a fixed name is kept; Python names the requests exception class there.
func message(kind Kind, status int, err error, classified bool, policy Policy, attempts int) string {
	var base string
	switch {
	case classified:
		base = err.Error()
	case kind == Timeout:
		base = "timeout after " + secondsText(policy.Total) + "s"
	case kind == Network:
		base = "network error: ConnectionError"
	case kind == HTTP4xx || kind == HTTP5xx || kind == HTTP429:
		base = fmt.Sprintf("HTTP %d", status)
	default:
		base = err.Error()
	}
	base = truncate(clean(base), 270)
	if attempts > 1 {
		return fmt.Sprintf("%s (%d attempts)", base, attempts)
	}
	return base
}

func secondsText(d time.Duration) string { return strconv.FormatFloat(d.Seconds(), 'g', -1, 64) }

// Deadline runs fn and gives up after d with a timeout. The abandoned call is left to its own library timeout.
func Deadline[T any](d time.Duration, fn func() (T, error)) (T, error) {
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		value, err := fn()
		done <- result{value, err}
	}()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timer.C:
		var zero T
		return zero, NewError("timeout after "+secondsText(d)+"s", Timeout)
	}
}
