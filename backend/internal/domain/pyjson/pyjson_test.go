package pyjson_test

// The expected texts were produced by Python 3.11 (json.dumps(..., ensure_ascii=False, sort_keys=True)).

import (
	"testing"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
)

func TestDumpsMatchesPython(t *testing.T) {
	value, err := pyjson.Decode([]byte(`{"b": [1, 1.5, 1.5e9, 1e16, 1e-5, -0.0, 123456789012345678, true, false, null],` +
		` "a": {"中": "x\"y\\z\n\t\u0001<>& "}, "B": 100}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := pyjson.Dumps(value)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"B\": 100, \"a\": {\"中\": \"x\\\"y\\\\z\\n\\t\\u0001<>& \"}, " +
		"\"b\": [1, 1.5, 1500000000.0, 1e+16, 1e-05, -0.0, 123456789012345678, true, false, null]}"
	if got != want {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestDumpsGoValues(t *testing.T) {
	var none *string
	text := "s"
	got, err := pyjson.Dumps(map[string]any{"i": 3, "l": int64(4), "f": 2.0, "p": &text, "n": none,
		"list": []string{"a"}, "maps": []map[string]any{{}}, "empty": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"empty": [], "f": 2.0, "i": 3, "l": 4, "list": ["a"], "maps": [{}], "n": null, "p": "s"}`
	if got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if _, err := pyjson.Dumps(struct{}{}); err == nil {
		t.Error("an unknown type must not be written silently")
	}
}

func TestDateTimeTexts(t *testing.T) {
	at := time.Date(2026, 10, 1, 13, 5, 9, 120_000_000, time.UTC)
	eastern := time.Date(2026, 10, 1, 13, 5, 9, 0, time.FixedZone("", -4*3600))
	for got, want := range map[string]string{
		pyjson.Isoformat(at):      "2026-10-01T13:05:09.120000+00:00",
		pyjson.Isoformat(eastern): "2026-10-01T13:05:09-04:00",
		pyjson.Str(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)): "2026-10-01 00:00:00+00:00",
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

// json.dumps(value, sort_keys=True, separators=(',', ':'), ensure_ascii=False)
func TestCompact(t *testing.T) {
	value, err := pyjson.Decode([]byte(`{"b": [1, 1.50, "分, 号: x"], "a": {"c": null}}`))
	if err != nil {
		t.Fatal(err)
	}
	got, err := pyjson.Compact(value)
	if want := `{"a":{"c":null},"b":[1,1.5,"分, 号: x"]}`; err != nil || got != want {
		t.Errorf("got %s %v, want %s", got, err, want)
	}
}
