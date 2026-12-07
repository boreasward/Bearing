package main

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"gorm.io/gorm"

	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

// served names the read endpoints this service answers; every exported snapshot of one of them is compared.
var served = []*regexp.Regexp{
	regexp.MustCompile(`^/api/account$`),
	regexp.MustCompile(`^/api/ledger$`),
	regexp.MustCompile(`^/api/plans$`),
	regexp.MustCompile(`^/api/plans/[^/]+$`),
	regexp.MustCompile(`^/api/retrospect$`),
	regexp.MustCompile(`^/api/today$`),
}

func clock() time.Time { return contracttest.SeedNow }

func assistant() (config.Assistant, error) { return config.DefaultAssistant(), nil }

// engine is the portfolio service with a real research service behind its client.
func engine(t *testing.T, conn *gorm.DB) http.Handler {
	t.Helper()
	other := httptest.NewServer(research.New(research.Deps{DB: conn, Now: clock, Assistant: assistant}))
	t.Cleanup(other.Close)
	return portfolio.New(portfolio.Deps{
		DB: conn, Now: clock, Assistant: assistant, Research: researchclient.New(other.URL, nil),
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

func TestHealthz(t *testing.T) {
	recorder := httptest.NewRecorder()
	engine(t, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/internal/healthz", nil))
	if recorder.Code != http.StatusOK || recorder.Body.String() != `{"status":"ok"}` {
		t.Fatalf("%d %s", recorder.Code, recorder.Body.String())
	}
}

func TestUnknownPathIsNotFound(t *testing.T) {
	recorder := httptest.NewRecorder()
	engine(t, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/nothing", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("%d %s", recorder.Code, recorder.Body.String())
	}
}
