package collect

import (
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

var crumb = regexp.MustCompile(`(?i)(crumb=)[^&\s"']+`)

// withDeadline bounds a library call that takes no context.
func withDeadline[T any](fn func() (T, error)) (T, error) {
	return httpx.Deadline(httpx.HardDeadline, fn)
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
