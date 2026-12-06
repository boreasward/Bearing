package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

// This file mirrors investment_assistant/db.py (apply_pending_migrations) and investment_assistant/migrate.py: the two
// runners share the schema_migrations ledger while both systems use the same database.

const (
	dropV2Migration = "033_drop_v2_tables.sql"
	allowDropV2Env  = "INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES"
	ledgerDDL       = `
            CREATE TABLE IF NOT EXISTS schema_migrations (
              filename TEXT PRIMARY KEY,
              applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
            )
            `
)

var dropTable = regexp.MustCompile(`(?im)^\s*DROP\s+TABLE\s+IF\s+EXISTS\s+(\w+)\s*;`)

// ErrDropV2NotConfirmed: migration 033 is pending, would delete tables that hold rows, and was not confirmed.
var ErrDropV2NotConfirmed = errors.New("drop v2 tables not confirmed")

type dropV2Error struct{ tables []string }

// Error is the message of Python's DropV2NotConfirmed, word for word.
func (e *dropV2Error) Error() string {
	shown := strings.Join(e.tables[:min(len(e.tables), 10)], "、")
	if len(e.tables) > 10 {
		shown += fmt.Sprintf(" 等共 %d 张", len(e.tables))
	}
	return fmt.Sprintf("迁移 %s 会删除 v2 的业务表，删除不可恢复；这些表当前有数据：%s。"+
		"没有执行任何迁移。请先按 docs/operations/migrations-and-backup.md 做 pg_dump 备份，"+
		"确认后设置 %s=1 重新执行。", dropV2Migration, shown, allowDropV2Env)
}

func (e *dropV2Error) Unwrap() error { return ErrDropV2NotConfirmed }

// Migrate applies every *.sql file in dir that schema_migrations does not record, in name order, and returns the names
// applied by this call (never nil). Each file and its ledger row are one transaction; the first failure stops the run.
// When 033 is pending, would delete rows and allowDropV2 is false, no file is executed at all.
func Migrate(g *gorm.DB, dir string, allowDropV2 bool) ([]string, error) {
	applied := []string{}
	files, err := sqlFiles(dir)
	if err != nil {
		return applied, err
	}
	// The files run on database/sql without arguments, which pgx sends as one simple-protocol message: several
	// statements at once, and no ? or @ of a file is taken for a placeholder.
	conn, err := g.DB()
	if err != nil {
		return applied, err
	}
	ctx := context.Background()
	done, err := recorded(ctx, conn)
	if err != nil {
		return applied, err
	}
	if !allowDropV2 && slices.Contains(files, dropV2Migration) && !done[dropV2Migration] {
		if err := refuseUnconfirmedDrop(ctx, conn, filepath.Join(dir, dropV2Migration)); err != nil {
			return applied, err
		}
	}
	for _, name := range files {
		if done[name] {
			continue
		}
		if err := apply(ctx, conn, filepath.Join(dir, name), name); err != nil {
			return applied, fmt.Errorf("%s: %w", name, err)
		}
		applied = append(applied, name)
	}
	return applied, nil
}

func sqlFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		return nil, fmt.Errorf("read migrations directory: %w", err)
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			names = append(names, entry.Name())
		}
	}
	return names, nil
}

func recorded(ctx context.Context, conn *sql.DB) (map[string]bool, error) {
	if _, err := conn.ExecContext(ctx, ledgerDDL); err != nil {
		return nil, fmt.Errorf("create schema_migrations: %w", err)
	}
	rows, err := conn.QueryContext(ctx, "SELECT filename FROM schema_migrations")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	done := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		done[name] = true
	}
	return done, rows.Err()
}

func apply(ctx context.Context, conn *sql.DB, path, name string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful commit
	if _, err := tx.ExecContext(ctx, string(content)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO schema_migrations (filename) VALUES ($1) ON CONFLICT DO NOTHING", name); err != nil {
		return err
	}
	return tx.Commit()
}

func tablesDroppedBy(path string) ([]string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var code []string
	for _, line := range strings.Split(string(content), "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			code = append(code, line)
		}
	}
	var tables []string
	for _, match := range dropTable.FindAllStringSubmatch(strings.Join(code, "\n"), -1) {
		tables = append(tables, match[1])
	}
	return tables, nil
}

func refuseUnconfirmedDrop(ctx context.Context, conn *sql.DB, path string) error {
	tables, err := tablesDroppedBy(path)
	if err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // the guard only reads
	var populated []string
	for _, table := range tables {
		var exists, hasRows bool
		if err := tx.QueryRowContext(ctx, "SELECT to_regclass($1) IS NOT NULL", table).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		query := "SELECT EXISTS (SELECT 1 FROM " + pgx.Identifier{table}.Sanitize() + ")"
		if err := tx.QueryRowContext(ctx, query).Scan(&hasRows); err != nil {
			return err
		}
		if hasRows {
			populated = append(populated, table)
		}
	}
	if len(populated) > 0 {
		return &dropV2Error{tables: populated}
	}
	return nil
}
