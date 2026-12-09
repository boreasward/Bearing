package portfolio

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

// R4-A6: a tool may take as long as it takes (the turn's own timeout bounds it). Only the reads keep a limit of their
// own, here shortened: a write that outlasts it still comes back as the success it was.
func TestSlowToolOutlastsTheReadTimeout(t *testing.T) {
	defer func(was time.Duration) { readTimeout = was }(readTimeout)
	readTimeout = 100 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(400 * time.Millisecond)
		_, _ = w.Write([]byte(`{"data": {"done": true}}`))
	}))
	defer server.Close()
	result, err := New(server.URL, nil).Tool(context.Background(), "record_trade", toolapi.Request{Args: []byte("{}")})
	if err != nil || string(result.Data) != `{"done":true}` {
		t.Fatalf("%s %v", result.Data, err)
	}
}
