package marketdata

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestFoundationClient(t *testing.T) {
	req := FoundationRequest{Families: []string{"md_securities"}, Targets: []string{"US:stock:AAPL"}, Markets: []string{"US"}, IncludeCoreIndices: true, VerifyBackup: true, Start: "2025-01-02", End: "2025-01-03", Session: "2025-01-03", RunID: "test", Trigger: "manual_family", Now: time.Date(2025, 1, 3, 21, 0, 0, 0, time.UTC)}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/foundation/collect" || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		for _, key := range []string{"families", "targets", "markets", "include_core_indices", "verify_backup", "start", "end", "session", "run_id", "trigger", "now"} {
			if _, ok := body[key]; !ok {
				t.Errorf("missing %s in %v", key, body)
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(ErrorBody{Kind: KindDatabaseUnavailable, Message: "database offline"})
	}))
	defer s.Close()
	client := NewFoundation(s.URL+"/", s.Client())
	_, err := client.CollectFoundation(context.Background(), req)
	var answer *Error
	if !errors.Is(err, ErrUnavailable) || !errors.As(err, &answer) || answer.Status != 503 {
		t.Fatalf("expected unavailable, got %v", err)
	}
	s.Close()
	if _, err := client.CollectFoundation(context.Background(), req); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("expected unreachable, got %v", err)
	}
}
