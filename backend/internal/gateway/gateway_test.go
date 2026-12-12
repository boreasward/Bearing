package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpserver"
)

func init() { gin.SetMode(gin.TestMode) }

// client never uses a system proxy: every address in these tests is local.
var client = &http.Client{Transport: &http.Transport{Proxy: nil, DisableCompression: true}, Timeout: 10 * time.Second}

// serve starts a gateway whose service upstreams all point at addr. An empty password means no authentication.
func serve(t *testing.T, addr, password, staticDir string) *httptest.Server {
	t.Helper()
	if staticDir == "" {
		staticDir = t.TempDir()
	}
	engine, err := New(config.Config{
		PortfolioAddr: addr,
		ResearchAddr:  addr,
		AgentAddr:     addr,
		StaticDir:     staticDir,
		Server:        config.ServerConfig{Host: "127.0.0.1", User: "jianjustin", Password: password},
	})
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	return server
}

func upstream(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return hostOf(t, server)
}

// closedUpstream is a host:port nothing listens on.
func closedUpstream(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()
	return addr
}

type reply struct {
	status int
	header http.Header
	body   string
}

func send(t *testing.T, method, url, authorization, body string, headers ...string) reply {
	t.Helper()
	request, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return reply{response.StatusCode, response.Header, string(content)}
}

func basic(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

func expect(t *testing.T, got reply, status int, body string) {
	t.Helper()
	if got.status != status || got.body != body {
		t.Fatalf("got %d %q, want %d %q", got.status, got.body, status, body)
	}
}

func ok(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"from":"upstream"}`)
}

func TestHealthzNoAuth(t *testing.T) {
	g := serve(t, upstream(t, ok), "pw", "")
	expect(t, send(t, "GET", g.URL+"/healthz", "", ""), 200, `{"status":"ok"}`)
}

func TestAuthRequired(t *testing.T) {
	g := serve(t, upstream(t, ok), "pw", "")
	for _, authorization := range []string{
		"", basic("jianjustin", "wrong"), basic("someone", "pw"), "Bearer pw", "Basic !!!",
		"Basic " + base64.StdEncoding.EncodeToString([]byte("no-colon")),
	} {
		got := send(t, "GET", g.URL+"/api/account", authorization, "")
		expect(t, got, 401, `{"error":"unauthorized"}`)
		if challenge := got.header.Get("WWW-Authenticate"); challenge != `Basic realm="Hermes Investment Assistant"` {
			t.Fatalf("WWW-Authenticate = %q", challenge)
		}
	}
	for _, path := range []string{"/", "/assets/app.js", "/nope", "/api/unlisted"} {
		if got := send(t, "GET", g.URL+path, "", ""); got.status != 401 {
			t.Fatalf("%s without authentication: %d", path, got.status)
		}
	}
	expect(t, send(t, "GET", g.URL+"/api/account", basic("jianjustin", "pw"), ""), 200, `{"from":"upstream"}`)

	open := serve(t, upstream(t, ok), "", "")
	expect(t, send(t, "GET", open.URL+"/api/account", "", ""), 200, `{"from":"upstream"}`)
}

func TestProxyForwardsAuthorization(t *testing.T) {
	seen := make(chan string, 1)
	g := serve(t, upstream(t, func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
		ok(w, r)
	}), "pw", "")
	// Lower-case scheme-independent bytes must arrive untouched, so use the exact header the client sent.
	header := basic("jianjustin", "pw")
	send(t, "GET", g.URL+"/api/account", header, "")
	if got := <-seen; got != header {
		t.Fatalf("upstream saw %q, client sent %q", got, header)
	}
}

func TestProxyForwardsBody(t *testing.T) {
	body := "{\"ticker\": \"AAPL\",\n \"note\":\"买入 & ?=\"}"
	type request struct{ method, uri, contentType, body string }
	seen := make(chan request, 1)
	g := serve(t, upstream(t, func(w http.ResponseWriter, r *http.Request) {
		content, _ := io.ReadAll(r.Body)
		seen <- request{r.Method, r.RequestURI, r.Header.Get("Content-Type"), string(content)}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":"invalid","detail":"数量必须为正"}`)
	}), "", "")
	got := send(t, "POST", g.URL+"/api/trades?q=a%2Fb&x=1;y=2", "", body, "Content-Type", "application/json; charset=utf-8")
	expect(t, got, 400, `{"error":"invalid","detail":"数量必须为正"}`)
	want := request{"POST", "/api/trades?q=a%2Fb&x=1;y=2", "application/json; charset=utf-8", body}
	if r := <-seen; r != want {
		t.Fatalf("upstream saw %+v\nwant %+v", r, want)
	}
}

