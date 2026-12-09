package main

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/spf13/cobra"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

func newMigrateCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "执行 backend/migrations/ 下尚未记账的迁移（schema_migrations 的记法不变）",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			cfg, err := config.Load("")
			if err != nil {
				return err
			}
			return runMigrate(cfg, command.OutOrStdout())
		},
	}
}

func runMigrate(cfg config.Config, out io.Writer) error {
	if cfg.DatabaseURL == "" {
		return errors.New("INVESTMENT_ASSISTANT_DATABASE_URL is required to run migrations")
	}
	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	sqlDB, err := conn.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	applied, err := db.Migrate(conn, cfg.MigrationsDir, cfg.AllowDropV2)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(struct {
		Applied []string `json:"applied"`
		Count   int      `json:"count"`
	}{applied, len(applied)})
}
