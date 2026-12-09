package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// AC-48: with no Python upstream nothing is forwarded for what no rule names, least of all to the gateway's own port.
func TestNoUpstreamWhenEmpty(t *testing.T) {
	static := t.TempDir()
	if err := os.WriteFile(filepath.Join(static, "index.html"), []byte("<html>app</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := serve(t, "", "pw", static)
	auth := basic("jianjustin", "pw")
	for _, request := range [][2]string{{"GET", "/api/x"}, {"POST", "/api/x"}, {"GET", "/api/chats/"}, {"DELETE", "/api/account"},
		{"GET", "/api/"}, {"GET", "/elsewhere"}} {
		got := send(t, request[0], server.URL+request[1], auth, "")
		if got.status != http.StatusNotFound || got.body != `{"error":"not found"}` {
			t.Errorf("%v: %d %s", request, got.status, got.body)
		}
	}
	if got := send(t, "GET", server.URL+"/api/x", "", ""); got.status != http.StatusUnauthorized {
		t.Errorf("without a password: %d %s", got.status, got.body)
	}
	if got := send(t, "GET", server.URL+"/", auth, ""); got.status != http.StatusOK || got.body != "<html>app</html>" {
		t.Errorf("the frontend: %d %s", got.status, got.body)
	}
	// a route that names a service still goes there
	if got := send(t, "GET", server.URL+"/api/account", auth, ""); got.status != http.StatusBadGateway {
		t.Errorf("/api/account: %d %s", got.status, got.body)
	}
}
