// Package toolapi is the internal tool protocol between the agent service (the caller) and the services that own the
// data a tool reads or writes: POST /internal/tools/{name} with the context of the agent session and the tool's
// arguments. A business refusal is part of the answer (200), only an outage is not.
package toolapi

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/domain/pyjson"
	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
)

// Ctx is what a tool call is bound to (toolsurface.env.ToolEnv).
type Ctx struct {
	Session      string   `json:"session"`   // YYYY-MM-DD
	CutoffAt     string   `json:"cutoff_at"` // RFC 3339 UTC, fixed when the tool process starts
	Mode         string   `json:"mode"`      // "brief" | "chat"
	Origin       string   `json:"origin"`
	AgentSession string   `json:"agent_session"`
	KnownRefs    []string `json:"known_refs"` // the citation ids this agent session has so far
}

// Request is the body of a tool request.
type Request struct {
	Ctx  Ctx             `json:"ctx"`
	Args json.RawMessage `json:"args"`
}

// Result is the answer: the data, or the refusal.
type Result struct {
	Data   json.RawMessage `json:"data,omitempty"`
	Error  string          `json:"error,omitempty"`
	Detail json.RawMessage `json:"detail,omitempty"`
}

// ErrUnavailable is a call that got no usable answer: no connection, a timeout, a status other than 200.
var ErrUnavailable = errors.New("unavailable")

