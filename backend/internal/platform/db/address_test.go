package db_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/db/dbtest"
)

// R4-A5: a password is read as libpq reads it (the Python services connect with it), and written back with nothing in
// it that a dotenv file or a URL parser could take for something else.
func TestNormalize(t *testing.T) {
	for given, want := range map[string]string{
		`postgresql://u:it's@h:5432/db`:       `postgresql://u:it%27s@h:5432/db`,
		`postgresql://u:a$b#c@h/db?x=1`:       `postgresql://u:a%24b%23c@h/db?x=1`,
		`postgres://u:${HOME}@h/db`:           `postgres://u:%24%7BHOME%7D@h/db`,
		`postgresql://u:p%25q%20r s@h/db`:     `postgresql://u:p%25q%20r%20s@h/db`,
		`postgresql://u:a?b:c@h/db`:           `postgresql://u:a%3Fb%3Ac@h/db`,
		`postgresql://test@127.0.0.1:55433/x`: `postgresql://test@127.0.0.1:55433/x`,
		`postgresql://127.0.0.1/x`:            `postgresql://127.0.0.1/x`,
		`postgresql://u:50%@h/db`:             `postgresql://u:50%25@h/db`,
		`host=h password='a b'`:               `host=h password='a b'`,
		``:                                    ``,
	} {
		if got := db.Normalize(given); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", given, got, want)
		}
		if again := db.Normalize(db.Normalize(given)); again != want {
			t.Errorf("Normalize twice (%q) = %q", given, again)
		}
	}
}

// Open takes a password written raw, as the Python services do.
func TestOpenWithAwkwardPassword(t *testing.T) {
	address, _ := dbtest.SchemaURL(t)
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	for _, password := range []string{`it's`, `a$b`, `a#b`, `a?b`, `${X}`, `100%25`, `with space`} {
		typed := strings.Replace(address, "://"+parsed.User.Username()+"@",
			"://"+parsed.User.Username()+":"+password+"@", 1)
		conn, err := db.Open(typed)
		if err != nil {
			t.Errorf("%q: %v", password, err)
			continue
		}
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	}
}