func TestProxyStreamsSSE(t *testing.T) {
	release := make(chan struct{})
	g := serve(t, upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: a\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		io.WriteString(w, "event: b\ndata: {}\n\n")
	}), "", "")

	response, err := client.Post(g.URL+"/api/chats/1/messages", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	reader := bufio.NewReader(response.Body)
	readFrame := func() string {
		type result struct {
			frame string
			err   error
		}
		done := make(chan result, 1)
		go func() {
			var frame strings.Builder
			for {
				line, err := reader.ReadString('\n')
				frame.WriteString(line)
				if err != nil || line == "\n" {
					done <- result{frame.String(), err}
					return
				}
			}
		}()
		select {
		case r := <-done:
			if r.err != nil {
				t.Fatalf("read frame: %v (%q)", r.err, r.frame)
			}
			return r.frame
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("the first frame was held back until the stream ended")
			return ""
		}
	}
	if frame := readFrame(); frame != "event: a\ndata: {}\n\n" {
		t.Fatalf("first frame %q", frame)
	}
	close(release) // only now does the upstream send the second frame
	if frame := readFrame(); frame != "event: b\ndata: {}\n\n" {
		t.Fatalf("second frame %q", frame)
	}
}

// A stream the upstream drops half way must not reach the browser looking complete.
func TestProxyAbortsTruncatedStream(t *testing.T) {
	g := serve(t, upstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: a\ndata: {}\n\n")
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}), "", "")
	response, err := client.Post(g.URL+"/api/chats/1/messages", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if content, err := io.ReadAll(response.Body); err == nil {
		t.Fatalf("truncated stream ended cleanly: %q", content)
	}
}

func TestProxyUpstreamDown(t *testing.T) {
	g := serve(t, closedUpstream(t), "", "")
	got := send(t, "GET", g.URL+"/api/account", "", "")
	expect(t, got, 502, `{"error":"upstream_unavailable"}`)
	if kind := got.header.Get("Content-Type"); !strings.HasPrefix(kind, "application/json") {
		t.Fatalf("Content-Type = %q", kind)
	}
	expect(t, send(t, "GET", g.URL+"/healthz", "", ""), 200, `{"status":"ok"}`)
}

func staticDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "dist")
	for path, content := range map[string]string{
		"dist/index.html":    "<!doctype html><title>ia</title>",
		"dist/assets/app.js": "console.log(1)",
		"dist/assets/a b.js": "spaced",
		"dist/notes.txt":     "not served",
		"secret":             "TOP SECRET",
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(root, "secret"), filepath.Join(dir, "assets", "link.js")); err != nil {
		t.Fatal(err)
	}
	return dir
}

// raw sends a request line exactly as written; http.Client would clean the path first.
func raw(t *testing.T, server *httptest.Server, target string) reply {
	t.Helper()
	conn, err := net.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	io.WriteString(conn, "GET "+target+" HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n")
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(response.Body)
	return reply{response.StatusCode, response.Header, string(content)}
}

