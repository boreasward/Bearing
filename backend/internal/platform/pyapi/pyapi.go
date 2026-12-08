// Package pyapi reproduces the HTTP conventions of the Python service that the Go services must keep byte-compatible
// in meaning: the error envelope of deps.ok_or_error, the sentence-style 400s of routes/plans.py, the FastAPI
// validation text (cut before the Python source path), integer parsing as pydantic does it, and the time format of
// datetime.isoformat. Handlers produce every error and every time string through this package.
package pyapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
)

// NotFoundCodes are the error codes that mean the object asked for does not exist; they map to 404, every other
// rejected input to 400 (deps.NOT_FOUND_CODES).
var NotFoundCodes = map[string]bool{
	"no_run": true, "no_brief": true, "no_chat": true, "unknown_plan": true, "unknown_target": true,
	"unknown_ticker": true, "unknown_call": true,
}

// Error is a request that is refused: an HTTP status and the JSON body {"error": Code[, "detail": Detail]}.
type Error struct {
	Status    int
	Code      string
	Detail    any
	HasDetail bool

	// message is the ValueError message New was given; explicit says the detail was given beside it (a ToolError).
	message  string
	explicit bool

	fields []FieldError
	// set by Passthrough
	contentType string
	raw         []byte // the failed parameters of a validation error
}

// Refusal is the error the way a tool answers it (toolsurface.dispatch): the whole message of the ValueError, and the
// detail only when the error carries one of its own.
func (e *Error) Refusal() (message string, detail any, hasDetail bool) {
	if e.message == "" {
		return e.Code, e.Detail, e.HasDetail
	}
	if !e.explicit {
		return e.message, nil, false
	}
	return e.message, e.Detail, true
}

func (e *Error) Error() string {
	if e.HasDetail {
		return fmt.Sprintf("%s: %v", e.Code, e.Detail)
	}
	return e.Code
}

// Body is the JSON object the client receives.
func (e *Error) Body() map[string]any {
	body := map[string]any{"error": e.Code}
	if e.HasDetail {
		body["detail"] = e.Detail
	}
	return body
}

// New builds an error from a Python ValueError message of the form "code" or "code: text": the part before the first
// colon (stripped) is the code, the stripped rest is the detail when it is not empty. no_run and the other missing-object
// codes are 404, anything else 400 (ok_or_error).
func New(message string) *Error {
	code, rest, _ := strings.Cut(message, ":")
	code = identity.Strip(code)
	e := &Error{Status: http.StatusBadRequest, Code: code, message: message}
	if NotFoundCodes[code] {
		e.Status = http.StatusNotFound
	}
	if text := identity.Strip(rest); text != "" {
		e.Detail, e.HasDetail = text, true
	}
	return e
}

// WithDetail is New(code) with an explicit, possibly structured, detail (a ToolError that carries one).
func WithDetail(code string, detail any) *Error {
	e := New(code)
	e.Detail, e.HasDetail, e.explicit = detail, true, true
	return e
}

// Sentence is a 400 whose whole message is the error text, with no detail: routes/plans.py's _bad
// ({"error": "invalid_argument: ..."}) and the ValueError handler of app.py ({"error": str(exc)}).
func Sentence(message string) *Error {
	return &Error{Status: http.StatusBadRequest, Code: message}
}

// Passthrough is a refusal another service has already worded: its status, content type and body as they are.
func Passthrough(status int, contentType string, body []byte) *Error {
	return &Error{Status: status, contentType: contentType, raw: body}
}

// BadArgument is routes/plans.py's and routes/retrospect.py's _bad: {"error": "invalid_argument: <message>"}.
func BadArgument(message string) *Error { return Sentence("invalid_argument: " + message) }

// Internal is what Starlette answers when a handler fails unexpectedly.
var Internal = &Error{Status: http.StatusInternalServerError, Code: "Internal Server Error"}

// Write sends status and body as the Python service does: UTF-8 JSON, indent 2, no ASCII escaping.
func Write(c *gin.Context, status int, body any) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(body); err != nil {
		c.Data(http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(Internal.Code))
		return
	}
	c.Data(status, "application/json", bytes.TrimRight(out.Bytes(), "\n"))
}

