package httpserver

import (
	"context"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestRequireLoopback(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8791", "localhost:8791", "[::1]:8791"} {
		if err := RequireLoopback(addr); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8791", ":8791", "[::]:8791", "192.168.1.2:8791", "example.com:8791", "127.0.0.1"} {
		if err := RequireLoopback(addr); err == nil {
			t.Errorf("%s accepted", addr)
		}
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	return listener.Addr().String()
}

func TestRunShutsDownOnCancel(t *testing.T) {
	entered := make(chan struct{})
	srv := &http.Server{Addr: freeAddr(t), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		close(entered)
		<-r.Context().Done() // a stream that never ends by itself
	})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, srv, 200*time.Millisecond) }()

	client := &http.Client{Transport: &http.Transport{Proxy: nil}}
	var response *http.Response
	var err error
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if response, err = client.Get("http://" + srv.Addr); err == nil {
			break
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	<-entered
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
	if _, err := net.DialTimeout("tcp", srv.Addr, time.Second); err == nil {
		t.Fatal("the port is still listening")
	}
}

func TestRunReportsListenFailure(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	err = Run(context.Background(), &http.Server{Addr: listener.Addr().String()}, time.Second)
	if err == nil {
		t.Fatal("a port in use must be reported")
	}
}

func TestGraceLeavesTheProcessUnderFiveSeconds(t *testing.T) {
	if Grace >= 5*time.Second || Grace < time.Second {
		t.Fatalf("Grace = %v", Grace)
	}
}