func TestStaticServesIndexAndAssets(t *testing.T) {
	g := serve(t, closedUpstream(t), "", staticDir(t))
	index := send(t, "GET", g.URL+"/", "", "")
	expect(t, index, 200, "<!doctype html><title>ia</title>")
	if kind := index.header.Get("Content-Type"); kind != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", kind)
	}
	script := send(t, "GET", g.URL+"/assets/app.js", "", "")
	expect(t, script, 200, "console.log(1)")
	if kind := script.header.Get("Content-Type"); !strings.Contains(kind, "javascript") {
		t.Fatalf("Content-Type = %q", kind)
	}
	expect(t, send(t, "GET", g.URL+"/assets/a%20b.js", "", ""), 200, "spaced")
	expect(t, send(t, "GET", g.URL+"/assets/missing.js", "", ""), 404, `{"error":"not found"}`)
	expect(t, send(t, "GET", g.URL+"/assets/", "", ""), 404, `{"error":"not found"}`)
	for _, target := range []string{
		"/assets/../secret", "/assets/../../secret", "/assets/%2e%2e/%2e%2e/secret", "/assets/..%2f..%2fsecret",
		"/assets/%2e%2e%2f%2e%2e%2fsecret", "/assets/link.js",
	} {
		got := raw(t, g, target)
		if (got.status != 403 && got.status != 404) || strings.Contains(got.body, "TOP SECRET") {
			t.Fatalf("%s: %d %q", target, got.status, got.body)
		}
	}
	expect(t, raw(t, g, "/assets/../../secret"), 403, `{"error":"forbidden"}`)
}

func TestStaticNotBuilt(t *testing.T) {
	dir := t.TempDir()
	g := serve(t, upstream(t, ok), "", dir)
	expect(t, send(t, "GET", g.URL+"/", "", ""), 503,
		`{"error":"frontend_not_built","expected":"`+filepath.Join(dir, "index.html")+`"}`)
	expect(t, send(t, "GET", g.URL+"/api/account", "", ""), 200, `{"from":"upstream"}`)

	absent := serve(t, upstream(t, ok), "", filepath.Join(dir, "no", "such", "dist"))
	if got := send(t, "GET", absent.URL+"/", "", ""); got.status != 503 {
		t.Fatalf("missing static directory: %d %q", got.status, got.body)
	}
}

func TestUnknownPath404(t *testing.T) {
	g := serve(t, closedUpstream(t), "pw", "")
	header := basic("jianjustin", "pw")
	for _, method := range []string{"GET", "DELETE", "POST"} {
		for _, path := range []string{"/nope", "/api", "/healthz/", "/index.html"} {
			expect(t, send(t, method, g.URL+path, header, ""), 404, `{"error":"not found"}`)
		}
	}
}

func TestResolveBindHost(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "localhost", "::1"} {
		got, err := ResolveBindHost(config.ServerConfig{Host: host})
		if err != nil || got != host {
			t.Fatalf("%s: %q %v", host, got, err)
		}
	}
	_, err := ResolveBindHost(config.ServerConfig{Host: "0.0.0.0", Password: "pw"})
	want := "Refusing to bind dashboard to public host '0.0.0.0'. " +
		"Set HERMES_DASHBOARD_ALLOW_PUBLIC=1 to opt in (and front it with TLS)."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	_, err = ResolveBindHost(config.ServerConfig{Host: "0.0.0.0", AllowPublic: true})
	want = "Refusing to bind dashboard to public host '0.0.0.0' without auth. " +
		"Set SERVER_PWD (or HERMES_DASHBOARD_PASSWORD) first."
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	got, err := ResolveBindHost(config.ServerConfig{Host: "0.0.0.0", AllowPublic: true, Password: "pw"})
	if err != nil || got != "0.0.0.0" {
		t.Fatalf("%q %v", got, err)
	}
}

// Anything not matched by a route rule gets 404 from the gateway directly; an upstream's own 404 body is kept as is.
func TestUnmatchedAPIReturns404(t *testing.T) {
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		if target, found := Resolve(method, "/api/nope"); found {
			t.Fatalf("%s /api/nope -> %q %v, want unmatched", method, target, found)
		}
	}
	for _, path := range []string{"/", "/api", "/api/", "/healthz", "/assets/app.js", "/apix/today"} {
		if target, found := Resolve("GET", path); found {
			t.Fatalf("%s resolved to %q", path, target)
		}
	}
	g := serve(t, upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/plans/999" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Seen", r.Method+" "+r.URL.Path)
		w.WriteHeader(404)
		io.WriteString(w, "{\n  \"error\": \"not found\"\n}")
	}), "", "")
	for _, method := range []string{"GET", "DELETE"} {
		expect(t, send(t, method, g.URL+"/api/nope", "", ""), 404, `{"error":"not found"}`)
	}
	// an upstream 404 is returned verbatim (including empty body without gin appending its own text)
	got := send(t, "GET", g.URL+"/api/plans/1", "", "")
	expect(t, got, 404, "{\n  \"error\": \"not found\"\n}")
	if got.header.Get("X-Seen") != "GET /api/plans/1" {
		t.Fatalf("X-Seen = %q", got.header.Get("X-Seen"))
	}
	expect(t, send(t, "GET", g.URL+"/api/plans/999", "", ""), 404, "")
}

