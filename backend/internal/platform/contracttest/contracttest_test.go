package contracttest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"
)

func mustFail(t *testing.T, name string, want, got string, mention string) {
	t.Helper()
	err := Equivalent([]byte(want), []byte(got))
	if err == nil {
		t.Fatalf("%s: want %s and got %s compared equal", name, want, got)
	}
	if !strings.Contains(err.Error(), mention) {
		t.Fatalf("%s: the difference %q does not mention %q", name, err, mention)
	}
}

// AC-22: an extra key, a missing key and a value of another type each make the comparison fail.
func TestEquivalentFailsOnExtraMissingAndMistypedValues(t *testing.T) {
	want := `{"price":"98.000000","qty":5,"tags":["a","b"],"nested":{"x":null,"ok":true}}`
	if err := Equivalent([]byte(want), []byte(want)); err != nil {
		t.Fatal(err)
	}
	mustFail(t, "extra key", want, `{"price":"98.000000","qty":5,"tags":["a","b"],"nested":{"x":null,"ok":true},"more":1}`, `unexpected key "more"`)
	mustFail(t, "missing key", want, `{"price":"98.000000","qty":5,"tags":["a","b"],"nested":{"x":null}}`, `missing key "ok"`)
	mustFail(t, "string for number", want, `{"price":"98.000000","qty":"5","tags":["a","b"],"nested":{"x":null,"ok":true}}`, "$.qty")
	mustFail(t, "number for string", want, `{"price":98,"qty":5,"tags":["a","b"],"nested":{"x":null,"ok":true}}`, "$.price")
	mustFail(t, "decimal text differs", want, `{"price":"98","qty":5,"tags":["a","b"],"nested":{"x":null,"ok":true}}`, "$.price")
	mustFail(t, "array order", want, `{"price":"98.000000","qty":5,"tags":["b","a"],"nested":{"x":null,"ok":true}}`, "$.tags[0]")
	mustFail(t, "array length", want, `{"price":"98.000000","qty":5,"tags":["a"],"nested":{"x":null,"ok":true}}`, "2 elements")
	mustFail(t, "null for value", want, `{"price":"98.000000","qty":null,"tags":["a","b"],"nested":{"x":null,"ok":true}}`, "$.qty")
	mustFail(t, "value for null", want, `{"price":"98.000000","qty":5,"tags":["a","b"],"nested":{"x":1,"ok":true}}`, "$.nested.x")
	mustFail(t, "bool", want, `{"price":"98.000000","qty":5,"tags":["a","b"],"nested":{"x":null,"ok":false}}`, "$.nested.ok")
	mustFail(t, "object for array", `{"a":[]}`, `{"a":{}}`, "an object")
}

func TestEquivalentTreatsNumbersByValueAndBlanksVolatileValues(t *testing.T) {
	// a JSONB number written 1.50 equals Python's 1.5
	if err := Equivalent([]byte(`{"v":1.5,"n":2}`), []byte(`{"n":2.0,"v":1.50}`)); err != nil {
		t.Fatal(err)
	}
	// timestamps and UUIDs are blanked on both sides
	want := `{"created_at":"<ts>","id":"<uuid>","now":"<ts>","note":"2026-11-05T03:30:00+00:00"}`
	got := `{"created_at":"2026-11-05T03:30:00+00:00","id":"550E8400-E29B-41D4-A716-446655440000","now":"x","note":"2026-11-05T03:30:00+00:00"}`
	if err := Equivalent([]byte(want), []byte(got)); err != nil {
		t.Fatal(err)
	}
	// ... but only strings under such keys; the text of an ordinary field is compared as it is
	mustFail(t, "ordinary text", `{"note":"a"}`, `{"note":"b"}`, "$.note")
	// a validation error is compared up to the first blank line
	invalid := "invalid request: 1 validation error:\n  {'type': 'missing'}"
	if err := Equivalent([]byte(`{"error":`+quote(invalid)+`}`), []byte(`{"error":`+quote(invalid+"\n\n  File \"/x/y.py\", line 3")+`}`)); err != nil {
		t.Fatal(err)
	}
	mustFail(t, "validation text before the blank line", `{"error":`+quote(invalid)+`}`, `{"error":`+quote("invalid request: 2 validation errors:\n  x")+`}`, "$.error")
}

