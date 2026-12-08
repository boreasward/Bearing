package view_test

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/research/view"
)

// A configuration file Python refuses is a 400 with its message; one it cannot read at all is a 500.
func TestConfigurationErrorsKeepPythonsStatus(t *testing.T) {
	clock := func(content string) view.Clock {
		path := filepath.Join(t.TempDir(), "c.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return view.Clock{Now: time.Now, Assistant: func() (config.Assistant, error) { return config.LoadAssistant(path) }}
	}
	var refused *pyapi.Error
	_, err := clock("{").Config()
	if !errors.As(err, &refused) || refused.Status != http.StatusBadRequest ||
		refused.Code != "Expecting property name enclosed in double quotes" || refused.Detail != "line 1 column 2 (char 1)" {
		t.Errorf("syntax error: %#v", err)
	}
	refused = nil
	if _, err := clock("null").Config(); err == nil || errors.As(err, &refused) {
		t.Errorf("null: %#v, want a plain error (500)", err)
	}
}
