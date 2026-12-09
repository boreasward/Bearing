package main

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

func TestOnlyThrowawayDatabasesAreAccepted(t *testing.T) {
	for _, accepted := range []string{
		"postgresql://test@127.0.0.1:55433/workbench_test_p3",
		"postgres://test@localhost:55433/p3_shadow_go",
		"postgresql://test@127.0.0.1:55433/p3_cmp_py?sslmode=disable",
		"postgresql://test@127.0.0.1:55433/workbench_test_p6", // this phase's shared database
		"postgresql://test@127.0.0.1:55433/p6_shadow_x",
	} {
		if _, err := openDisposableServer(accepted); err != nil {
			t.Errorf("%s: %v", accepted, err)
		}
	}
	for _, refused := range []string{
		"",
		"host=127.0.0.1 port=55433 dbname=p3_x",
		"postgresql://test@127.0.0.1:5432/p3_x",
		"postgresql://test@127.0.0.1/p3_x",
		"postgresql://test@db.example.com:55433/p3_x",
		"postgresql://test@127.0.0.1:55433,db.example.com:5432/p3_x",
		"postgresql://test@127.0.0.1:55433/investment_assistant",
		"postgresql://test@127.0.0.1:55433/workbench_test",
		"postgresql://test@127.0.0.1:55433/investment_assistant_p6",
		"postgresql://test@127.0.0.1:55433/p3_X",
		"postgresql://test@127.0.0.1:55433/p3_x/other",
		"postgresql://test@127.0.0.1:55433/p3_x?host=db.example.com",
		"postgresql://test@127.0.0.1:55433/p3_x?dbname=investment_assistant",
		"mysql://test@127.0.0.1:55433/p3_x",
	} {
		if _, err := openDisposableServer(refused); err == nil {
			t.Errorf("%q accepted", refused)
		}
	}
}

func TestChildEnvironmentDropsDatabaseSettings(t *testing.T) {
	t.Setenv("PGHOST", "db.example.com")
	t.Setenv("PGDATABASE", "real")
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://real@db.example.com/real")
	t.Setenv("INVESTMENT_ASSISTANT_RUNTIME_BASE", "/srv/real")
	t.Setenv("IA_KEPT", "yes")
	env := childEnv(map[string]string{"INVESTMENT_ASSISTANT_DATABASE_URL": "postgresql://test@127.0.0.1:55433/p3_x"})
	for _, entry := range env {
		if strings.HasPrefix(entry, "PG") || strings.Contains(entry, "real") {
			t.Errorf("leaked %s", entry)
		}
	}
	for _, want := range []string{"IA_KEPT=yes",
		"INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p3_x"} {
		if !slices.Contains(env, want) {
			t.Errorf("missing %s", want)
		}
	}
}

// The databases a command creates carry the phase number of the one it was given, so runs of different phases on the
// shared server neither collide nor reach into each other.
func TestOwnDatabasesFollowThePhaseOfTheServerDatabase(t *testing.T) {
	for database, want := range map[string]string{
		"workbench_test_p3": "p3_cmp_py", "workbench_test_p4": "p4_cmp_py", "workbench_test_p12": "p12_cmp_py",
		"p4_dev": "p4_cmp_py",
	} {
		server, err := openDisposableServer("postgresql://test@127.0.0.1:55433/" + database)
		if err != nil {
			t.Errorf("%s: %v", database, err)
			continue
		}
		if got := server.Own("cmp_py"); got != want {
			t.Errorf("%s: own database %s, want %s", database, got, want)
		}
		if _, _, err := server.Create(context.Background(), "p999_other_phase"); err == nil {
			t.Errorf("%s: created a database of another phase", database)
		}
	}
	for _, database := range []string{"workbench_test", "workbench_test_p", "workbench_test_p4x", "investment_assistant", "p_x"} {
		if _, err := openDisposableServer("postgresql://test@127.0.0.1:55433/" + database); err == nil {
			t.Errorf("%s: accepted", database)
		}
	}
}

// testServer is the disposable server of the test database.
func testServer(t *testing.T) disposableServer {
	t.Helper()
	url := os.Getenv("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("INVESTMENT_ASSISTANT_TEST_DATABASE_URL not set")
	}
	server, err := openDisposableServer(url)
	if err != nil {
		t.Skip("the test database is not on the shared disposable server: " + err.Error())
	}
	return server
}

func databaseExists(t *testing.T, server disposableServer, name string) bool {
	t.Helper()
	conn, err := db.Open(server.admin)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(conn)
	var count int
	if err := conn.Raw("SELECT count(*) FROM pg_database WHERE datname = ?", name).Scan(&count).Error; err != nil {
		t.Fatal(err)
	}
	return count == 1
}

func TestCreateAndDropOnlyOwnDatabases(t *testing.T) {
	server := testServer(t)
	ctx := context.Background()
	name := server.Own("guard_test")
	url, drop, err := server.Create(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(url, "/"+name) || !databaseExists(t, server, name) {
		t.Fatalf("not created: %s", url)
	}
	// one that is already there is neither reused nor ever dropped by this run
	if _, _, err := server.Create(ctx, name); err == nil || !strings.Contains(err.Error(), name) {
		t.Errorf("second create: %v", err)
	}
	// dropped even while something is still connected to it
	conn, err := db.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	defer closeConn(conn)
	if err := drop(); err != nil || databaseExists(t, server, name) {
		t.Fatalf("drop: %v", err)
	}
	for _, refused := range []string{"workbench_test_p3", "postgres", server.Own("a;drop"), server.Own(`"x`), server.Own("")} {
		if _, _, err := server.Create(ctx, refused); err == nil {
			t.Errorf("created %q", refused)
		}
	}
}

// A database that could not be dropped is an error of the command, on top of whatever else went wrong.
func TestAFailedDropIsReported(t *testing.T) {
	var failure error
	dropOwn(&failure, "p3_x", func() error { return nil })
	if failure != nil {
		t.Fatalf("%v", failure)
	}
	first := errors.New("采集失败")
	failure = first
	dropOwn(&failure, "p3_x", func() error { return errors.New("busy") })
	if !errors.Is(failure, first) || !strings.Contains(failure.Error(), "p3_x") || !strings.Contains(failure.Error(), "busy") {
		t.Errorf("%v", failure)
	}
}
