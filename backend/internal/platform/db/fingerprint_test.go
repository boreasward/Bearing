package db_test

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

func TestFingerprintSameDatabase(t *testing.T) {
	base := os.Getenv("INVESTMENT_ASSISTANT_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("INVESTMENT_ASSISTANT_TEST_DATABASE_URL not set")
	}
	address, err := url.Parse(base)
	if err != nil || address.Hostname() != "127.0.0.1" || !strings.HasPrefix(strings.TrimPrefix(address.Path, "/"), "workbench_test_") {
		t.Skip("needs the disposable cluster on 127.0.0.1")
	}
	open := func(change func(*url.URL)) *gorm.DB {
		other := *address
		change(&other)
		conn, err := db.Open(other.String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if pool, err := conn.DB(); err == nil {
				_ = pool.Close()
			}
		})
		return conn
	}
	of := func(conn *gorm.DB) string {
		t.Helper()
		got, err := db.Fingerprint(conn)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	first := open(func(*url.URL) {})
	want := of(first)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(want) {
		t.Fatalf("%q", want)
	}
	// another name of the same server, and another session time zone, are the same database
	if got := of(open(func(u *url.URL) { u.Host = "localhost:" + u.Port() })); got != want {
		t.Errorf("localhost: %s, want %s", got, want)
	}
	if got := of(open(func(u *url.URL) { u.RawQuery = "timezone=Asia/Shanghai" })); got != want {
		t.Errorf("time zone: %s, want %s", got, want)
	}
	other := "p5_fingerprint_" + strings.TrimPrefix(address.Path, "/workbench_test_")
	if err := first.Exec("CREATE DATABASE " + other).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { // registered before the connection into it, so it runs after that is closed
		if err := first.Exec("DROP DATABASE " + other + " WITH (FORCE)").Error; err != nil {
			t.Error(err)
		}
	})
	if got := of(open(func(u *url.URL) { u.Path = "/" + other })); got == want {
		t.Error("two databases have one fingerprint")
	}
}