func quote(s string) string {
	return `"` + strings.NewReplacer("\n", `\n`, `"`, `\"`).Replace(s) + `"`
}

func TestAssertEquivalentComparesTheStatusToo(t *testing.T) {
	want := Snap{Name: "GET_x.json", Status: 404, Body: []byte(`{"error":"no_run"}`)}
	recorder := &recordingT{TB: t}
	AssertEquivalent(recorder, want, 400, []byte(`{"error":"no_run"}`))
	if !recorder.failed {
		t.Fatal("a different status passed")
	}
	recorder = &recordingT{TB: t}
	AssertEquivalent(recorder, want, 404, []byte(`{"error":"no_run"}`))
	if recorder.failed {
		t.Fatal("an equal response failed")
	}
}

type recordingT struct {
	testing.TB
	failed bool
}

func (r *recordingT) Errorf(string, ...any) { r.failed = true }
func (r *recordingT) Helper()               {}

func TestSnapshotsAreReadFromTheRepository(t *testing.T) {
	snap := Snapshot(t, "GET_plans__group_pending.json")
	if snap.Status != 200 || snap.Request.Path != "/api/plans" || snap.Request.Query["group"] != "pending" {
		t.Fatalf("snapshot = %+v", snap)
	}
	if got := snap.Target(); got != "/api/plans?group=pending" {
		t.Fatalf("Target = %s", got)
	}
	if got := Snapshot(t, "GET_ledger__limit_space_5.json").Target(); got != "/api/ledger?limit=+5" {
		t.Fatalf("Target = %s", got)
	}
	if n := len(Snapshots(t, "")); n != 51 {
		t.Fatalf("%d seeded snapshots, want 51", n)
	}
	if n := len(Snapshots(t, "empty")); n != 14 {
		t.Fatalf("%d empty-database snapshots, want 14", n)
	}
}

func TestGoldenFailsWithoutFiles(t *testing.T) {
	dir := t.TempDir()
	probe := &fatalRecorder{TB: t}
	readGolden(probe, dir)
	if !probe.fatal {
		t.Fatal("an empty golden directory passed")
	}
	probe = &fatalRecorder{TB: t}
	readGolden(probe, filepath.Join(dir, "absent"))
	if !probe.fatal {
		t.Fatal("a missing golden directory passed")
	}
	if err := os.WriteFile(filepath.Join(dir, "b.json"), []byte(`{"input":{"a":"1.50"},"expected":"2.00"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := readGolden(t, dir)
	if len(cases) != 2 || cases[0].Name != "a" || cases[1].Name != "b" {
		t.Fatalf("cases = %+v", cases)
	}
	var decoded struct {
		Input    map[string]string `json:"input"`
		Expected string            `json:"expected"`
	}
	cases[1].Decode(t, &decoded)
	if decoded.Input["a"] != "1.50" || decoded.Expected != "2.00" {
		t.Fatalf("decoded = %+v", decoded)
	}
}

type fatalRecorder struct {
	testing.TB
	fatal bool
}

func (f *fatalRecorder) Fatalf(string, ...any) { f.fatal = true }
func (f *fatalRecorder) Helper()               {}

// The seed script rebuilds a database that the Go side can read.
func TestSeededDBHoldsTheSeedAndEmptyDBHoldsNothing(t *testing.T) {
	count := func(conn *gorm.DB, table string) int64 {
		var n int64
		if err := conn.Table(table).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		return n
	}
	seeded := SeededDB(t)
	if n := count(seeded, "v3_plans"); n != 3 {
		t.Fatalf("v3_plans has %d rows, want 3", n)
	}
	if n := count(seeded, "price_bars"); n == 0 {
		t.Fatal("no price bars in the seeded database")
	}
	// the next serial value continues after the seeded rows
	var next int64
	if err := seeded.Raw("SELECT nextval(pg_get_serial_sequence('v3_plans', 'id'))").Scan(&next).Error; err != nil || next != 4 {
		t.Fatalf("next plan id = %d (%v), want 4", next, err)
	}
	empty := EmptyDB(t)
	if n := count(empty, "v3_plans"); n != 0 {
		t.Fatalf("empty database has %d plans", n)
	}
}
