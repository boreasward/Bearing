package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
)

// served names the read endpoints this service answers; every exported snapshot of one of them is compared.
var served = []*regexp.Regexp{
	regexp.MustCompile(`^/api/briefs$`),
	regexp.MustCompile(`^/api/briefs/[^/]+$`),
	regexp.MustCompile(`^/api/chats$`),
	regexp.MustCompile(`^/api/chats/[^/]+$`),
	regexp.MustCompile(`^/api/chats/[^/]+/calls$`),
	regexp.MustCompile(`^/api/settings$`),
	regexp.MustCompile(`^/api/settings/options$`),
}

func clock() time.Time { return contracttest.SeedNow }

func assistant() (config.Assistant, error) { return config.DefaultAssistant(), nil }

// piDir is the Pi directory of the export: one provider with one model in models.json.
func piDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	models := `{"providers": {"example": {"models": [{"id": "example-model"}]}}}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(models), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func engine(t *testing.T, conn *gorm.DB) http.Handler {
	t.Helper()
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", filepath.Join(t.TempDir(), "no-agy"))
	return agent.New(agent.Deps{DB: conn, Now: clock, Assistant: assistant, PiDir: piDir(t)})
}

func compare(t *testing.T, conn *gorm.DB, dir string, required []*regexp.Regexp) {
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
	for _, path := range required {
		if !found[path] {
			t.Errorf("no snapshot in %q for %s: nothing was compared", dir, path)
		}
	}
}

func TestAgentGETMatchesSnapshots(t *testing.T) { compare(t, contracttest.SeededDB(t), "", served) }

func TestAgentGETOnAnEmptyDatabase(t *testing.T) {
	empty := []*regexp.Regexp{served[0], served[1], served[2], served[3], served[5]}
	compare(t, contracttest.EmptyDB(t), "empty", empty)
}

func TestHealthz(t *testing.T) {
	recorder := httptest.NewRecorder()
	engine(t, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/internal/healthz", nil))
	var body struct {
		Status      string
		RuntimeBase string `json:"runtime_base"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil || recorder.Code != http.StatusOK ||
		body.Status != "ok" || !filepath.IsAbs(body.RuntimeBase) { // runtime_base: see TestHealthzRuntimeBase of the handler
		t.Fatalf("%d %s %v", recorder.Code, recorder.Body.String(), err)
	}
}

func TestUnknownPathIsNotFound(t *testing.T) {
	recorder := httptest.NewRecorder()
	engine(t, nil).ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/nothing", nil))
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("%d %s", recorder.Code, recorder.Body.String())
	}
}
