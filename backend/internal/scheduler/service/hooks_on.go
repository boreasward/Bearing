//go:build fakescript

package service

// A binary built with -tags fakescript, as the tests and the comparison with Python build it, takes the moment of the
// run and where the messages go from the environment. A released binary has neither hook (hooks_off.go).

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/boreasward/Bearing/backend/internal/scheduler/notify"
)

// TestHooks says whether this binary takes the hooks.
const TestHooks = true

// NowOverride is IA_DAILY_NOW (RFC 3339).
func NowOverride(io.Writer) (time.Time, bool, error) {
	text := os.Getenv("IA_DAILY_NOW")
	if text == "" {
		return time.Time{}, false, nil
	}
	now, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("IA_DAILY_NOW: %w", err)
	}
	return now.UTC(), true, nil
}

// SinkOverride is IA_NOTIFY_SINK: a file the messages are written to instead of being sent.
func SinkOverride(io.Writer) (notify.Sender, bool) {
	path := os.Getenv("IA_NOTIFY_SINK")
	if path == "" {
		return nil, false
	}
	return notify.FileSink{Path: path}, true
}
