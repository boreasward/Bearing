// Package httpserver holds what every long-running service does the same way.
package httpserver

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"
)

// Grace is how long open requests get to finish after SIGINT or SIGTERM; the rest are cut, so that the process is
// gone within five seconds even with a stream still open.
const Grace = 4 * time.Second

// RequireLoopback rejects every listen address that other machines could reach: internal APIs have no authentication.
func RequireLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("listen address %q: %w", addr, err)
	}
	switch host {
	case "127.0.0.1", "localhost", "::1":
		return nil
	}
	return fmt.Errorf("refusing to listen on %q: internal services have no authentication and bind to loopback only "+
		"(127.0.0.1, localhost or ::1)", addr)
}

// Run serves srv until ctx ends, then shuts it down, waiting at most grace for open requests.
func Run(ctx context.Context, srv *http.Server, grace time.Duration) error {
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	deadline, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	err := srv.Shutdown(deadline)
	if errors.Is(err, context.DeadlineExceeded) {
		return srv.Close()
	}
	return err
}
