package pyapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func init() { gin.SetMode(gin.TestMode) }

func TestNewSplitsCodeAndDetailLikeOkOrError(t *testing.T) {
	for _, c := range []struct {
		message string
		status  int
		body    string
	}{
		{"unknown_plan", 404, `{"error":"unknown_plan"}`},
		{"no_run", 404, `{"error":"no_run"}`},
		{"invalid_argument: limit 必须是 1–100 之间的整数", 400, `{"detail":"limit 必须是 1–100 之间的整数","error":"invalid_argument"}`},
		{"  missing_argument :  ticker ", 400, `{"detail":"ticker","error":"missing_argument"}`},
		{"unknown_ticker: NOPE", 404, `{"detail":"NOPE","error":"unknown_ticker"}`},
		{"invalid_kind:", 400, `{"error":"invalid_kind"}`},
		{"v3.collect_workers must be in [1, 6]", 400, `{"error":"v3.collect_workers must be in [1, 6]"}`},
		{"a: b: c", 400, `{"detail":"b: c","error":"a"}`},
	} {
		e := New(c.message)
		got, _ := json.Marshal(e.Body())
		if e.Status != c.status || string(got) != c.body {
			t.Errorf("New(%q) = %d %s, want %d %s", c.message, e.Status, got, c.status, c.body)
		}
	}
	for code := range NotFoundCodes {
		if New(code).Status != 404 {
			t.Errorf("%s is not 404", code)
		}
	}
	if len(NotFoundCodes) != 7 {
		t.Errorf("NotFoundCodes = %v", NotFoundCodes)
	}
}

func TestSentenceStyleErrors(t *testing.T) {
	e := BadArgument("group 需为 holdings、pending、ended 之一")
	got, _ := json.Marshal(e.Body())
	if e.Status != 400 || string(got) != `{"error":"invalid_argument: group 需为 holdings、pending、ended 之一"}` {
		t.Fatalf("got %d %s", e.Status, got)
	}
}

func rec(f func(c *gin.Context)) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/", nil)
	f(c)
	return w
}

func TestWriteAndFail(t *testing.T) {
	w := rec(func(c *gin.Context) { OK(c, map[string]any{"a": "<中文>&", "n": []int{}}) })
	if w.Code != 200 || w.Body.String() != "{\n  \"a\": \"<中文>&\",\n  \"n\": []\n}" {
		t.Fatalf("OK: %d %q", w.Code, w.Body.String())
	}
	if kind := w.Header().Get("Content-Type"); kind != "application/json" {
		t.Fatalf("Content-Type %q", kind)
	}
	w = rec(func(c *gin.Context) { Fail(c, New("unknown_plan")) })
	if w.Code != 404 || w.Body.String() != "{\n  \"error\": \"unknown_plan\"\n}" {
		t.Fatalf("Fail: %d %q", w.Code, w.Body.String())
	}
	w = rec(func(c *gin.Context) { Fail(c, http.ErrAbortHandler) })
	if w.Code != 500 || w.Body.String() != "Internal Server Error" {
		t.Fatalf("unexpected error: %d %q", w.Code, w.Body.String())
	}
}

// What counts as an integer is what pydantic accepts for a str (probed against the real thing).
func TestParseInt(t *testing.T) {
	valid := map[string]int64{
		"5": 5, "05": 5, "+5": 5, "-5": -5, " 5": 5, "5 ": 5, "\t5\n": 5, "5.0": 5, "5.00": 5, "1_000": 1000,
		"-0": 0, "+0": 0, "00": 0, "0_0": 0, "9223372036854775807": 1<<63 - 1,
		"9223372036854775808": 1<<63 - 1, "99999999999999999999999": 1<<63 - 1, "-99999999999999999999999": -1 << 63,
	}
	for text, want := range valid {
		if got, ok := ParseInt(text); !ok || got != want {
			t.Errorf("ParseInt(%q) = %d %v, want %d", text, got, ok, want)
		}
	}
	for _, text := range []string{
		"", "  ", "+", "-", "--5", "+-5", "abc", "1.5", "5.", "5.5", "1e2", "1E2", "1e0", "5.0e0", "0.5e1", "1e-1",
		"1__0", "_1", "1_", "0x10", "٣", "５", "nan", "inf", "1,000", "5e", "e5", ".5", "5.0.0", "１２", "1 2",
	} {
		if got, ok := ParseInt(text); ok {
			t.Errorf("ParseInt(%q) = %d, want a failure", text, got)
		}
	}
}

