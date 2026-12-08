// Package dbtest gives each database test its own schema in the disposable cluster.
package dbtest

import (
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// URLEnv is the only database variable tests read; INVESTMENT_ASSISTANT_DATABASE_URL (the real database) never is.
const URLEnv = "INVESTMENT_ASSISTANT_TEST_DATABASE_URL"

const disposablePort = 55433

// Schema creates ia_test_<12 hex digits>, returns a connection whose search_path is that schema together with its
// name, and drops it when the test ends. The test is skipped when URLEnv is unset.
func Schema(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	scoped, schema := SchemaURL(t)
	conn, err := db.Open(scoped)
	if err != nil {
		t.Fatalf("open schema %s: %v", schema, err)
	}
	t.Cleanup(func() { closeDB(t, conn) })
	return conn, schema
}

// SchemaURL is Schema for code that opens its own connection: it returns a database URL scoped to the new schema.
func SchemaURL(t *testing.T) (string, string) {
	t.Helper()
	base := os.Getenv(URLEnv)
	if base == "" {
		t.Skip(URLEnv + " not set; database test needs the disposable cluster")
	}
	if err := requireDisposable(base); err != "" {
		t.Fatal(err)
	}
	random := make([]byte, 6)
	if _, err := rand.Read(random); err != nil {
		t.Fatal(err)
	}
	schema := "ia_test_" + hex.EncodeToString(random)
	// whatever the server is configured with, the tests' sessions are in UTC: the expected texts carry that offset
	parsed, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("timezone", "UTC")
	parsed.RawQuery = query.Encode()
	base = parsed.String()
	admin, err := db.Open(base)
	if err != nil {
		t.Fatalf("open the test database: %v", err)
	}
	if err := admin.Exec("CREATE SCHEMA " + pgx.Identifier{schema}.Sanitize()).Error; err != nil {
		t.Fatal(err)
	}
	// Registered before any connection into the schema, so it runs after they are closed.
	t.Cleanup(func() {
		if err := admin.Exec("DROP SCHEMA " + pgx.Identifier{schema}.Sanitize() + " CASCADE").Error; err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
		closeDB(t, admin)
	})
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return parsed.String(), schema
}

// requireDisposable returns why raw is not a database of the disposable cluster, or "" when it is.
func requireDisposable(raw string) string {
	refusal := URLEnv + " must be a postgres:// URL of the disposable cluster on localhost:55433"
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		return refusal
	}
	config, err := pgx.ParseConfig(raw)
	if err != nil {
		return refusal
	}
	local := func(host string, port uint16) bool {
		return (host == "127.0.0.1" || host == "localhost") && port == disposablePort
	}
	if !local(config.Host, config.Port) {
		return refusal
	}
	for _, fallback := range config.Fallbacks {
		if !local(fallback.Host, fallback.Port) {
			return refusal
		}
	}
	return ""
}

func closeDB(t *testing.T, conn *gorm.DB) {
	t.Helper()
	sqlDB, err := conn.DB()
	if err == nil {
		err = sqlDB.Close()
	}
	if err != nil {
		t.Errorf("close database: %v", err)
	}
}
