package pyapi

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// Object is a JSON request body that keeps the order of its keys and the exact text of each value, the way a Python
// dict of json.loads results keeps both: "1" and "1.0" stay different, a repeated key keeps its first position and its
// last value.
type Object struct {
	Keys []string
	raw  map[string]json.RawMessage
}

// NewObject builds an Object from key/value pairs in order (tests and the path-parameter merge use it).
func NewObject(keys []string, raw map[string]json.RawMessage) Object {
	return Object{Keys: keys, raw: raw}
}

// Has reports whether the body has the key.
func (o Object) Has(key string) bool { _, ok := o.raw[key]; return ok }

// Raw is the JSON text of a value.
func (o Object) Raw(key string) json.RawMessage { return o.raw[key] }

// Decoded is the value decoded with json.Number for numbers: nil, bool, string, json.Number, []any, map[string]any.
func (o Object) Decoded(key string) any {
	raw, ok := o.raw[key]
	if !ok {
		return nil
	}
	return DecodeValue(raw)
}

// DecodeValue decodes JSON text keeping numbers as json.Number (so the literal survives) and a lone surrogate escape
// as the surrogate (see pyjson), to be refused where Python would fail to encode it.
func DecodeValue(raw json.RawMessage) any {
	value, _ := pyjson.DecodeKeepingSurrogates(raw)
	return value
}

// Encodable is nil when Python could encode text, else its UnicodeEncodeError, which app.py and the tool surface both
// answer as a ValueError: the whole message.
func Encodable(text string) error {
	if err := pyjson.Encodable(text); err != nil {
		return Sentence(err.Error())
	}
	return nil
}

// With returns a copy in which key has the value: at its place if the body already had it, else appended. This is
// {**body, key: value}.
func (o Object) With(key string, raw json.RawMessage) Object {
	copied := make(map[string]json.RawMessage, len(o.raw)+1)
	for k, v := range o.raw {
		copied[k] = v
	}
	keys := append([]string(nil), o.Keys...)
	if _, ok := copied[key]; !ok {
		keys = append(keys, key)
	}
	copied[key] = raw
	return Object{Keys: keys, raw: copied}
}

// Kind classifies a JSON value the way Python's json module types it.
type Kind int

// Python types of a decoded JSON value: bool is not a number here, and an integer literal (no '.', 'e', 'E') is an int.
const (
	KindNull Kind = iota
	KindBool
	KindInt
	KindFloat
	KindString
	KindArray
	KindObject
)

// KindOf is the Python type of the JSON text.
func KindOf(raw json.RawMessage) Kind {
	text := strings.TrimSpace(string(raw))
	switch {
	case text == "null" || text == "":
		return KindNull
	case text == "true" || text == "false":
		return KindBool
	case strings.HasPrefix(text, `"`):
		return KindString
	case strings.HasPrefix(text, "["):
		return KindArray
	case strings.HasPrefix(text, "{"):
		return KindObject
	case strings.ContainsAny(text, ".eE"):
		return KindFloat
	}
	return KindInt
}

// Int is the value of an integer literal.
func Int(raw json.RawMessage) (*big.Int, bool) {
	if KindOf(raw) != KindInt {
		return nil, false
	}
	return new(big.Int).SetString(strings.TrimSpace(string(raw)), 10)
}

// DecodeObjectBody reads the request body as FastAPI does for `body: dict = Body(...)`: no bytes at all or JSON null is
// a missing body, JSON that is not an object is rejected with dict_type, bad JSON with json_invalid in Python's words
// and at Python's character position. A UTF-8 byte order mark is dropped; bytes that are not UTF-8 cannot be parsed
// (UTF-16 and UTF-32, which Python also reads, are not recognised). A body that is not declared as JSON is not read as
// JSON at all: it is bytes, hence not a dictionary. That is also what stops a page on another origin from writing,
// because the content types a browser sends without a preflight are all refused here.
func DecodeObjectBody(r *http.Request) (Object, *Error) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return Object{}, Invalid(FieldError{Type: "json_invalid", Loc: []any{"body", 0}, Msg: "JSON decode error",
			Input: Object{}, Ctx: map[string]string{"error": err.Error()}})
	}
	if len(data) > 0 && !isJSONContentType(r.Header.Get("Content-Type")) {
		return Object{}, Invalid(FieldError{Type: "dict_type", Loc: []any{"body"}, Msg: "Input should be a valid dictionary", Input: data})
	}
	if len(data) == 0 {
		return Object{}, missingBody()
	}
	if !utf8.Valid(data) {
		return Object{}, unparsableBody()
	}
	text, marked := bytes.CutPrefix(data, []byte("\ufeff"))
	if marked && len(text) == 0 { // a mark and nothing else is a body, and not a JSON one
		return Object{}, jsonInvalid(0, "Expecting value")
	}
	return ParseObject(text)
}

