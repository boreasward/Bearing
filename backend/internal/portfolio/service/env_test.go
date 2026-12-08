package service_test

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/portfolio/service"
)

// A configuration file Python refuses is a 400 with its message; one it cannot read at all is a 500.
func TestConfigurationErrorsKeepPythonsStatus(t *testing.T) {
	clock := func(content string) service.Clock {
		path := filepath.Join(t.TempDir(), "c.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return service.Clock{Now: time.Now, Assistant: func() (config.Assistant, error) { return config.LoadAssistant(path) }}
	}
	var refused *pyapi.Error
	_, err := clock("{").NewEnv(basis.Date{})
	if !errors.As(err, &refused) || refused.Status != http.StatusBadRequest ||
		refused.Code != "Expecting property name enclosed in double quotes" || refused.Detail != "line 1 column 2 (char 1)" {
		t.Errorf("syntax error: %#v", err)
	}
	refused = nil
	if _, err := clock("null").NewEnv(basis.Date{}); err == nil || errors.As(err, &refused) {
		t.Errorf("null: %#v, want a plain error (500)", err)
	}
}
