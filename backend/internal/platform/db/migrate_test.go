package db_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func migrationNames(t *testing.T, dir string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(paths))
	for i, path := range paths {
		names[i] = filepath.Base(path)
	}
	sort.Strings(names)
	return names
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func ledger(t *testing.T, g *gorm.DB) []string {
	t.Helper()
	names := []string{}
	if err := g.Raw("SELECT filename FROM schema_migrations ORDER BY filename").Scan(&names).Error; err != nil {
		t.Fatal(err)
	}
	return names
}

func tableExists(t *testing.T, g *gorm.DB, name string) bool {
	t.Helper()
	var exists bool
	if err := g.Raw("SELECT to_regclass(?) IS NOT NULL", name).Scan(&exists).Error; err != nil {
		t.Fatal(err)
	}
	return exists
}

func TestMigrateAppliesAllInOrder(t *testing.T) {
	g, _ := dbtest.Schema(t)
	dir := filepath.Join(repoRoot(t), "backend", "migrations")

	applied, err := db.Migrate(g, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	want := migrationNames(t, dir)
	if len(applied) != 41 || !slices.Equal(applied, want) {
		t.Fatalf("applied %d files: %v", len(applied), applied)
	}
	if got := ledger(t, g); len(got) != 41 || !slices.Equal(got, want) {
		t.Fatalf("ledger has %d rows: %v", len(got), got)
	}
	again, err := db.Migrate(g, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if again == nil || len(again) != 0 {
		t.Fatalf("second run applied %#v, want an empty slice", again)
	}
}

type tableShape struct {
	Columns     [][]any    `json:"columns"`
	Constraints [][]string `json:"constraints"`
	Indexes     [][]string `json:"indexes"`
}

// snapshot builds the shape scripts/contracts/export_schema.py writes, with the same three queries.
func snapshot(t *testing.T, g *gorm.DB, schema string) map[string]*tableShape {
	t.Helper()
	sqlDB, err := g.DB()
	if err != nil {
		t.Fatal(err)
	}
	generic := func(text string) string { return strings.ReplaceAll(text, schema, "{schema}") }
	tables := map[string]*tableShape{}
	each := func(query string, columns int, visit func(row []any)) {
		rows, err := sqlDB.Query(query, schema)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			row := make([]any, columns)
			targets := make([]any, columns)
			for i := range row {
				targets[i] = &row[i]
			}
			if err := rows.Scan(targets...); err != nil {
				t.Fatal(err)
			}
			visit(row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	text := func(value any) string { return generic(value.(string)) }
	each(`SELECT c.relname FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1 AND c.relkind IN ('r', 'p')`, 1, func(row []any) {
		tables[row[0].(string)] = &tableShape{Columns: [][]any{}, Constraints: [][]string{}, Indexes: [][]string{}}
	})
	each(`SELECT c.relname, a.attname, format_type(a.atttypid, a.atttypmod), NOT a.attnotnull,
		       pg_get_expr(d.adbin, d.adrelid)
		FROM pg_attribute a
		JOIN pg_class c ON c.oid = a.attrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		WHERE n.nspname = $1 AND c.relkind IN ('r', 'p') AND a.attnum > 0 AND NOT a.attisdropped
		ORDER BY c.relname, a.attnum`, 5, func(row []any) {
		var def any
		if row[4] != nil {
			def = text(row[4])
		}
		table := tables[row[0].(string)]
		table.Columns = append(table.Columns, []any{row[1].(string), text(row[2]), row[3].(bool), def})
	})
	each(`SELECT c.relname, k.conname, k.contype::text, pg_get_constraintdef(k.oid)
		FROM pg_constraint k
		JOIN pg_class c ON c.oid = k.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1`, 4, func(row []any) {
		table := tables[row[0].(string)]
		table.Constraints = append(table.Constraints, []string{row[1].(string), row[2].(string), text(row[3])})
	})
	each("SELECT tablename, indexname, indexdef FROM pg_indexes WHERE schemaname = $1", 3, func(row []any) {
		table := tables[row[0].(string)]
		table.Indexes = append(table.Indexes, []string{row[1].(string), text(row[2])})
	})
	byName := func(rows [][]string) {
		sort.Slice(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })
	}
	for _, table := range tables {
		byName(table.Constraints)
		byName(table.Indexes)
	}
	return tables
}

func TestMigrateMatchesPythonSchema(t *testing.T) {
	g, schema := dbtest.Schema(t)
	root := repoRoot(t)
	if _, err := db.Migrate(g, filepath.Join(root, "backend", "migrations"), false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "backend", "testdata", "schema", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want struct {
		Tables map[string]*tableShape `json:"tables"`
	}
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	got := snapshot(t, g, schema)
	names := map[string]bool{}
	for name := range got {
		names[name] = true
	}
	for name := range want.Tables {
		names[name] = true
	}
	sorted := make([]string, 0, len(names))
	for name := range names {
		sorted = append(sorted, name)
	}
	sort.Strings(sorted)
	if len(want.Tables) == 0 {
		t.Fatal("schema.json lists no tables")
	}
	for _, name := range sorted {
		if !reflect.DeepEqual(got[name], want.Tables[name]) {
			gotJSON, _ := json.Marshal(got[name])
			wantJSON, _ := json.Marshal(want.Tables[name])
			t.Fatalf("first differing table %s\n  go:     %s\n  python: %s", name, gotJSON, wantJSON)
		}
	}
}

func TestMigrateStopsAtBrokenFile(t *testing.T) {
	g, _ := dbtest.Schema(t)
	dir := t.TempDir()
	write(t, dir, "001_ok.sql", "CREATE TABLE first_thing (id int);")
	write(t, dir, "002_bad.sql", "CREATE TABLE half_thing (id int);\nSELECT * FROM nope;")
	write(t, dir, "003_ok.sql", "CREATE TABLE third_thing (id int);")

	applied, err := db.Migrate(g, dir, false)
	if err == nil || !strings.Contains(err.Error(), "002_bad.sql") {
		t.Fatalf("err = %v, want one naming 002_bad.sql", err)
	}
	if !slices.Equal(applied, []string{"001_ok.sql"}) {
		t.Fatalf("applied = %v", applied)
	}
	if got := ledger(t, g); !slices.Equal(got, []string{"001_ok.sql"}) {
		t.Fatalf("ledger = %v", got)
	}
	if !tableExists(t, g, "first_thing") || tableExists(t, g, "half_thing") || tableExists(t, g, "third_thing") {
		t.Fatal("the broken file must leave nothing behind and later files must not run")
	}

	write(t, dir, "002_bad.sql", "CREATE TABLE half_thing (id int);")
	resumed, err := db.Migrate(g, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(resumed, []string{"002_bad.sql", "003_ok.sql"}) {
		t.Fatalf("resumed = %v", resumed)
	}
}

func TestMigrateRefusesDropV2WithRows(t *testing.T) {
	g, _ := dbtest.Schema(t)
	dir := t.TempDir()
	write(t, dir, "001_make.sql", "CREATE TABLE v2_thing(id int); INSERT INTO v2_thing VALUES (1);"+
		" CREATE TABLE v2_empty(id int);")
	if _, err := db.Migrate(g, dir, false); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "002_before.sql", "CREATE TABLE before_drop(id int);")
	write(t, dir, "033_drop_v2_tables.sql", "-- DROP TABLE IF EXISTS commented_out;\n"+
		"BEGIN;\nDROP TABLE IF EXISTS v2_thing;\ndrop table if exists v2_empty;\n"+
		"DROP TABLE IF EXISTS never_created;\nCOMMIT;\n")

	applied, err := db.Migrate(g, dir, false)
	if !errors.Is(err, db.ErrDropV2NotConfirmed) {
		t.Fatalf("err = %v, want ErrDropV2NotConfirmed", err)
	}
	want := "迁移 033_drop_v2_tables.sql 会删除 v2 的业务表，删除不可恢复；这些表当前有数据：v2_thing。" +
		"没有执行任何迁移。请先按 docs/operations/migrations-and-backup.md 做 pg_dump 备份，" +
		"确认后设置 INVESTMENT_ASSISTANT_ALLOW_DROP_V2_TABLES=1 重新执行。"
	if err.Error() != want {
		t.Fatalf("message differs from Python's DropV2NotConfirmed:\n got %s\nwant %s", err, want)
	}
	if len(applied) != 0 || tableExists(t, g, "before_drop") {
		t.Fatalf("a refused run must execute no file at all, applied %v", applied)
	}
	if got := ledger(t, g); !slices.Equal(got, []string{"001_make.sql"}) {
		t.Fatalf("ledger = %v", got)
	}

	applied, err = db.Migrate(g, dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(applied, []string{"002_before.sql", "033_drop_v2_tables.sql"}) || tableExists(t, g, "v2_thing") {
		t.Fatalf("confirmed run applied %v", applied)
	}
}

func TestDropV2MessageShortensLongTableLists(t *testing.T) {
	g, _ := dbtest.Schema(t)
	dir := t.TempDir()
	var make, drop strings.Builder
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		make.WriteString("CREATE TABLE old_" + name + "(id int); INSERT INTO old_" + name + " VALUES (1);\n")
		drop.WriteString("DROP TABLE IF EXISTS old_" + name + ";\n")
	}
	write(t, dir, "001_make.sql", make.String())
	if _, err := db.Migrate(g, dir, false); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "033_drop_v2_tables.sql", drop.String())
	_, err := db.Migrate(g, dir, false)
	want := "：old_a、old_b、old_c、old_d、old_e、old_f、old_g、old_h、old_i、old_j 等共 12 张。"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v", err)
	}
}
