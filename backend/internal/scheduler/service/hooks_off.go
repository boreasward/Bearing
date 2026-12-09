//go:build !fakescript

package service

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/boreasward/Bearing/backend/internal/scheduler/notify"
)

// TestHooks says whether this binary takes the hooks.
const TestHooks = false

func ignored(log io.Writer, name string) {
	if os.Getenv(name) != "" && log != nil {
		fmt.Fprintf(log, "daily: 默认构建忽略 %s\n", name)
	}
}

// NowOverride is never set in a released binary.
func NowOverride(log io.Writer) (time.Time, bool, error) {
	ignored(log, "IA_DAILY_NOW")
	return time.Time{}, false, nil
}

// SinkOverride is never set in a released binary: messages go to Discord.
func SinkOverride(log io.Writer) (notify.Sender, bool) {
	ignored(log, "IA_NOTIFY_SINK")
	return nil, false
}