// OK is a 200 reply.
func OK(c *gin.Context, body any) { Write(c, http.StatusOK, body) }

// Fail answers err: an *Error as its status and body, anything else as Starlette's plain 500.
func Fail(c *gin.Context, err error) {
	var refused *Error
	if errors.As(err, &refused) {
		if refused.raw != nil {
			c.Data(refused.Status, refused.contentType, refused.raw)
			return
		}
		if refused.Status == http.StatusInternalServerError {
			c.Data(refused.Status, "text/plain; charset=utf-8", []byte(refused.Code))
			return
		}
		Write(c, refused.Status, refused.Body())
		return
	}
	c.Data(http.StatusInternalServerError, "text/plain; charset=utf-8", []byte(Internal.Code))
}

// FieldError is one failed parameter of a request, rendered the way FastAPI's RequestValidationError prints it.
type FieldError struct {
	Type  string // int_parsing, missing, dict_type, json_invalid
	Loc   []any  // ("query", "limit") or ("body",): strings and, for json_invalid, an integer offset
	Msg   string
	Input any // a Python-repr-able value: nil, string, json.Number, bool, []any, map[string]any, []byte
	Ctx   map[string]string
}

// Invalid is the 400 FastAPI sends for requests that fail validation. The text stops before the Python source file
// that FastAPI appends after a blank line (machine-specific; the contract snapshots stop there too).
func Invalid(errs ...FieldError) *Error {
	var text strings.Builder
	plural := "s"
	if len(errs) == 1 {
		plural = ""
	}
	fmt.Fprintf(&text, "invalid request: %d validation error%s:", len(errs), plural)
	for _, fe := range errs {
		text.WriteString("\n  " + fe.repr())
	}
	refused := Sentence(text.String())
	refused.fields = errs
	return refused
}

// Together is the one answer for the validation errors of several parts of a request, in their order; nil when none of
// them failed. A failure that is not a validation error (a body that cannot be parsed at all) is the answer by itself,
// as FastAPI raises it before validating anything.
func Together(parts ...*Error) *Error {
	var fields []FieldError
	for _, part := range parts {
		if part != nil {
			if len(part.fields) == 0 {
				return part
			}
			fields = append(fields, part.fields...)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	return Invalid(fields...)
}

func (fe FieldError) repr() string {
	loc := make([]string, len(fe.Loc))
	for i, part := range fe.Loc {
		switch v := part.(type) {
		case string:
			loc[i] = pyRepr(v)
		default:
			loc[i] = pyRepr(v)
		}
	}
	tuple := "(" + strings.Join(loc, ", ")
	if len(loc) == 1 {
		tuple += ","
	}
	tuple += ")"
	out := fmt.Sprintf("{'type': %s, 'loc': %s, 'msg': %s, 'input': %s", pyRepr(fe.Type), tuple, pyRepr(fe.Msg), pyRepr(fe.Input))
	if len(fe.Ctx) > 0 {
		parts := make([]string, 0, len(fe.Ctx))
		for key, value := range fe.Ctx { // one key in practice ("error")
			parts = append(parts, pyRepr(key)+": "+pyRepr(value))
		}
		out += ", 'ctx': {" + strings.Join(parts, ", ") + "}"
	}
	return out + "}"
}

// MissingField is FastAPI's error for a required parameter that was not sent.
func MissingField(where, name string) FieldError {
	return FieldError{Type: "missing", Loc: []any{where, name}, Msg: "Field required", Input: nil}
}

// Str is str() of a decoded JSON value.
func Str(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return pyRepr(value)
}

// Truthy is bool() of a decoded JSON value: null, false, zero and everything empty are false.
func Truthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return v != ""
	case json.Number:
		number, err := strconv.ParseFloat(v.String(), 64)
		return err != nil || number != 0
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	case Object:
		return len(v.Keys) > 0
	}
	return true
}

