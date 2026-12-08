package service

import (
	"context"
	"strings"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// StoredSettings is GET /api/settings: each of the three keys, null when it is not stored.
type StoredSettings struct {
	Runtime  *string `json:"runtime"`
	Provider *string `json:"provider"`
	Model    *string `json:"model"`
}

// Settings reads the stored runtime settings.
func Settings(tx *gorm.DB) (StoredSettings, error) {
	stored, err := repository.Settings(tx)
	if err != nil {
		return StoredSettings{}, err
	}
	value := func(key string) *string {
		if text, found := stored[key]; found {
			return &text
		}
		return nil
	}
	return StoredSettings{Runtime: value("runtime"), Provider: value("provider"), Model: value("model")}, nil
}

// SaveSettings checks the three values and stores them; chats of another runtime become read only (v3 设计 §15.3).
func SaveSettings(ctx context.Context, tx *gorm.DB, spec runtime.Spec, piDir string) error {
	if problems := runtime.Check(ctx, spec, piDir); len(problems) > 0 {
		return pyapi.Sentence(strings.Join(problems, "\n"))
	}
	for _, entry := range [][2]string{{"runtime", spec.Runtime}, {"provider", spec.Provider}, {"model", spec.Model}} {
		if err := repository.SetSetting(tx, entry[0], entry[1]); err != nil {
			return err
		}
	}
	return repository.FreezeOtherRuntimes(tx, spec.Runtime)
}
