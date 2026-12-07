package research_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	client "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/research"
)

func TestSignalsTodayOfTheRealService(t *testing.T) {
	server := httptest.NewServer(research.New(research.Deps{
		DB:        contracttest.SeededDB(t),
		Now:       func() time.Time { return contracttest.SeedNow },
		Assistant: func() (config.Assistant, error) { return config.DefaultAssistant(), nil },
	}))
	defer server.Close()
	var session basis.Date
	if err := session.UnmarshalJSON([]byte(`"2026-11-04"`)); err != nil {
		t.Fatal(err)
	}
	got, err := client.New(server.URL, nil).SignalsToday(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	var today struct {
		Signals json.RawMessage `json:"signals"`
	}
	if err := json.Unmarshal(contracttest.Snapshot(t, "GET_today.json").Body, &today); err != nil {
		t.Fatal(err)
	}
	if err := contracttest.Equivalent(today.Signals, got); err != nil {
		t.Fatal(err)
	}
}

func TestFailuresAreErrors(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failing.Close()
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	for _, url := range []string{failing.URL, closed.URL} {
		if _, err := client.New(url, nil).SignalsToday(context.Background(), basis.Date{}); err == nil {
			t.Errorf("%s: no error", url)
		}
	}
}