// DecodeOptionalObjectBody is `body: dict | None = Body(default=None)` for a route that ignores what it holds: no body
// and JSON null are accepted, everything else is refused as DecodeObjectBody refuses it.
func DecodeOptionalObjectBody(r *http.Request) *Error {
	_, refused := DecodeObjectBody(r)
	if refused != nil && len(refused.fields) == 1 && refused.fields[0].Type == "missing" {
		return nil
	}
	return refused
}

func missingBody() *Error {
	return Invalid(FieldError{Type: "missing", Loc: []any{"body"}, Msg: "Field required", Input: nil})
}

// unparsableBody is FastAPI's answer to a body it fails on other than with a JSONDecodeError.
func unparsableBody() *Error { return Sentence("There was an error parsing the body") }

func jsonInvalid(pos int, message string) *Error {
	return Invalid(FieldError{Type: "json_invalid", Loc: []any{"body", pos}, Msg: "JSON decode error",
		Input: Object{}, Ctx: map[string]string{"error": message}})
}

// isJSONContentType is FastAPI's test: application/json or application/<something>+json, parameters aside.
func isJSONContentType(value string) bool {
	media, _, _ := strings.Cut(value, ";")
	main, sub, _ := strings.Cut(strings.ToLower(strings.TrimSpace(media)), "/")
	return main == "application" && (sub == "json" || strings.HasSuffix(sub, "+json")) && !strings.Contains(sub, "/")
}

// ParseObject is DecodeObjectBody over bytes.
func ParseObject(data []byte) (Object, *Error) {
	if len(data) == 0 {
		return Object{}, missingBody()
	}
	if syntax := config.CheckJSON(string(data)); syntax != nil {
		if syntax.TooDeep {
			return Object{}, unparsableBody()
		}
		return Object{}, jsonInvalid(syntax.Pos, syntax.Msg)
	}
	// From here on Python would read the text; what fails below is only what the Go side refuses on purpose.
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	invalid := func(offset int64, message string) *Error { return jsonInvalid(int(offset), message) }
	first, err := decoder.Token()
	if err != nil {
		return Object{}, invalid(decoder.InputOffset(), "Expecting value")
	}
	if delim, ok := first.(json.Delim); !ok || delim != '{' {
		// a valid JSON value that is not an object (or null)
		var value any
		whole := json.NewDecoder(bytes.NewReader(data))
		whole.UseNumber()
		if err := whole.Decode(&value); err != nil || whole.More() {
			return Object{}, invalid(decoder.InputOffset(), "Extra data")
		}
		if value == nil {
			return Object{}, missingBody()
		}
		return Object{}, Invalid(FieldError{Type: "dict_type", Loc: []any{"body"}, Msg: "Input should be a valid dictionary", Input: value})
	}
	object := Object{raw: map[string]json.RawMessage{}}
	for decoder.More() {
		token, err := decoder.Token()
		key, isString := token.(string)
		if err != nil || !isString {
			return Object{}, invalid(decoder.InputOffset(), "Expecting property name enclosed in double quotes")
		}
		var raw json.RawMessage
		if err := decoder.Decode(&raw); err != nil || overflows(DecodeValue(raw)) {
			return Object{}, invalid(decoder.InputOffset(), "Expecting value")
		}
		if _, seen := object.raw[key]; !seen {
			object.Keys = append(object.Keys, key)
		}
		object.raw[key] = raw
	}
	if _, err := decoder.Token(); err != nil { // the closing brace
		return Object{}, invalid(decoder.InputOffset(), "Expecting ',' delimiter")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return Object{}, invalid(decoder.InputOffset(), "Extra data")
	}
	return object, nil
}

// overflows reports a number Python would read as an infinite float. NaN and Infinity are not JSON to Go; a number like
// 1e400 is, and is refused the same way (backend/README.md 已知差异). Integers of any size are fine.
func overflows(value any) bool {
	switch v := value.(type) {
	case json.Number:
		if !strings.ContainsAny(v.String(), ".eE") {
			return false
		}
		f, _ := strconv.ParseFloat(v.String(), 64)
		return math.IsInf(f, 0)
	case []any:
		return slices.ContainsFunc(v, overflows)
	case map[string]any:
		for _, item := range v {
			if overflows(item) {
				return true
			}
		}
	}
	return false
}