// Call asks the service at base to run the tool. hc may be nil.
func Call(ctx context.Context, hc *http.Client, base, name string, req Request) (Result, error) {
	if hc == nil {
		hc = http.DefaultClient // no limit of its own: ctx bounds the call
	}
	var body bytes.Buffer
	encoder := json.NewEncoder(&body)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(req); err != nil {
		return Result{}, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		strings.TrimRight(base, "/")+"/internal/tools/"+name, bytes.NewReader(bytes.TrimRight(body.Bytes(), "\n")))
	if err != nil {
		return Result{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := hc.Do(request)
	if err != nil {
		return Result{}, fmt.Errorf("tool %s: %w (%w)", name, ErrUnavailable, err)
	}
	defer response.Body.Close()
	answered, err := io.ReadAll(response.Body)
	if err != nil {
		return Result{}, fmt.Errorf("tool %s: %w (%w)", name, ErrUnavailable, err)
	}
	if response.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("tool %s: %w (answered %d: %.200s)", name, ErrUnavailable, response.StatusCode, answered)
	}
	var result Result
	if err := json.Unmarshal(answered, &result); err != nil {
		return Result{}, fmt.Errorf("tool %s: %w (%w)", name, ErrUnavailable, err)
	}
	// the answer is indented; the values are passed on compact
	for _, part := range []*json.RawMessage{&result.Data, &result.Detail} {
		if len(*part) > 0 {
			var compact bytes.Buffer
			if err := json.Compact(&compact, *part); err != nil {
				return Result{}, fmt.Errorf("tool %s: %w (%w)", name, ErrUnavailable, err)
			}
			*part = compact.Bytes()
		}
	}
	return result, nil
}

// Bound is a request as the serving side reads it.
type Bound struct {
	Session      basis.Date
	CutoffAt     time.Time
	Mode         string
	Origin       string
	AgentSession string
	KnownRefs    []string
	Args         pyapi.Object
}

// ParseRequest reads the body of a tool request. The error is the 400 to answer with.
func ParseRequest(c *gin.Context) (Bound, error) {
	var request Request
	if err := json.NewDecoder(c.Request.Body).Decode(&request); err != nil {
		return Bound{}, pyapi.BadArgument("the body must be {ctx, args}")
	}
	session, refused := pyapi.ParseDate(request.Ctx.Session)
	if refused != nil {
		return Bound{}, pyapi.BadArgument("ctx.session must be YYYY-MM-DD")
	}
	cutoff, err := time.Parse(time.RFC3339Nano, request.Ctx.CutoffAt)
	if err != nil {
		return Bound{}, pyapi.BadArgument("ctx.cutoff_at must be RFC 3339")
	}
	args := pyapi.Object{}
	if trimmed := bytes.TrimSpace(request.Args); len(trimmed) > 0 && string(trimmed) != "null" {
		var failed *pyapi.Error
		if args, failed = pyapi.ParseObject(trimmed); failed != nil {
			return Bound{}, pyapi.BadArgument("args must be an object")
		}
	}
	return Bound{
		Session: session, CutoffAt: cutoff.UTC(), Mode: request.Ctx.Mode, Origin: request.Ctx.Origin,
		AgentSession: request.Ctx.AgentSession, KnownRefs: request.Ctx.KnownRefs, Args: args,
	}, nil
}

// Answer writes what a tool came to, as dispatch.call words it: the data; a refusal with the message of the error; a
// database or a service that cannot be reached (core_tx.Unavailable, ErrUnavailable) as 503; anything else as
// invalid_argument with its first 200 characters.
func Answer(c *gin.Context, data any, err error) {
	if err == nil {
		// Python writes the data: a float keeps its point, which the hash of a tool result depends on
		var text string
		if text, err = pyjson.Dumps(data); err == nil {
			err = pyapi.Encodable(text) // an answer that quotes a lone surrogate cannot be written
		}
		if err == nil {
			pyapi.OK(c, struct {
				Data json.RawMessage `json:"data"`
			}{json.RawMessage(text)})
			return
		}
	}
	var refused *pyapi.Error
	switch {
	case errors.As(err, &refused):
		message, detail, has := refused.Refusal()
		body := map[string]any{"error": message}
		if has {
			body["detail"] = detail
		}
		pyapi.OK(c, body)
	case Unavailable(err):
		pyapi.Write(c, http.StatusServiceUnavailable, map[string]any{"error": "unavailable"})
	default:
		pyapi.OK(c, map[string]any{"error": Failure(err)})
	}
}

// Failure is how dispatch.call words an error that is neither a refusal nor an outage: invalid_argument and the first
// 200 characters of str(exc). For a database error that is what psycopg says: what the server reported, without the
// severity and SQLSTATE of pgx's own wording and without whatever the Go side wrapped around it.
func Failure(err error) string {
	text := []rune(Words(err))
	return "invalid_argument: " + string(text[:min(len(text), 200)])
}

// Words is str(exc) of the error: for one of the database, what psycopg says.
func Words(err error) string {
	var server *pgconn.PgError
	if errors.As(err, &server) {
		return psycopgMessage(server)
	}
	return err.Error()
}

func psycopgMessage(e *pgconn.PgError) string {
	// psycopg refuses a NUL byte before sending it; pgx leaves that to the server
	if e.Code == "22021" && strings.HasSuffix(e.Message, "0x00") {
		return "PostgreSQL text fields cannot contain NUL (0x00) bytes"
	}
	message := e.Message
	for _, part := range []struct{ label, text string }{{"DETAIL", e.Detail}, {"HINT", e.Hint}, {"CONTEXT", e.Where}} {
		if part.text != "" {
			message += "\n" + part.label + ":  " + part.text
		}
	}
	return message
}

// unavailable reports a database that is not there or not ready: what psycopg raises as OperationalError, and a
// schema without the tables.
func databaseDown(err error) bool {
	var server *pgconn.PgError
	if errors.As(err, &server) {
		if len(server.Code) != 5 {
			return false
		}
		switch server.Code[:2] {
		case "08", "40", "53", "57", "58":
			return true
		}
		return server.Code == "42P01" // undefined_table
	}
	var network net.Error
	var connect *pgconn.ConnectError
	return errors.As(err, &network) || errors.As(err, &connect) || errors.Is(err, driver.ErrBadConn) ||
		errors.Is(err, sql.ErrConnDone) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Unavailable reports whether err says that the database or another service could not be reached.
func Unavailable(err error) bool { return errors.Is(err, ErrUnavailable) || databaseDown(err) }

// TimedOut reports whether a call went out and no answer came in time, so what it asked for may well have been done.
// A connection that was never made is not that.
func TimedOut(err error) bool {
	var operation *net.OpError
	if errors.As(err, &operation) && operation.Op == "dial" {
		return false
	}
	var slow net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &slow) && slow.Timeout()
}
