package gateway

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// tagged is an upstream that answers with its own name and what it was asked, so a test can tell who got the request.
func tagged(t *testing.T, name string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"from":"`+name+`","method":"`+r.Method+`","path":"`+r.URL.Path+`"}`)
	}))
	t.Cleanup(server.Close)
	return server
}

func hostOf(t *testing.T, server *httptest.Server) string {
	t.Helper()
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}

// allUpstreams starts a gateway in front of a fake Python, portfolio, research and agent.
func allUpstreams(t *testing.T) *httptest.Server {
	t.Helper()
	python, portfolio, research, agent := tagged(t, "python"), tagged(t, "portfolio"), tagged(t, "research"), tagged(t, "agent")
	engine, err := New(config.Config{
		PythonUpstream: python.URL,
		PortfolioAddr:  hostOf(t, portfolio),
		ResearchAddr:   hostOf(t, research),
		AgentAddr:      hostOf(t, agent),
		StaticDir:      t.TempDir(),
		Server:         config.ServerConfig{Host: "127.0.0.1", User: "jianjustin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(engine)
	t.Cleanup(gateway.Close)
	return gateway
}

func from(t *testing.T, gateway *httptest.Server, method, path string) string {
	t.Helper()
	got := send(t, method, gateway.URL+path, "", "")
	for _, name := range []string{"python", "portfolio", "research", "agent"} {
		if strings.Contains(got.body, `"from":"`+name+`"`) {
			return name
		}
	}
	t.Fatalf("%s %s: unexpected reply %d %q", method, path, got.status, got.body)
	return ""
}

// AC-9, AC-10, AC-11, AC-12: every migrated route reaches the Go service and not Python.
func TestMigratedRoutesReachTheGoServices(t *testing.T) {
	gateway := allUpstreams(t)
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/today", "portfolio"},
		{"GET", "/api/plans", "portfolio"},
		{"GET", "/api/plans?group=ended&limit=5", "portfolio"},
		{"GET", "/api/plans/7", "portfolio"},
		{"GET", "/api/plans/abc", "portfolio"}, // Go answers the 400 itself
		{"GET", "/api/account", "portfolio"},
		{"GET", "/api/ledger", "portfolio"},
		{"GET", "/api/retrospect?week=2026-11-02", "portfolio"},
		{"POST", "/api/trades", "portfolio"},
		{"POST", "/api/cash-flows", "portfolio"},
		{"POST", "/api/reconcile", "portfolio"},
		{"POST", "/api/voids", "portfolio"},
		{"POST", "/api/plans/7/stop-order", "portfolio"},
		{"POST", "/api/plans/7/raise-stop", "portfolio"},
		{"POST", "/api/plans/7/cancel", "portfolio"},
		{"GET", "/api/watchlist", "research"},
		{"GET", "/api/watchlist/MSFT", "research"},
		{"GET", "/api/signals/stats", "research"},
		{"GET", "/api/market", "research"},
		{"GET", "/api/backtest", "research"},
		{"GET", "/api/backtest/reference?plan_id=1", "research"},
		{"GET", "/api/backtest/history?ticker=MSFT", "research"},
		{"GET", "/api/runs", "research"},
	} {
		if got := from(t, gateway, c.method, c.path); got != c.want {
			t.Errorf("%s %s reached %s, want %s", c.method, c.path, got, c.want)
		}
	}
}

// AC-42: the briefs, chats and settings interfaces reach agent.
func TestAgentRoutes(t *testing.T) {
	gateway := allUpstreams(t)
	const chat = "00000000-0000-4000-8000-000000000001"
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/briefs?limit=5"},
		{"GET", "/api/briefs/latest"},
		{"GET", "/api/briefs/2026-11-04"},
		{"GET", "/api/chats"},
		{"POST", "/api/chats"},
		{"GET", "/api/chats/" + chat},
		{"GET", "/api/chats/" + chat + "/calls?agent_session=a&ref=call:1"},
		{"POST", "/api/chats/" + chat + "/messages"},
		{"POST", "/api/chats/" + chat + "/cancel"},
		{"GET", "/api/settings"},
		{"GET", "/api/settings/options"},
		{"PUT", "/api/settings"},
	} {
		if got := from(t, gateway, c.method, c.path); got != "agent" {
			t.Errorf("%s %s reached %s, want agent", c.method, c.path, got)
		}
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/briefs/"},
		{"POST", "/api/briefs"},
		{"DELETE", "/api/chats/x"},
		{"GET", "/api/chats/x/messages"},
		{"POST", "/api/settings"},
		{"GET", "/api/something-new"},
		{"POST", "/api/something-new"},
	} {
		if got := from(t, gateway, c.method, c.path); got != "python" {
			t.Errorf("%s %s reached %s, want python", c.method, c.path, got)
		}
	}
	if target, _ := Resolve("HEAD", "/api/briefs"); target != TargetPython {
		t.Errorf("HEAD /api/briefs -> %q, want python", target)
	}
	// no business interface is left on Python: only the fallback names it
	for _, route := range Routes {
		if route.Target == TargetPython && route != (Route{Prefix: "/api/", Target: TargetPython}) {
			t.Errorf("a rule still sends an interface to Python: %+v", route)
		}
	}
}

// AC-42: the answer of a chat arrives frame by frame, and an agent that is down is a 502, never Python.
func TestGatewayStreamsAgentSSE(t *testing.T) {
	var finished atomic.Bool
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer finished.Store(true)
		w.Header().Set("Content-Type", "text/event-stream")
		for i := 0; i < 5; i++ {
			fmt.Fprintf(w, "event: text\ndata: {\"n\": %d}\n\n", i)
			w.(http.Flusher).Flush()
			time.Sleep(100 * time.Millisecond)
		}
	}))
	t.Cleanup(agent.Close)
	python := tagged(t, "python")
	front := func(addr string) *httptest.Server {
		engine, err := New(config.Config{PythonUpstream: python.URL, PortfolioAddr: "127.0.0.1:1",
			ResearchAddr: "127.0.0.1:1", AgentAddr: addr, StaticDir: t.TempDir(),
			Server: config.ServerConfig{Host: "127.0.0.1", User: "jianjustin"}})
		if err != nil {
			t.Fatal(err)
		}
		gateway := httptest.NewServer(engine)
		t.Cleanup(gateway.Close)
		return gateway
	}
	response, err := client.Post(front(hostOf(t, agent)).URL+"/api/chats/1/messages", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader, frames := bufio.NewReader(response.Body), 0
	for frames < 2 {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\n" {
			frames++
		}
	}
	if finished.Load() {
		t.Error("the second frame only arrived once the upstream had finished")
	}
	down := front(strings.TrimPrefix(closedUpstream(t), "http://"))
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/briefs"}, {"POST", "/api/chats/1/messages"}, {"PUT", "/api/settings"},
	} {
		got := send(t, c.method, down.URL+c.path, "", "")
		if got.status != 502 || got.body != `{"error":"upstream_unavailable"}` {
			t.Errorf("%s %s: %d %q, want 502 upstream_unavailable", c.method, c.path, got.status, got.body)
		}
	}
}

// The answer may start while the request body is still on its way. net/http would then take the rest of the body for
// itself, the upstream would get a truncated request and the stream would break off.
func TestGatewayAnswersWhileTheRequestIsStillArriving(t *testing.T) {
	agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		controller := http.NewResponseController(w)
		if err := controller.EnableFullDuplex(); err != nil {
			t.Error(err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: started\n\n")
		_ = controller.Flush()
		body, err := io.ReadAll(r.Body)
		fmt.Fprintf(w, "data: got %s %v\n\n", body, err)
	}))
	t.Cleanup(agent.Close)
	engine, err := New(config.Config{AgentAddr: hostOf(t, agent), PortfolioAddr: "127.0.0.1:1",
		ResearchAddr: "127.0.0.1:1", StaticDir: t.TempDir(),
		Server: config.ServerConfig{Host: "127.0.0.1", User: "jianjustin"}})
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(engine)
	t.Cleanup(gateway.Close)

	body, sender := io.Pipe()
	defer sender.Close() // before the servers close: they wait for this request to end
	// a gateway that waits for the whole body would wait for ever: this ends the request, so the test fails instead
	stuck := time.AfterFunc(5*time.Second, func() { sender.CloseWithError(errors.New("no answer after 5s")) })
	defer stuck.Stop()
	request, err := http.NewRequest("POST", gateway.URL+"/api/chats/1/messages", body)
	if err != nil {
		t.Fatal(err)
	}
	request.ContentLength = int64(len("first,rest"))
	go func() { _, _ = io.WriteString(sender, "first,") }()
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("the answer did not start before the body was complete: %v", err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	if line, err := reader.ReadString('\n'); line != "data: started\n" {
		t.Fatalf("first line %q, %v", line, err)
	}
	if _, err := io.WriteString(sender, "rest"); err != nil {
		t.Fatalf("sending the rest of the body: %v", err)
	}
	rest, err := io.ReadAll(reader)
	if err != nil || string(rest) != "\ndata: got first,rest <nil>\n\n" {
		t.Errorf("the upstream's answer after the whole body: %q, %v", rest, err)
	}
}

// AC-13: the same path can go to different services for different methods; whatever a rule does not name exactly
// (other methods, trailing slash, HEAD, extra segments) stays on Python.
func TestSamePathDifferentMethodDifferentTarget(t *testing.T) {
	gateway := allUpstreams(t)
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/plans/7", "portfolio"},
		{"DELETE", "/api/plans/7", "python"},
		{"PUT", "/api/plans/7", "python"},
		{"POST", "/api/plans", "python"},
		{"POST", "/api/plans/7", "python"},
		{"GET", "/api/plans/7/cancel", "python"},
		{"GET", "/api/trades", "python"},
		{"POST", "/api/today", "python"},
		{"POST", "/api/watchlist", "python"},
		{"GET", "/api/plans/", "python"},
		{"GET", "/api/plans/7/", "python"},
		{"GET", "/api/plans/7/extra", "python"},
		{"POST", "/api/plans//cancel", "python"},
		{"GET", "/api/watchlist/", "python"},
		{"GET", "/api/watchlist/MSFT/extra", "python"},
		{"GET", "/api/backtest/other", "python"},
		{"GET", "/api/settings", "agent"},
		{"DELETE", "/api/settings", "python"},
	} {
		if got := from(t, gateway, c.method, c.path); got != c.want {
			t.Errorf("%s %s reached %s, want %s", c.method, c.path, got, c.want)
		}
	}
	if got := send(t, "HEAD", gateway.URL+"/api/plans", "", ""); got.status != 200 {
		t.Errorf("HEAD /api/plans: %d", got.status)
	} // HEAD is not GET: it went to Python (a HEAD reply has no body to tell, so check the table directly)
	if target, found := Resolve("HEAD", "/api/plans"); !found || target != TargetPython {
		t.Errorf("HEAD /api/plans -> %q %v, want python", target, found)
	}
}

// AC-14: a Go service that is down answers 502 through its own proxy; the request is never retried on Python.
func TestGoServiceDownIs502AndDoesNotFallBackToPython(t *testing.T) {
	python := tagged(t, "python")
	engine, err := New(config.Config{
		PythonUpstream: python.URL,
		PortfolioAddr:  strings.TrimPrefix(closedUpstream(t), "http://"),
		ResearchAddr:   strings.TrimPrefix(closedUpstream(t), "http://"),
		AgentAddr:      strings.TrimPrefix(closedUpstream(t), "http://"),
		StaticDir:      t.TempDir(),
		Server:         config.ServerConfig{Host: "127.0.0.1", User: "jianjustin"},
	})
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(engine)
	t.Cleanup(gateway.Close)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/plans"}, {"POST", "/api/trades"}, {"GET", "/api/watchlist"}, {"GET", "/api/runs"},
	} {
		got := send(t, c.method, gateway.URL+c.path, "", "")
		if got.status != 502 || got.body != `{"error":"upstream_unavailable"}` {
			t.Errorf("%s %s: %d %q, want 502 upstream_unavailable", c.method, c.path, got.status, got.body)
		}
	}
	expect(t, send(t, "GET", gateway.URL+"/api/unlisted", "", ""), 200, `{"from":"python","method":"GET","path":"/api/unlisted"}`)
}

func TestResolveExactBeatsPrefix(t *testing.T) {
	table := []Route{
		{Prefix: "/api/", Target: TargetPython},
		{Method: "GET", Pattern: "/api/plans/{}", Target: TargetPortfolio},
		{Prefix: "/api/plans/", Target: "other"},
	}
	for _, c := range []struct {
		method, path string
		want         Target
	}{
		{"GET", "/api/plans/1", TargetPortfolio},
		{"POST", "/api/plans/1", "other"},
		{"GET", "/api/plans/1/x", "other"},
		{"GET", "/api/plans", TargetPython},
	} {
		if got, found := resolve(table, c.method, c.path); !found || got != c.want {
			t.Errorf("%s %s -> %q %v, want %q", c.method, c.path, got, found, c.want)
		}
	}
}

func TestMatchPattern(t *testing.T) {
	for _, c := range []struct {
		pattern, path string
		want          bool
	}{
		{"/api/plans/{}", "/api/plans/1", true},
		{"/api/plans/{}", "/api/plans/", false},
		{"/api/plans/{}", "/api/plans", false},
		{"/api/plans/{}", "/api/plans/1/2", false},
		{"/api/plans/{}/cancel", "/api/plans/x/cancel", true},
		{"/api/plans/{}/cancel", "/api/plans//cancel", false},
		{"/api/plans", "/api/plans/", false},
	} {
		if got := matchPattern(c.pattern, c.path); got != c.want {
			t.Errorf("matchPattern(%q, %q) = %v", c.pattern, c.path, got)
		}
	}
}

func TestNewRejectsBadServiceAddresses(t *testing.T) {
	base := config.Config{PythonUpstream: "http://127.0.0.1:1", PortfolioAddr: "127.0.0.1:2", ResearchAddr: "127.0.0.1:3",
		AgentAddr: "127.0.0.1:4"}
	if _, err := New(base); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*config.Config){
		func(c *config.Config) { c.PortfolioAddr = "" },
		func(c *config.Config) { c.ResearchAddr = "" },
		func(c *config.Config) { c.AgentAddr = "" },
	} {
		cfg := base
		mutate(&cfg)
		if _, err := New(cfg); err == nil {
			t.Errorf("accepted %+v", cfg)
		}
	}
}
