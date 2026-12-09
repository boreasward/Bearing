package mcp_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/agent/mcp"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

const slowRequest = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_account","arguments":{}}}` + "\n"

// slowSurface answers portfolio tools only once release is closed; received says a call has arrived.
func slowSurface(t *testing.T) (s *surface, received chan struct{}, release chan struct{}) {
	t.Helper()
	s = newSurface(t, contracttest.MCPSeededDB(t))
	received, release = make(chan struct{}, 8), make(chan struct{})
	owner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- struct{}{}
		select {
		case <-release:
		case <-time.After(30 * time.Second):
		}
		_, _ = io.WriteString(w, `{"data": {"done": true}}`)
	}))
	t.Cleanup(owner.Close)
	s.d.Portfolio = portfolioclient.New(owner.URL, nil)
	return s, received, release
}

func (s *surface) recorded(agentSession string) (n int) {
	s.t.Helper()
	if err := s.conn.Raw("SELECT count(*) FROM v3_tool_calls WHERE agent_session = ?", agentSession).Scan(&n).Error; err != nil {
		s.t.Fatal(err)
	}
	return n
}

// R4-A1: told to stop (a signal) while a tool is running, the server finishes that call, records it and takes no more.
func TestServeStopsAfterTheCallInFlight(t *testing.T) {
	s, received, release := slowSurface(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	in, feed := io.Pipe()
	defer feed.Close()
	go func() { _, _ = io.WriteString(feed, slowRequest+slowRequest) }()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- mcp.Serve(ctx, s.d, env("chat", "stop"), in, &out) }()

	<-received
	stop()
	select {
	case err := <-done:
		t.Fatalf("returned while the call was running: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not return")
	}
	if n := s.recorded("stop"); n != 1 {
		t.Errorf("%d calls recorded, want the one in flight only", n)
	}
	if !strings.Contains(out.String(), `\"ref\": \"call:1\"`) || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("replies %s", out.String())
	}
}

// The input ending (Pi is gone) lets the call in flight finish as well.
func TestServeFinishesTheCallWhenTheInputEnds(t *testing.T) {
	s, received, release := slowSurface(t)
	in, feed := io.Pipe()
	done := make(chan error, 1)
	var out bytes.Buffer
	go func() { done <- mcp.Serve(context.Background(), s.d, env("chat", "eof"), in, &out) }()
	if _, err := io.WriteString(feed, slowRequest); err != nil {
		t.Fatal(err)
	}
	<-received
	_ = feed.Close()
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("did not return")
	}
	if n := s.recorded("eof"); n != 1 {
		t.Errorf("%d calls recorded", n)
	}
}

// A call that never ends does not keep the process for ever.
func TestServeGivesUpAfterTheGrace(t *testing.T) {
	defer mcp.SetDrainGrace(200 * time.Millisecond)()
	s, received, release := slowSurface(t)
	free := sync.OnceFunc(func() { close(release) })
	defer free()
	in, feed := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- mcp.Serve(context.Background(), s.d, env("chat", "stuck"), in, io.Discard) }()
	if _, err := io.WriteString(feed, slowRequest); err != nil {
		t.Fatal(err)
	}
	<-received
	_ = feed.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("gave up without saying so")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting")
	}
	// A real process exits here; this one goes on, so the abandoned call is let to end and write its row before the
	// cleanups drop the schema under it.
	free()
	for deadline := time.Now().Add(10 * time.Second); s.recorded("stuck") != 1; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the abandoned call never ended")
		}
	}
}