func params(target string, path string, run func(*Params)) *Error {
	var result *Error
	w := httptest.NewRecorder()
	c, engine := gin.CreateTestContext(w)
	engine.GET("/items/:id", func(c *gin.Context) { p := NewParams(c); run(p); result = p.Err() })
	engine.GET("/q", func(c *gin.Context) { p := NewParams(c); run(p); result = p.Err() })
	_ = c
	engine.ServeHTTP(w, httptest.NewRequest("GET", target, nil))
	return result
}

func TestParamsReportEveryFailureLikeFastAPI(t *testing.T) {
	var limit int64
	err := params("/q?limit=abc", "", func(p *Params) { limit = p.QueryInt("limit", 20) })
	want := "invalid request: 1 validation error:\n  {'type': 'int_parsing', 'loc': ('query', 'limit'), 'msg': 'Input should be a valid integer, unable to parse string as an integer', 'input': 'abc'}"
	if err == nil || err.Status != 400 || err.Code != want {
		t.Fatalf("err = %+v", err)
	}
	if limit != 20 {
		t.Fatalf("limit after a failure = %d", limit)
	}

	err = params("/q", "", func(p *Params) {
		p.QueryString("agent_session", true)
		p.QueryString("ref", true)
	})
	want = "invalid request: 2 validation errors:\n  {'type': 'missing', 'loc': ('query', 'agent_session'), 'msg': 'Field required', 'input': None}\n  {'type': 'missing', 'loc': ('query', 'ref'), 'msg': 'Field required', 'input': None}"
	if err == nil || err.Code != want {
		t.Fatalf("err = %+v", err)
	}

	err = params("/items/abc", "", func(p *Params) { p.PathInt("id") })
	if err == nil || !strings.Contains(err.Code, "('path', 'id')") || !strings.Contains(err.Code, "'input': 'abc'") {
		t.Fatalf("err = %+v", err)
	}

	err = params("/q?limit=", "", func(p *Params) { p.QueryInt("limit", 20) })
	if err == nil || !strings.Contains(err.Code, "'input': ''") {
		t.Fatalf("an empty limit must be refused: %+v", err)
	}
	if err = params("/q?limit=5.0", "", func(p *Params) {
		if got := p.QueryInt("limit", 20); got != 5 {
			t.Errorf("limit = %d", got)
		}
	}); err != nil {
		t.Fatalf("5.0 is an integer: %+v", err)
	}
	if err = params("/q?limit=1&limit=7", "", func(p *Params) {
		if got := p.QueryInt("limit", 20); got != 7 {
			t.Errorf("the last repeated value wins, got %d", got)
		}
	}); err != nil {
		t.Fatal(err)
	}
	err = params("/q?plan_id=3", "", func(p *Params) {
		if v, ok := p.QueryIntOptional("plan_id"); !ok || v != 3 {
			t.Errorf("plan_id = %d %v", v, ok)
		}
		if _, ok := p.QueryIntOptional("other"); ok {
			t.Error("absent optional reported present")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestPyRepr(t *testing.T) {
	for _, c := range []struct {
		value any
		want  string
	}{
		{nil, "None"}, {true, "True"}, {"abc", "'abc'"}, {"it's", `"it's"`}, {`a"b'c`, `'a"b\'c'`}, {"x\ny\\", `'x\ny\\'`},
		{json.Number("5"), "5"}, {json.Number("2.50"), "2.5"}, {json.Number("1.5e3"), "1500.0"},
		{json.Number("1e16"), "1e+16"}, {json.Number("0.00001"), "1e-05"}, {json.Number("0.0001"), "0.0001"},
		{json.Number("123456789012345680"), "123456789012345680"}, {json.Number("-3.0"), "-3.0"},
		{json.Number("1e22"), "1e+22"}, {json.Number("100.5"), "100.5"},
		{[]any{json.Number("1"), "a"}, "[1, 'a']"}, {map[string]any{"k": []any{json.Number("1")}}, "{'k': [1]}"},
		{[]byte(`{"a":1}`), `b'{"a":1}'`},
	} {
		if got := pyRepr(c.value); got != c.want {
			t.Errorf("pyRepr(%#v) = %s, want %s", c.value, got, c.want)
		}
	}
}

// The texts below were produced by FastAPI for `body: dict = Body(...)`.
func TestParseObject(t *testing.T) {
	object, err := ParseObject([]byte(`{"b": 1, "a": 2.0, "b": 3, "c": null, "d": {"x": [1]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(object.Keys, ",") != "b,a,c,d" { // a repeated key keeps its first place
		t.Fatalf("keys = %v", object.Keys)
	}
	if string(object.Raw("b")) != "3" || string(object.Raw("a")) != "2.0" || string(object.Raw("d")) != `{"x": [1]}` {
		t.Fatalf("raw = %q %q %q", object.Raw("b"), object.Raw("a"), object.Raw("d"))
	}
	if KindOf(object.Raw("b")) != KindInt || KindOf(object.Raw("a")) != KindFloat || KindOf(object.Raw("c")) != KindNull ||
		KindOf(object.Raw("d")) != KindObject {
		t.Fatal("wrong JSON kinds")
	}
	for body, want := range map[string]string{
		"":                             "invalid request: 1 validation error:\n  {'type': 'missing', 'loc': ('body',), 'msg': 'Field required', 'input': None}",
		"null":                         "invalid request: 1 validation error:\n  {'type': 'missing', 'loc': ('body',), 'msg': 'Field required', 'input': None}",
		"3":                            "invalid request: 1 validation error:\n  {'type': 'dict_type', 'loc': ('body',), 'msg': 'Input should be a valid dictionary', 'input': 3}",
		`"s"`:                          "invalid request: 1 validation error:\n  {'type': 'dict_type', 'loc': ('body',), 'msg': 'Input should be a valid dictionary', 'input': 's'}",
		`[1, 2.50, true, null, "a'b"]`: `invalid request: 1 validation error:` + "\n  " + `{'type': 'dict_type', 'loc': ('body',), 'msg': 'Input should be a valid dictionary', 'input': [1, 2.5, True, None, "a'b"]}`,
		`[1.5e3, {"k": [1]}]`:          "invalid request: 1 validation error:\n  {'type': 'dict_type', 'loc': ('body',), 'msg': 'Input should be a valid dictionary', 'input': [1500.0, {'k': [1]}]}",
	} {
		_, err := ParseObject([]byte(body))
		if err == nil || err.Status != 400 || err.Code != want {
			t.Errorf("ParseObject(%q) = %+v\nwant %s", body, err, want)
		}
	}
	for _, bad := range []string{`{bad`, `{"a":}`, `{"a":1`, `{"a":1} x`} {
		_, err := ParseObject([]byte(bad))
		if err == nil || err.Status != 400 || !strings.Contains(err.Code, "'type': 'json_invalid'") {
			t.Errorf("ParseObject(%q) = %+v, want json_invalid", bad, err)
		}
	}
}

func TestObjectWithKeepsPositionOrAppends(t *testing.T) {
	object, _ := ParseObject([]byte(`{"plan_id": 9, "confirmed": true}`))
	merged := object.With("plan_id", json.RawMessage("4"))
	if strings.Join(merged.Keys, ",") != "plan_id,confirmed" || string(merged.Raw("plan_id")) != "4" {
		t.Fatalf("merged = %v %s", merged.Keys, merged.Raw("plan_id"))
	}
	other, _ := ParseObject([]byte(`{"reason": "x"}`))
	if got := other.With("plan_id", json.RawMessage("4")); strings.Join(got.Keys, ",") != "reason,plan_id" {
		t.Fatalf("appended keys = %v", got.Keys)
	}
	if object.Raw("plan_id")[0] != '9' {
		t.Fatal("With changed the original")
	}
}

// deps.forward: an unknown key is found first (in body order), then a missing parameter (in signature order).
func TestForwardChecksUnknownBeforeMissing(t *testing.T) {
	signature := []Param{{"plan_id", true}, {"new_stop", true}, {"confirmed", false}, {"request_id", false}}
	cases := map[string]string{
		`{"plan_id": 1, "new_stop": 5, "confirmed": true}`: "",
		`{"plan_id": 1, "zzz": 1, "aaa": 2}`:               "unknown_argument: zzz", // body order, not alphabetical
		`{"plan_id": 1}`:                                   "missing_argument: new_stop",
		`{}`:                                               "missing_argument: plan_id",
		`{"new_stop": 5, "bogus": 1}`:                      "unknown_argument: bogus", // unknown wins over missing
		`{"new_stop": 5}`:                                  "missing_argument: plan_id",
	}
	for body, want := range cases {
		object, _ := ParseObject([]byte(body))
		err := Forward(signature, object)
		switch {
		case want == "" && err != nil:
			t.Errorf("%s: %v", body, err)
		case want != "" && (err == nil || err.Status != 400 || err.Error() != strings.Replace(want, ": ", ": ", 1)):
			t.Errorf("%s: got %v, want %s", body, err, want)
		}
	}
}

func TestIsoformat(t *testing.T) {
	utc := time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC)
	micro := time.Date(2026, 11, 5, 3, 30, 1, 123456000, time.UTC)
	beijing := time.Date(2026, 11, 5, 11, 30, 0, 0, time.FixedZone("CST", 8*3600))
	west := time.Date(2026, 11, 5, 3, 30, 0, 0, time.FixedZone("EST", -5*3600-30*60))
	for got, want := range map[string]string{
		Isoformat(utc): "2026-11-05T03:30:00+00:00", Isoformat(micro): "2026-11-05T03:30:01.123456+00:00",
		Isoformat(beijing): "2026-11-05T11:30:00+08:00", Isoformat(west): "2026-11-05T03:30:00-05:30",
		Date(utc): "2026-11-05",
	} {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

// FastAPI reports a bad path parameter and a bad body in one answer.
func TestTogetherListsEveryFailedPartOfARequest(t *testing.T) {
	path := Invalid(MissingField("path", "id"))
	body := Invalid(MissingField("body", "x"))
	want := Invalid(MissingField("path", "id"), MissingField("body", "x")).Code
	if got := Together(path, nil, body); got == nil || got.Code != want || got.Status != 400 {
		t.Errorf("Together = %v, want %s", got, want)
	}
	if got := Together(nil, nil); got != nil {
		t.Errorf("Together of nothing = %v", got)
	}
}

// FastAPI reads a body as JSON only under a JSON media type; anything else is the raw bytes, which are not a dictionary.
// A page on another origin can send only such types without a preflight, so this is also what keeps it from writing.
func TestDecodeObjectBodyNeedsAJSONContentType(t *testing.T) {
	decode := func(contentType, body string) (Object, *Error) {
		request := httptest.NewRequest(http.MethodPost, "/api/trades", strings.NewReader(body))
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		return DecodeObjectBody(request)
	}
	for _, accepted := range []string{"application/json", "APPLICATION/JSON", "application/json; charset=utf-8", "application/vnd.x+json"} {
		if object, refused := decode(accepted, `{"a": 1}`); refused != nil || len(object.Keys) != 1 {
			t.Errorf("%q: %v %v", accepted, object.Keys, refused)
		}
	}
	want := "invalid request: 1 validation error:\n  {'type': 'dict_type', 'loc': ('body',), 'msg': 'Input should be a valid dictionary', 'input': b'{\"a\": 1}'}"
	for _, rejected := range []string{"", "text/plain", "text/plain;charset=UTF-8", "application/x-www-form-urlencoded",
		"multipart/form-data; boundary=x", "text/json", "garbage"} {
		if _, refused := decode(rejected, `{"a": 1}`); refused == nil || refused.Status != 400 || refused.Code != want {
			t.Errorf("%q: %v", rejected, refused)
		}
	}
	// repr(bytes) escapes everything outside printable ASCII
	_, refused := decode("text/plain", "é\n'")
	if refused == nil || !strings.HasSuffix(refused.Code, `'input': b"\xc3\xa9\n'"}`) {
		t.Errorf("bytes repr: %v", refused)
	}
	if _, refused := decode("text/plain", ""); refused == nil || !strings.Contains(refused.Code, "'type': 'missing'") {
		t.Errorf("empty body: %v", refused)
	}
}

func TestStrAndTruthyOfDecodedValues(t *testing.T) {
	for _, c := range []struct {
		raw    string
		str    string
		truthy bool
	}{
		{`"a"`, "a", true}, {`""`, "", false}, {`null`, "None", false}, {`true`, "True", true},
		{`false`, "False", false}, {`0`, "0", false}, {`0.0`, "0.0", false}, {`5`, "5", true}, {`1.50`, "1.5", true},
		{`[]`, "[]", false}, {`["a"]`, "['a']", true}, {`{}`, "{}", false},
	} {
		value := DecodeValue(json.RawMessage(c.raw))
		if got := Str(value); got != c.str {
			t.Errorf("Str(%s) = %q", c.raw, got)
		}
		if got := Truthy(value); got != c.truthy {
			t.Errorf("Truthy(%s) = %v", c.raw, got)
		}
	}
}
