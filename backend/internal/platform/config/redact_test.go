package config_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
)

// Python's .env is part of the process environment, so sanitize_reason sees the key. Here it is only in the loaded
// credentials: loading them is what makes every later reason scrub it.
func TestRedactUsesConfiguredFREDKey(t *testing.T) {
	t.Setenv("FRED_API_KEY", "")
	if err := os.Unsetenv("FRED_API_KEY"); err != nil {
		t.Fatal(err)
	}
	env := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(env, []byte("FRED_API_KEY=only/in+dotenv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	credentials, err := config.LoadCredentials(env)
	if err != nil || credentials.FREDAPIKey != "only/in+dotenv" {
		t.Fatalf("%+v %v", credentials, err)
	}
	text := "GET https://api.example/x?api_key=only%2Fin%2Bdotenv failed for only/in+dotenv"
	if got := httpx.SanitizeReason(text); strings.Contains(got, "dotenv") {
		t.Errorf("reason: %q", got)
	}
	// the stored message of a failed fetch
	_, err = httpx.Fetch(context.Background(), "x", func() (int, error) {
		return 0, httpx.NewError("refused key only/in+dotenv", httpx.Other)
	}, httpx.Once(), nil)
	if err == nil || strings.Contains(err.Error(), "dotenv") {
		t.Errorf("error: %v", err)
	}
}