// pyRepr renders a decoded JSON value (or string, bytes, nil) as Python's repr would.
func pyRepr(value any) string {
	switch v := value.(type) {
	case nil:
		return "None"
	case bool:
		if v {
			return "True"
		}
		return "False"
	case string:
		return pyStringRepr(v)
	case []byte:
		return pyBytesRepr(v)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		return pyFloatRepr(v)
	case json.Number:
		text := v.String()
		if strings.ContainsAny(text, ".eE") {
			f, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return text
			}
			return pyFloatRepr(f)
		}
		if text == "-0" { // an int has no negative zero
			return "0"
		}
		return strings.TrimPrefix(text, "+")
	case []any:
		parts := make([]string, len(v))
		for i, item := range v {
			parts[i] = pyRepr(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case map[string]any:
		return pyMapRepr(v, nil)
	case Object:
		parts := make([]string, 0, len(v.Keys))
		for _, key := range v.Keys {
			parts = append(parts, pyStringRepr(key)+": "+pyRepr(v.Decoded(key)))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return pyStringRepr(fmt.Sprint(value))
}

func pyMapRepr(m map[string]any, order []string) string {
	if order == nil {
		for key := range m {
			order = append(order, key)
		}
	}
	parts := make([]string, 0, len(order))
	for _, key := range order {
		parts = append(parts, pyStringRepr(key)+": "+pyRepr(m[key]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// pyStringRepr is repr(str): single quotes unless the text has a single quote and no double quote.
func pyStringRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		quote = '"'
	}
	var out strings.Builder
	out.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote) || r == '\\':
			out.WriteByte('\\')
			out.WriteRune(r)
		case r == '\n':
			out.WriteString(`\n`)
		case r == '\r':
			out.WriteString(`\r`)
		case r == '\t':
			out.WriteString(`\t`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&out, `\x%02x`, r)
		case !unicode.IsPrint(r) && r != ' ':
			if r < 0x100 {
				fmt.Fprintf(&out, `\x%02x`, r)
			} else if r < 0x10000 {
				fmt.Fprintf(&out, `\u%04x`, r)
			} else {
				fmt.Fprintf(&out, `\U%08x`, r)
			}
		default:
			out.WriteRune(r)
		}
	}
	out.WriteByte(quote)
	return out.String()
}

// pyBytesRepr is repr(bytes): quoted like a str, but every byte outside printable ASCII is escaped.
func pyBytesRepr(b []byte) string {
	quote := byte('\'')
	if bytes.IndexByte(b, '\'') >= 0 && bytes.IndexByte(b, '"') < 0 {
		quote = '"'
	}
	out := []byte{'b', quote}
	for _, c := range b {
		switch {
		case c == quote || c == '\\':
			out = append(out, '\\', c)
		case c == '\n':
			out = append(out, `\n`...)
		case c == '\r':
			out = append(out, `\r`...)
		case c == '\t':
			out = append(out, `\t`...)
		case c < 0x20 || c >= 0x7f:
			out = fmt.Appendf(out, `\x%02x`, c)
		default:
			out = append(out, c)
		}
	}
	return string(append(out, quote))
}

// pyFloatRepr is repr(float): the shortest digits that round-trip, in positional form when the decimal point lies
// within 16 digits to the right or 4 to the left of the first digit, otherwise in scientific form.
func pyFloatRepr(f float64) string {
	switch {
	case math.IsNaN(f):
		return "nan"
	case math.IsInf(f, 1):
		return "inf"
	case math.IsInf(f, -1):
		return "-inf"
	case f == 0:
		if math.Signbit(f) {
			return "-0.0"
		}
		return "0.0"
	}
	sci := strconv.FormatFloat(math.Abs(f), 'e', -1, 64) // d.ddde±XX
	mantissa, exponent, _ := strings.Cut(sci, "e")
	exp, _ := strconv.Atoi(exponent)
	digits := strings.Replace(mantissa, ".", "", 1)
	sign := ""
	if f < 0 {
		sign = "-"
	}
	decpt := exp + 1
	if decpt > 16 || decpt < -3 {
		out := digits[:1]
		if len(digits) > 1 {
			out += "." + digits[1:]
		}
		expSign := "+"
		if exp < 0 {
			expSign, exp = "-", -exp
		}
		return fmt.Sprintf("%s%se%s%02d", sign, out, expSign, exp)
	}
	switch {
	case decpt <= 0:
		return sign + "0." + strings.Repeat("0", -decpt) + digits
	case decpt >= len(digits):
		return sign + digits + strings.Repeat("0", decpt-len(digits)) + ".0"
	default:
		return sign + digits[:decpt] + "." + digits[decpt:]
	}
}
