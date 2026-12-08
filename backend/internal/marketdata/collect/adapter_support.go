package collect

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/sec"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

var crumb = regexp.MustCompile(`(?i)(crumb=)[^&\s"']+`)

// withDeadline bounds a library call that takes no context.
func withDeadline[T any](ctx context.Context, fn func() (T, error)) (T, error) {
	return httpx.Deadline(ctx, httpx.HardDeadline, fn)
}

// yahooError gives a Yahoo failure the fetch kind and the fixed wording Python stores: the library's own texts repeat
// request URLs.
func yahooError(err error) error {
	var classified *httpx.Error
	switch {
	case err == nil || errors.As(err, &classified):
		return err
	case errors.Is(err, yahoo.ErrEmpty):
		return httpx.NewError(crumb.ReplaceAllString(err.Error(), "$1***"), httpx.Empty)
	case errors.Is(err, yahoo.ErrRateLimited):
		return &httpx.Error{Message: "HTTP 429", Kind: httpx.HTTP429, Status: 429}
	case errors.Is(err, yahoo.ErrTimeout):
		return httpx.NewError("timeout after 30s", httpx.Timeout)
	case errors.Is(err, yahoo.ErrNetwork):
		return httpx.NewError("network error: ConnectionError", httpx.Network)
	}
	kind, status := httpx.Classify(err)
	return &httpx.Error{Message: crumb.ReplaceAllString(err.Error(), "$1***"), Kind: kind, Status: status}
}

// latestDay is the newest of the dates as ISO text, nil without one.
func latestDay(days []time.Time) *string {
	if len(days) == 0 {
		return nil
	}
	text := slices.MaxFunc(days, time.Time.Compare).Format(time.DateOnly)
	return &text
}

// latestMoment is the newest of the moments as ISO text in UTC, nil without one.
func latestMoment(moments []time.Time) *string {
	if len(moments) == 0 {
		return nil
	}
	text := pyjson.Isoformat(slices.MaxFunc(moments, time.Time.Compare).UTC())
	return &text
}

// secOutcome keeps the real per-request attempts of one target's SEC requests, successful retries before a parsing
// failure included (adapter_support.sec_outcome).
func secOutcome(trace *sec.Trace, rows any, err error) (Output, error) {
	var attempts []httpx.Attempt
	elapsed := 0
	for _, outcome := range trace.Outcomes {
		attempts = append(attempts, outcome.Attempts...)
		elapsed += outcome.ElapsedMS
	}
	if err == nil {
		if len(trace.Outcomes) == 0 {
			return Output{Rows: rows}, nil
		}
		return Output{Rows: rows, Inner: &Inner{Attempts: attempts, ElapsedMS: elapsed}}, nil
	}
	var failure *httpx.Error
	if errors.As(err, &failure) {
		own := len(trace.Outcomes) > 0 && trace.Outcomes[len(trace.Outcomes)-1].Err == error(failure)
		if len(trace.Outcomes) > 0 && !own {
			attempts = append(attempts, failure.Attempts...)
		}
		if len(attempts) == 0 {
			attempts = failure.Attempts
		}
		return Output{}, &httpx.Error{Message: failure.Message, Kind: failure.Kind, Status: failure.Status,
			Target: failure.Target, Attempts: attempts, TotalMS: &elapsed}
	}
	kind, status := httpx.Classify(err)
	var refused *sec.InvalidError
	if kind == httpx.Other && errors.As(err, &refused) {
		kind = httpx.Parse
	}
	return Output{}, &httpx.Error{Message: err.Error(), Kind: kind, Status: status, Attempts: attempts,
		TotalMS: &elapsed}
}
