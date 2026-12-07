package main

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"
	"time"

	"gorm.io/gorm"

	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

// served names the read endpoints this service answers; every exported snapshot of one of them is compared.
var served = []*regexp.Regexp{
	regexp.MustCompile(`^/api/watchlist$`),
	regexp.MustCompile(`^/api/watchlist/[^/]+$`),
	regexp.MustCompile(`^/api/signals/stats$`),
	regexp.MustCompile(`^/api/market$`),
	regexp.MustCompile(`^/api/runs$`),
	regexp.MustCompile(`^/api/backtest$`),
	regexp.MustCompile(`^/api/backtest/reference$`),
	regexp.MustCompile(`^/api/backtest/history$`),
}

func clock() time.Time { return contracttest.SeedNow }

func assistant() (config.Assistant, error) { return config.DefaultAssistant(), nil }

// engine is the research service with a real portfolio service behind its client; the Python upstream must not be
// reached by the seeded data.
func engine(t *testing.T, conn *gorm.DB) http.Handler {
	t.Helper()
	other := httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn, Now: clock, Assistant: assistant}))
	t.Cleanup(other.Close)
	python := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the request was forwarded to Python: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(python.Close)
	upstream, err := url.Parse(python.URL)
	if err != nil {
		t.Fatal(err)
	}
	return research.New(research.Deps{
		DB: conn, Now: clock, Assistant: assistant, Portfolio: portfolioclient.New(other.URL, nil), PythonUpstream: upstream,
	})
}

func compare(t *testing.T, conn *gorm.DB, dir string) {
	t.Helper()
	handler := engine(t, conn)
	found := map[*regexp.Regexp]bool{}
	for _, snap := range contracttest.Snapshots(t, dir) {
		for _, path := range served {
			if !path.MatchString(snap.Request.Path) {
				continue
			}
			found[path] = true
			t.Run(snap.Name, func(t *testing.T) {
				recorder := httptest.NewRecorder()
				handler.ServeHTTP(recorder, httptest.NewRequest(snap.Request.Method, snap.Target(), nil))
				contracttest.AssertEquivalent(t, snap, recorder.Code, recorder.Body.Bytes())
			})
		}
	}
	for _, path := range served {
		if !found[path] {
			t.Errorf("no snapshot in %q for %s: nothing was compared", dir, path)
		}
	}
}

func TestSeededSnapshots(t *testing.T) { compare(t, contracttest.SeededDB(t), "") }

func TestEmptyDatabaseSnapshots(t *testing.T) { compare(t, contracttest.EmptyDB(t), "empty") }
