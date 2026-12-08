package pyapi_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Python's json.loads takes NaN and Infinity and turns 1e400 into inf; the Go side refuses all three on purpose
// (backend/README.md 已知差异).
func TestBodyRejectsNonFiniteNumbers(t *testing.T) {
	for _, value := range []string{"NaN", "Infinity", "-Infinity", "1e400", "-1e400", `[1, 1e400]`, `{"deep": 1e400}`} {
		_, refused := pyapi.ParseObject([]byte(`{"amount": ` + value + `}`))
		if refused == nil || refused.Status != http.StatusBadRequest {
			t.Errorf("%s: %v, want 400", value, refused)
		}
	}
	// large but finite numbers stay as written
	object, refused := pyapi.ParseObject([]byte(`{"amount": 1e308, "id": 99999999999999999999999999, "note": "1e400"}`))
	if refused != nil || string(object.Raw("amount")) != "1e308" {
		t.Errorf("finite: %v", refused)
	}
}

func answerOf(refused *pyapi.Error) string {
	if refused == nil {
		return "ok"
	}
	return refused.Code
}

func jsonInvalid(pos int, message string) string {
	return fmt.Sprintf("invalid request: 1 validation error:\n  {'type': 'json_invalid', 'loc': ('body', %d), "+
		"'msg': 'JSON decode error', 'input': {}, 'ctx': {'error': %s}}", pos, message)
}

const (
	bodyMissing = "invalid request: 1 validation error:\n  {'type': 'missing', 'loc': ('body',), 'msg': 'Field required', 'input': None}"
	notADict    = "invalid request: 1 validation error:\n  {'type': 'dict_type', 'loc': ('body',), 'msg': 'Input should be a valid dictionary', 'input': "
)

func request(body, contentType string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	return r
}

// The answers are FastAPI's to the same bytes for `body: dict = Body(...)`, error text and position included: only no
// bytes at all is a missing body, a UTF-8 byte order mark is dropped, and positions count characters.
func TestDecodeObjectBodyAnswersLikeFastAPI(t *testing.T) {
	value, key := "'Expecting value'", "'Expecting property name enclosed in double quotes'"
	colon, comma := `"Expecting ':' delimiter"`, `"Expecting ',' delimiter"`
	for body, want := range map[string]string{
		"":                        bodyMissing,
		"null":                    bodyMissing,
		" null ":                  bodyMissing,
		"\ufeffnull":              bodyMissing,
		" ":                       jsonInvalid(1, value),
		"\n":                      jsonInvalid(1, value),
		"  \r\n\t":                jsonInvalid(5, value),
		"{}":                      "ok",
		"\ufeff{}":                "ok",
		"\ufeff":                  jsonInvalid(0, value),
		"\ufeff ":                 jsonInvalid(1, value),
		"\ufeff{oops":             jsonInvalid(1, key),
		"[1,":                     jsonInvalid(3, value),
		"{":                       jsonInvalid(1, key),
		"[":                       jsonInvalid(1, value),
		`{"a"`:                    jsonInvalid(4, colon),
		`"abc`:                    jsonInvalid(0, "'Unterminated string starting at'"),
		"{oops":                   jsonInvalid(1, key),
		"not json":                jsonInvalid(0, value),
		"{} {}":                   jsonInvalid(3, "'Extra data'"),
		"{}x":                     jsonInvalid(2, "'Extra data'"),
		"[1] x":                   jsonInvalid(4, "'Extra data'"),
		"[1] ]":                   jsonInvalid(4, "'Extra data'"),
		`{"a":1,}`:                jsonInvalid(7, key),
		`{"a" 1}`:                 jsonInvalid(5, colon),
		`{"a":}`:                  jsonInvalid(5, value),
		"{\"a\":\"b\x01\"}":       jsonInvalid(7, "'Invalid control character at'"),
		`{"a":"\x"}`:              jsonInvalid(6, `'Invalid \\escape'`),
		`{"a":"\u12"}`:            jsonInvalid(7, `'Invalid \\uXXXX escape'`),
		"\x0c{}":                  jsonInvalid(0, value),
		"{}\x0c":                  jsonInvalid(2, "'Extra data'"),
		`{"中":"文",}`:              jsonInvalid(9, key),
		"\n\n  {\"a\":1 \"b\":2}": jsonInvalid(11, comma),
		`{"a":NaN,}`:              jsonInvalid(9, key),
		`{"a":01}`:                jsonInvalid(6, comma),
		`{"a":1.}`:                jsonInvalid(6, comma),
		`{"a":tru}`:               jsonInvalid(5, value),
		`{"a":[1,]}`:              jsonInvalid(8, value),
		"{\"a\":\"\xff\"}":        "There was an error parsing the body",
		// the C scanner of CPython wants a character after the four hex digits
		`"\u0041`:  jsonInvalid(2, `'Invalid \\uXXXX escape'`),
		`"s\u0041`: jsonInvalid(3, `'Invalid \\uXXXX escape'`),
		"-0":       notADict + "0}",
		"-0.0":     notADict + "-0.0}",
		"true":     notADict + "True}",
		"[]":       notADict + "[]}",
		`"x"`:      notADict + "'x'}",
	} {
		_, refused := pyapi.DecodeObjectBody(request(body, "application/json"))
		if got := answerOf(refused); got != want {
			t.Errorf("%q:\n got  %s\n want %s", body, got, want)
		}
	}
}

// `body: dict | None = Body(default=None)`: no bytes and JSON null are no body; a body that is not declared as JSON is
// bytes, which are not a dictionary even when they spell null.
func TestDecodeOptionalObjectBodyAnswersLikeFastAPI(t *testing.T) {
	for _, tc := range []struct{ body, contentType, want string }{
		{"", "", "ok"},
		{"null", "application/json", "ok"},
		{" null ", "application/json; charset=utf-8", "ok"},
		{"\ufeffnull", "application/json", "ok"},
		{"{}", "application/merge-patch+json", "ok"},
		{" ", "application/json", jsonInvalid(1, "'Expecting value'")},
		{"[]", "application/json", notADict + "[]}"},
		{"null", "text/plain", notADict + "b'null'}"},
		{" ", "", notADict + "b' '}"},
	} {
		if got := answerOf(pyapi.DecodeOptionalObjectBody(request(tc.body, tc.contentType))); got != tc.want {
			t.Errorf("%q as %q:\n got  %s\n want %s", tc.body, tc.contentType, got, tc.want)
		}
	}
}

// The parser must not run out of stack on a body that is nothing but opening brackets.
func TestDeeplyNestedBodyIsRefused(t *testing.T) {
	for _, open := range []string{"[", `{"a":`} {
		_, refused := pyapi.DecodeObjectBody(request(strings.Repeat(open, 5_000_000), "application/json"))
		if refused == nil || refused.Status != http.StatusBadRequest {
			t.Errorf("%s…: %v, want 400", open, refused)
		}
	}
}
