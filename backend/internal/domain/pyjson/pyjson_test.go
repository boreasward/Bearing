package pyjson_test

// The expected texts were produced by Python 3.11 (json.dumps(..., ensure_ascii=False, sort_keys=True)).

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/domain/indicators"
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

// Go values written as Python would write the same data: structs follow their json tags, floats keep their point,
// a decimal is normalised as core/dbutil's _plan_json does, and a type with its own JSON form keeps it.
func TestDumpsStructsDecimalsAndTimes(t *testing.T) {
	type Inner struct {
		Share float64 `json:"share"`
	}
	type row struct {
		Inner
		Name   string           `json:"name"`
		Cost   decimal.Decimal  `json:"cost"`
		Whole  decimal.Decimal  `json:"whole"`
		Text   indicators.Dec   `json:"text"`
		Day    indicators.Date  `json:"day"`
		At     time.Time        `json:"at"`
		Count  int32            `json:"count"`
		None   *decimal.Decimal `json:"none"`
		Gone   *string          `json:"gone,omitempty"`
		Empty  []int            `json:"empty"`
		Null   []int            `json:"null"`
		Ratio  *float64         `json:"ratio"`
		Skip   string           `json:"-"`
		hidden string
		Rows   []Inner `json:"rows"`
	}
	ratio := 60.0
	at := time.Date(2026, 12, 4, 1, 2, 3, 0, time.UTC)
	got, err := pyjson.Dumps(map[string]any{"row": row{Inner: Inner{Share: 5}, Name: "好", Cost: decimal.RequireFromString("1.50"),
		Whole: decimal.RequireFromString("100.00"), Text: indicators.Dec(decimal.RequireFromString("1.50")),
		Day: indicators.Date(at), At: at, Count: 3, Empty: []int{}, Ratio: &ratio, Rows: []Inner{{Share: 0.25}},
		hidden: "x"}, "raw": json.RawMessage(`{"b": 2, "a": 1.0}`)})
	want := `{"raw": {"a": 1.0, "b": 2}, "row": {"at": "2026-12-04T01:02:03+00:00", "cost": "1.5", "count": 3, ` +
		`"day": "2026-12-04", "empty": [], "name": "好", "none": null, "null": null, "ratio": 60.0, ` +
		`"rows": [{"share": 0.25}], "share": 5.0, "text": "1.50", "whole": "100"}}`
	if err != nil || got != want {
		t.Errorf("%v\n got %s\nwant %s", err, got, want)
	}
	if _, err := pyjson.Dumps(func() {}); err == nil {
		t.Error("a func was written")
	}
}
