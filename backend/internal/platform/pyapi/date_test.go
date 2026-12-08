package pyapi

import "testing"

// The expected values are pydantic's own for a `session: date` path parameter.
func TestParseDate(t *testing.T) {
	good := map[string]string{
		"2026-11-04": "2026-11-04", "0001-01-01": "0001-01-01", "2026-11-04T00:00:00": "2026-11-04",
		"2026-11-04t00:00:00z": "2026-11-04", "2026-11-04 00:00:00": "2026-11-04", "2026-11-04_00:00:00": "2026-11-04",
		"2026-11-04T00:00": "2026-11-04", "2026-11-04T00:00:00.000000": "2026-11-04", "2026-11-04T00:00:00+08:00": "2026-11-04",
		"1762214400": "2025-11-04", "0": "1970-01-01", "86400": "1970-01-02", "+86400": "1970-01-02", "-86400": "1969-12-31",
	}
	for text, want := range good {
		got, refused := ParseDate(text)
		if refused != nil || got.String() != want {
			t.Errorf("%q: %v %v, want %s", text, got, refused, want)
		}
	}
	inexact := "Datetimes provided to dates should have zero time - e.g. be exact dates"
	for _, text := range []string{"20261104", "2026-11-04T01:00:00", "1762214401", "-1", "1.0", "99999999999", "20000000001"} {
		_, refused := ParseDate(text)
		if refused == nil || refused.Type != "date_from_datetime_inexact" || refused.Msg != inexact || refused.Ctx != nil {
			t.Errorf("%q: %+v", text, refused)
		}
	}
	bad := map[string]string{
		"abc": "input is too short", "": "input is too short", "2026-11-4": "input is too short", "1e5": "input is too short",
		" 86400": "input is too short", "20261104x": "input is too short", "2026-11-04 ": "input is too short",
		"2026-11-04T00": "input is too short", " 2026-11-04": "invalid character in year",
		"+2026-11-04": "invalid character in year", "abcdefghij": "invalid character in year",
		"2026-1-044": "invalid character in month", "2026-11-0a": "invalid character in day",
		"2026_11_04": "invalid date separator, expected `-`", "2026-11004": "invalid date separator, expected `-`",
		"2026-13-01": "month value is outside expected range of 1-12", "2026-00-10": "month value is outside expected range of 1-12",
		"2026-02-30": "day value is outside expected range", "2026-11-00": "day value is outside expected range",
		"2026-11-04x":         "invalid datetime separator, expected `T`, `t`, `_` or space",
		"2026-11-04T25:00:00": "hour value is outside expected range of 0-23",
	}
	for text, reason := range bad {
		_, refused := ParseDate(text)
		if refused == nil || refused.Type != "date_from_datetime_parsing" || refused.Ctx["error"] != reason ||
			refused.Msg != "Input should be a valid date or datetime, "+reason {
			t.Errorf("%q: %+v, want %q", text, refused, reason)
		}
	}
	_, refused := ParseDate("0000-01-01")
	if refused == nil || refused.Type != "date_parsing" || refused.Ctx["error"] != "year 0 is out of range" ||
		refused.Msg != "Input should be a valid date in the format YYYY-MM-DD, year 0 is out of range" {
		t.Errorf("year zero: %+v", refused)
	}
}
