package agent

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/clients"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
)

func TestBriefRun(t *testing.T) {
	var asked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = r.Method + " " + r.URL.Path + " " + string(body)
		_, _ = w.Write([]byte(`{"attempts": 2, "complete": true, "usage": {"input": 1, "output": 2, "total": 3},
			"elapsed_seconds": 1.5, "error": null, "agenda": {"complete": true}}`))
	}))
	defer server.Close()
	session := basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC))
	got, err := New(server.URL, nil).BriefRun(context.Background(), BriefRunRequest{Session: session})
	if err != nil {
		t.Fatal(err)
	}
	if asked != `POST /internal/brief/run {"session":"2026-11-04"}` {
		t.Errorf("asked %s", asked)
	}
	if got.Attempts != 2 || !got.Complete || got.Usage["total"] != 3 || got.ElapsedSeconds != 1.5 || got.Error != nil ||
		string(got.Agenda) != `{"complete": true}` {
		t.Errorf("%+v", got)
	}
}

func TestBriefRunRefused(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"error": "chat_running"}`))
	}))
	defer server.Close()
	_, err := New(server.URL, nil).BriefRun(context.Background(), BriefRunRequest{Session: basis.DateOf(time.Now())})
	var status *clients.StatusError
	if !errors.As(err, &status) || status.Status != http.StatusConflict || !status.Refused() {
		t.Fatalf("err = %v", err)
	}
}

// The daily job also sends its lease, a runtime of its own and a budget.
func TestBriefRunSendsLeaseSpecAndBudget(t *testing.T) {
	var asked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		asked = string(body)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()
	budget := 90
	if _, err := New(server.URL, nil).BriefRun(context.Background(), BriefRunRequest{
		Session: basis.DateOf(time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)), Lease: "abc",
		Spec: &Spec{Runtime: "fake", Provider: "p", Model: "m"}, BudgetSeconds: &budget,
	}); err != nil {
		t.Fatal(err)
	}
	const want = `{"session":"2026-11-04","lease":"abc","spec":{"runtime":"fake","provider":"p","model":"m"},"budget_seconds":90}`
	if asked != want {
		t.Errorf("asked %s", asked)
	}
}
