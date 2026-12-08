package service

import (
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/repository"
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
