package nasdaq_test

// Each case of contracts/golden/adapters/earnings/nasdaq.* is served by a local server and compared with what Python's
// fetch_earnings_date made of it.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/nasdaq"
	"github.com/boreasward/Bearing/backend/internal/platform/golden"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

func answer(date *time.Time, err error) map[string]any {
	if err != nil {
		kind, status := httpx.Classify(err)
		out := map[string]any{"error": err.Error(), "kind": kind, "status": nil}
		if status != 0 {
			out["status"] = status
		}
		return out
	}
	if date == nil {
		return map[string]any{"status": "unknown", "earnings_date": nil}
	}
	return map[string]any{"status": "known", "earnings_date": date.Format(time.DateOnly)}
}

func TestEarningsDateMatchesPython(t *testing.T) {
	for _, c := range golden.Prefixed(t, golden.Load(t, "adapters/earnings"), "nasdaq.") {
		t.Run(c.Name, func(t *testing.T) {
			var in struct {
				Today  string `json:"today"`
				Status int    `json:"status"`
				Body   string `json:"body"`
			}
			c.Decode(t, &in)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/analyst/SNDK/earnings-date" {
					t.Errorf("path: %s", r.URL.Path)
				}
				if r.Header.Get("User-Agent") == "" || r.Header.Get("Accept") != "application/json, text/plain, */*" {
					t.Errorf("headers: %v", r.Header)
				}
				w.Header().Set("Location", "/elsewhere")
				w.WriteHeader(in.Status)
				_, _ = w.Write([]byte(in.Body))
			}))
			defer server.Close()
			today, err := time.Parse(time.DateOnly, in.Today)
			if err != nil {
				t.Fatal(err)
			}
			client := nasdaq.Client{BaseURL: server.URL}
			c.Check(t, answer(client.EarningsDate(context.Background(), "sndk", today)))
		})
	}
}

func TestEarningsDateWithoutAServer(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	_, err := (&nasdaq.Client{BaseURL: server.URL}).EarningsDate(context.Background(), "SNDK", time.Now())
	if kind, _ := httpx.Classify(err); err == nil || kind != httpx.Network || err.Error() != "Nasdaq 请求失败" {
		t.Errorf("err = %v (%s)", err, kind)
	}
}