func TestResolvePrefersTheLongestPrefixAndMethod(t *testing.T) {
	table := []Route{
		{Prefix: "/api/", Target: TargetResearch},
		{Prefix: "/api/bars/", Target: "marketdata"},
		{Prefix: "/api/plans/", Method: "GET", Target: TargetPortfolio},
	}
	for _, c := range []struct {
		method, path string
		want         Target
	}{
		{"GET", "/api/bars/AAPL", "marketdata"},
		{"GET", "/api/plans/1", TargetPortfolio},
		{"POST", "/api/plans/1", TargetResearch},
		{"GET", "/api/briefs", TargetResearch},
	} {
		if got, found := resolve(table, c.method, c.path); !found || got != c.want {
			t.Errorf("%s %s -> %q %v, want %q", c.method, c.path, got, found, c.want)
		}
	}
}

func TestNewRejectsBadUpstream(t *testing.T) {
	for _, raw := range []string{"", "http://127.0.0.1:8787", "bad host"} {
		if _, err := New(config.Config{PortfolioAddr: raw, ResearchAddr: "127.0.0.1:2", AgentAddr: "127.0.0.1:4"}); err == nil {
			t.Errorf("PortfolioAddr %q accepted", raw)
		}
	}
}

// A route table that names a destination without a proxy must fail at start-up, not panic on the first request.
func TestNewRejectsRouteWithoutProxy(t *testing.T) {
	saved := Routes
	t.Cleanup(func() { Routes = saved })
	Routes = append([]Route{{Prefix: "/api/plans", Method: "GET", Target: "ledger"}}, saved...)
	_, err := New(config.Config{PortfolioAddr: "127.0.0.1:3", ResearchAddr: "127.0.0.1:2", AgentAddr: "127.0.0.1:4", StaticDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "ledger") {
		t.Fatalf("err = %v, want an error naming the missing destination ledger", err)
	}
}

// A client that leaves before the upstream answered is not an upstream failure: nothing is written, nothing logged.
func TestProxyClientCanceledIsSilent(t *testing.T) {
	var logs strings.Builder
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })

	started := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	target := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	parsed, _ := url.Parse("http://" + target)
	proxy := httpserver.NewProxy(parsed)

	ctx, cancel := context.WithCancel(context.Background())
	request := httptest.NewRequest("GET", "/api/briefs", nil).WithContext(ctx)
	recorder := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { proxy.ServeHTTP(recorder, request); close(done) }()
	<-started
	cancel()
	<-done
	if recorder.Code != 200 || recorder.Body.Len() != 0 || recorder.Flushed {
		t.Fatalf("a canceled request got a response: %d %q", recorder.Code, recorder.Body.String())
	}
	if strings.Contains(logs.String(), "upstream unavailable") {
		t.Fatalf("a canceled request was logged as unavailable: %s", logs.String())
	}

	// Any other failure still answers 502 with the usual body.
	down, _ := url.Parse("http://" + closedUpstream(t))
	recorder = httptest.NewRecorder()
	httpserver.NewProxy(down).ServeHTTP(recorder, httptest.NewRequest("GET", "/api/briefs", nil))
	if recorder.Code != 502 || recorder.Body.String() != `{"error":"upstream_unavailable"}` {
		t.Fatalf("unreachable upstream: %d %q", recorder.Code, recorder.Body.String())
	}
}
