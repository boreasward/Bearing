package repository

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/scheduler/model"
)

// CurrentSpec is the runtime, provider and model of the settings page, nil unless all three are set
// (runtime/settings.current). The table is the agent's; it is read here because the job has to know whether there is a
// model even when the agent cannot be asked.
func CurrentSpec(tx *gorm.DB) (*model.Spec, error) {
	var rows []model.Setting
	if err := tx.Raw("SELECT key, value FROM v3_settings").Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("v3_settings: %w", err)
	}
	stored := map[string]string{}
	for _, row := range rows {
		stored[row.Key] = row.Value
	}
	spec := model.Spec{Runtime: stored["runtime"], Provider: stored["provider"], Model: stored["model"]}
	if spec.Runtime == "" || spec.Provider == "" || spec.Model == "" {
		return nil, nil
	}
	return &spec, nil
}
