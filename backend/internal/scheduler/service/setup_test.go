package service_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/boreasward/Bearing/backend/internal/scheduler/notify"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

func TestSetupFromConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "assistant.json")
	if err := os.WriteFile(path, []byte(`{"v3": {"briefs_dir": "`+dir+`/run/briefs"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{AssistantConfigPath: path, ResearchAddr: "127.0.0.1:1", PortfolioAddr: "127.0.0.1:2",
		AgentAddr: "127.0.0.1:3", MarketdataAddr: "127.0.0.1:4"}
	deps, err := service.Setup(cfg, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if deps.Base != filepath.Join(dir, "run") || deps.BriefsDir != filepath.Join(dir, "run", "briefs") ||
		deps.Services["research"] != "http://127.0.0.1:1" || deps.Services["portfolio"] != "http://127.0.0.1:2" ||
		deps.Services["agent"] != "http://127.0.0.1:3" || deps.Services["marketdata"] != "http://127.0.0.1:4" ||
		deps.Research == nil || deps.Portfolio == nil || deps.Agent == nil || deps.Notify == nil {
		t.Errorf("%+v", deps)
	}
}

// AC-40: with no proxy variable a push goes through the system's proxy, as requests sends it.
func TestSetupPushesThroughTheSystemProxy(t *testing.T) {
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasSuffix(strings.ToLower(name), "_proxy") {
			t.Setenv(name, "")
		}
	}
	var asked string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.String()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()
	before := httpx.System
	defer func() { httpx.System = before }()
	httpx.System = func() httpx.SystemSettings { return httpx.SystemSettings{HTTP: proxy.URL} }
	t.Setenv("IA_NOTIFY_SINK", "")
	dir := t.TempDir()
	path := filepath.Join(dir, "assistant.json")
	const webhook = "http://discord.invalid/api/webhooks/1/not-a-token"
	if err := os.WriteFile(path, []byte(`{"v3": {"briefs_dir": "`+dir+`/run/briefs"}, `+
		`"notify": {"webhooks": {"signals": "`+webhook+`"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	deps, err := service.Setup(config.Config{AssistantConfigPath: path}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if err := deps.Notify.Send(context.Background(), notify.Signals, map[string]any{"content": "x"}); err != nil {
		t.Fatal(err)
	}
	if asked != webhook {
		t.Errorf("the proxy was asked for %q", asked)
	}
}

// The environment hooks of the tests and the comparison exist only in a binary built for them.
func TestDefaultBuildIgnoresTheTestHooks(t *testing.T) {
	if service.TestHooks {
		t.Skip("built with -tags fakescript")
	}
	t.Setenv("IA_DAILY_NOW", "2026-11-05T03:30:00Z")
	t.Setenv("IA_NOTIFY_SINK", filepath.Join(t.TempDir(), "sink"))
	var log strings.Builder
	if _, ok, err := service.NowOverride(&log); ok || err != nil {
		t.Error(ok, err)
	}
	if _, ok := service.SinkOverride(&log); ok {
		t.Error("a sink in the default build")
	}
	if !strings.Contains(log.String(), "默认构建忽略 IA_DAILY_NOW") || !strings.Contains(log.String(), "默认构建忽略 IA_NOTIFY_SINK") {
		t.Errorf("%q", log.String())
	}
}

func TestTaggedBuildTakesTheHooks(t *testing.T) {
	if !service.TestHooks {
		t.Skip("needs -tags fakescript")
	}
	t.Setenv("IA_DAILY_NOW", "2026-11-05T11:30:00+08:00")
	t.Setenv("IA_NOTIFY_SINK", filepath.Join(t.TempDir(), "sink"))
	now, ok, err := service.NowOverride(io.Discard)
	if !ok || err != nil || now.UTC().Hour() != 3 {
		t.Error(now, ok, err)
	}
	if _, ok := service.SinkOverride(io.Discard); !ok {
		t.Error("no sink")
	}
	t.Setenv("IA_DAILY_NOW", "yesterday")
	if _, _, err := service.NowOverride(io.Discard); err == nil {
		t.Error("an unreadable moment is accepted")
	}
}
