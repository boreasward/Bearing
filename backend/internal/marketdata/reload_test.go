package marketdata

import (
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// The Python job is a new process each time: the configuration and the credentials of one collection are those on disk
// when it starts. A relative filings directory is relative to the working directory, as Python's Path is.
func TestCollectReloadsConfigEachRun(t *testing.T) {
	assistant, credentials := config.DefaultAssistant(), config.Credentials{FREDAPIKey: "first"}
	assistant.FilingsDir, assistant.SECMonitorStateDir = "relative/filings", "/var/lib/state"
	service, closeSources, err := NewService(config.Config{}, func() (config.Assistant, config.Credentials, error) {
		return assistant, credentials, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer closeSources()
	read := func() (int, string, string) {
		settings, err := service.ReadSettings()
		if err != nil {
			t.Fatal(err)
		}
		sources, err := service.Datasources()
		if err != nil {
			t.Fatal(err)
		}
		return settings.CollectWorkers, sources.FRED.APIKey, sources.Texts.Dir
	}
	if workers, key, dir := read(); workers != 6 || key != "first" || dir != "relative/filings" {
		t.Errorf("first run: %d %q %q", workers, key, dir)
	}
	assistant.V3.CollectWorkers, credentials.FREDAPIKey, assistant.FilingsDir = 2, "second", "/srv/filings"
	if workers, key, dir := read(); workers != 2 || key != "second" || dir != "/srv/filings" {
		t.Errorf("second run: %d %q %q", workers, key, dir)
	}
}