// Param is one parameter of a host function, in signature order.
type Param struct {
	Name     string
	Required bool // no default value
}

// Forward is deps.forward's key check: the first body key that is not a parameter is unknown_argument, then the first
// required parameter (in signature order) that is absent is missing_argument. Both are 400.
func Forward(params []Param, body Object) *Error {
	known := make(map[string]bool, len(params))
	for _, param := range params {
		known[param.Name] = true
	}
	for _, key := range body.Keys {
		if !known[key] {
			return New("unknown_argument: " + key)
		}
	}
	for _, param := range params {
		if param.Required && !body.Has(param.Name) {
			return New("missing_argument: " + param.Name)
		}
	}
	return nil
}

// ParseInt is pydantic's lax int parsing of a string: surrounding whitespace is ignored, a sign is allowed, digits may
// be separated by single underscores, and a fractional part is accepted when it is only zeros ("5.0"); an exponent, a
// bare "5.", hex and non-ASCII digits are not. Values beyond int64 saturate (only range checks follow).
func ParseInt(text string) (int64, bool) {
	text = strings.TrimFunc(text, unicode.IsSpace)
	negative := false
	if text != "" && (text[0] == '+' || text[0] == '-') {
		negative = text[0] == '-'
		text = text[1:]
	}
	whole, fraction, hasFraction := strings.Cut(text, ".")
	if !underscoreDigits(whole) {
		return 0, false
	}
	if hasFraction && (fraction == "" || strings.Trim(fraction, "0") != "") {
		return 0, false
	}
	value, ok := new(big.Int).SetString(strings.ReplaceAll(whole, "_", ""), 10)
	if !ok {
		return 0, false
	}
	if negative {
		value.Neg(value)
	}
	switch {
	case !value.IsInt64() && value.Sign() > 0:
		return 1<<63 - 1, true
	case !value.IsInt64():
		return -1 << 63, true
	}
	return value.Int64(), true
}

// underscoreDigits is true for one or more ASCII digits in which single underscores sit between digits.
func underscoreDigits(s string) bool {
	if s == "" || s[0] == '_' || s[len(s)-1] == '_' || strings.Contains(s, "__") {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '_' {
			return false
		}
	}
	return true
}

// Params collects the path and query parameters of one request like FastAPI does: every parameter is checked and all
// the failures are reported together, in the order the parameters were asked for.
type Params struct {
	c    *gin.Context
	errs []FieldError
}

// NewParams starts the parameter checks of a request.
func NewParams(c *gin.Context) *Params { return &Params{c: c} }

// PathInt is a path parameter declared as int.
func (p *Params) PathInt(name string) int64 {
	text := p.c.Param(name)
	value, ok := ParseInt(text)
	if !ok {
		p.errs = append(p.errs, intParsing("path", name, text))
	}
	return value
}

func intParsing(where, name, input string) FieldError {
	return FieldError{
		Type: "int_parsing", Loc: []any{where, name}, Input: input,
		Msg: "Input should be a valid integer, unable to parse string as an integer",
	}
}

func (p *Params) query(name string) (string, bool) {
	values, ok := p.c.Request.URL.Query()[name]
	if !ok || len(values) == 0 {
		return "", false
	}
	return values[len(values)-1], true // Starlette keeps the last of a repeated parameter
}

// QueryInt is a query parameter declared `name: int = def`.
func (p *Params) QueryInt(name string, def int64) int64 {
	text, present := p.query(name)
	if !present {
		return def
	}
	value, ok := ParseInt(text)
	if !ok {
		p.errs = append(p.errs, intParsing("query", name, text))
		return def
	}
	return value
}

// QueryIntOptional is `name: int | None = None`.
func (p *Params) QueryIntOptional(name string) (int64, bool) {
	text, present := p.query(name)
	if !present {
		return 0, false
	}
	value, ok := ParseInt(text)
	if !ok {
		p.errs = append(p.errs, intParsing("query", name, text))
		return 0, false
	}
	return value, true
}

// QueryString is a str parameter: required (`name: str`) or optional with a default.
func (p *Params) QueryString(name string, required bool) (string, bool) {
	text, present := p.query(name)
	if !present && required {
		p.errs = append(p.errs, MissingField("query", name))
	}
	return text, present
}

// Err is the 400 for the failures so far, or nil.
func (p *Params) Err() *Error {
	if len(p.errs) == 0 {
		return nil
	}
	return Invalid(p.errs...)
}
