package repository

import "gorm.io/gorm"

// Settings is the runtime settings store; an empty store is an empty map.
func Settings(tx *gorm.DB) (map[string]string, error) {
	rows, err := all[struct{ Key, Value string }](tx, "SELECT key, value FROM v3_settings ORDER BY key")
	if err != nil {
		return nil, err
	}
	stored := map[string]string{}
	for _, row := range rows {
		stored[row.Key] = row.Value
	}
	return stored, nil
}

// SetSetting stores one key.
func SetSetting(tx *gorm.DB, key, value string) error {
	return tx.Exec("INSERT INTO v3_settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE "+
		"SET value = EXCLUDED.value, updated_at = clock_timestamp()", key, value).Error
}
