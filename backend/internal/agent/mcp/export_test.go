package mcp

import "time"

// SetDrainGrace shortens how long a finishing server waits for the call in flight, for one test.
func SetDrainGrace(d time.Duration) (restore func()) {
	was := drainGrace
	drainGrace = d
	return func() { drainGrace = was }
}
