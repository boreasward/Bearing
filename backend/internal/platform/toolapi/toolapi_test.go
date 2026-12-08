package toolapi_test

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/boreasward/Bearing/backend/internal/platform/pyapi"
	"github.com/boreasward/Bearing/backend/internal/platform/toolapi"
)

func TestCallMapsTheAnswers(t *testing.T) {
	replies := map[string]string{
		"ok":      `{"data":{"a":1.50,"b":99.0}}`,
		"null":    `{"data":null}`,
		"refused": `{"error":"stop_mismatch: 挂单价需等于当前止损 96.000000"}`,
		"detail":  `{"error":"active_plan_exists: 该股票已有有效计划","detail":{"id":4}}`,
	}
	var path, sent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		path, sent = r.Method+" "+r.URL.Path, string(body)
		_, _ = io.WriteString(w, replies[strings.TrimPrefix(r.URL.Path, "/internal/tools/")])
	}))
	defer server.Close()
	request := toolapi.Request{
		Ctx:  toolapi.Ctx{Session: "2026-11-04", CutoffAt: "2026-11-05T03:30:00Z", Mode: "chat", Origin: "chat", AgentSession: "a1", KnownRefs: []string{"call:1"}},
		Args: json.RawMessage(`{"ticker":"MSFT"}`),
	}
	want := map[string]string{
		"ok":      `{"data":{"a":1.50,"b":99.0}}`,
		"null":    `{"data":null}`,
		"refused": `{"error":"stop_mismatch: 挂单价需等于当前止损 96.000000"}`,
		"detail":  `{"error":"active_plan_exists: 该股票已有有效计划","detail":{"id":4}}`,
	}
	for name, expected := range want {
		result, err := toolapi.Call(context.Background(), nil, server.URL+"/", name, request)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != expected {
			t.Errorf("%s: got %s, want %s", name, got, expected)
		}
	}
	if path[:len("POST /internal/tools/")] != "POST /internal/tools/" {
		t.Errorf("request line %q", path)
	}
	const body = `{"ctx":{"session":"2026-11-04","cutoff_at":"2026-11-05T03:30:00Z","mode":"chat","origin":"chat",` +
		`"agent_session":"a1","known_refs":["call:1"]},"args":{"ticker":"MSFT"}}`
	if sent != body {
		t.Errorf("sent %s", sent)
	}
}

func TestCallUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/tools/boom":
			w.WriteHeader(http.StatusInternalServerError)
		case "/internal/tools/down":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = io.WriteString(w, `{"error":"unavailable"}`)
		case "/internal/tools/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":"unknown_tool"}`)
		case "/internal/tools/garbage":
			_, _ = io.WriteString(w, "<html>")
		case "/internal/tools/slow":
			time.Sleep(200 * time.Millisecond)
		}
	}))
	defer server.Close()
	for _, name := range []string{"boom", "down", "missing", "garbage", "slow"} {
		_, err := toolapi.Call(context.Background(), &http.Client{Timeout: 50 * time.Millisecond}, server.URL, name, toolapi.Request{})
		if !errors.Is(err, toolapi.ErrUnavailable) {
			t.Errorf("%s: err %v, want ErrUnavailable", name, err)
		}
	}
	if _, err := toolapi.Call(context.Background(), nil, "http://127.0.0.1:1", "x", toolapi.Request{}); !errors.Is(err, toolapi.ErrUnavailable) {
		t.Errorf("connection refused: err %v, want ErrUnavailable", err)
	}
}

func answer(data any, err error) (int, string) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	toolapi.Answer(c, data, err)
	var compact map[string]any
	decoder := json.NewDecoder(recorder.Body)
	decoder.UseNumber()
	_ = decoder.Decode(&compact)
	out, _ := json.Marshal(compact)
	return recorder.Code, string(out)
}

func TestAnswer(t *testing.T) {
	long := strings.Repeat("错", 300)
	for _, tc := range []struct {
		name   string
		data   any
		err    error
		status int
		body   string
	}{
		{"data", map[string]int{"n": 1}, nil, 200, `{"data":{"n":1}}`},
		{"null data", nil, nil, 200, `{"data":null}`},
		{"a float keeps its point", map[string]any{"f": 99.0}, nil, 200, `{"data":{"f":99.0}}`},
		{"a ValueError keeps its whole message", nil, pyapi.New("stop_mismatch: 挂单价需等于当前止损 96.000000"), 200,
			`{"error":"stop_mismatch: 挂单价需等于当前止损 96.000000"}`},
		{"a missing object is still 200", nil, pyapi.New("unknown_plan"), 200, `{"error":"unknown_plan"}`},
		{"a ToolError keeps its detail", nil, pyapi.WithDetail("active_plan_exists: 该股票已有有效计划", map[string]int{"id": 4}), 200,
			`{"detail":{"id":4},"error":"active_plan_exists: 该股票已有有效计划"}`},
		{"any other failure", nil, errors.New(long), 200, `{"error":"invalid_argument: ` + strings.Repeat("错", 200) + `"}`},
		{"connection refused", nil, fmt.Errorf("query: %w", &net.OpError{Op: "dial", Err: errors.New("refused")}), 503, `{"error":"unavailable"}`},
		{"server shutting down", nil, &pgconn.PgError{Code: "57P01"}, 503, `{"error":"unavailable"}`},
		{"schema not ready", nil, &pgconn.PgError{Code: "42P01"}, 503, `{"error":"unavailable"}`},
		{"bad connection", nil, driver.ErrBadConn, 503, `{"error":"unavailable"}`},
		{"another service is gone", nil, fmt.Errorf("plans: %w", toolapi.ErrUnavailable), 503, `{"error":"unavailable"}`},
		// str() of a psycopg error: what libpq reports, without the severity and the SQLSTATE pgx adds
		{"a constraint is not an outage", nil, &pgconn.PgError{Code: "23505", Severity: "ERROR", Message: "duplicate"}, 200,
			`{"error":"invalid_argument: duplicate"}`},
		{"a database error with its detail", nil,
			fmt.Errorf("insert: %w", &pgconn.PgError{Code: "22003", Severity: "ERROR", Message: "数字字段溢出", Detail: "精度为18."}), 200,
			`{"error":"invalid_argument: 数字字段溢出\nDETAIL:  精度为18."}`},
		{"detail, hint and context", nil,
			&pgconn.PgError{Code: "P0001", Message: "m", Detail: "d", Hint: "h", Where: "w"}, 200,
			`{"error":"invalid_argument: m\nDETAIL:  d\nHINT:  h\nCONTEXT:  w"}`},
		{"a NUL byte, which psycopg refuses itself", nil,
			&pgconn.PgError{Code: "22021", Message: `invalid byte sequence for encoding "UTF8": 0x00`}, 200,
			`{"error":"invalid_argument: PostgreSQL text fields cannot contain NUL (0x00) bytes"}`},
	} {
		status, body := answer(tc.data, tc.err)
		if status != tc.status || body != tc.body {
			t.Errorf("%s: %d %s, want %d %s", tc.name, status, body, tc.status, tc.body)
		}
	}
}

func TestParseRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	parse := func(body string) (toolapi.Bound, error) {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/internal/tools/x", strings.NewReader(body))
		return toolapi.ParseRequest(c)
	}
	bound, err := parse(`{"ctx":{"session":"2026-11-04","cutoff_at":"2026-11-05T03:30:00Z","mode":"brief","origin":"brief",` +
		`"agent_session":"a1","known_refs":["call:2"]},"args":{"price":1.50}}`)
	if err != nil {
		t.Fatal(err)
	}
	if bound.Session.String() != "2026-11-04" || !bound.CutoffAt.Equal(time.Date(2026, 11, 5, 3, 30, 0, 0, time.UTC)) ||
		bound.Mode != "brief" || bound.Origin != "brief" || bound.AgentSession != "a1" || bound.KnownRefs[0] != "call:2" ||
		string(bound.Args.Raw("price")) != "1.50" {
		t.Errorf("bound %+v", bound)
	}
	if empty, err := parse(`{"ctx":{"session":"2026-11-04","cutoff_at":"2026-11-05T03:30:00Z","mode":"chat"}}`); err != nil || len(empty.Args.Keys) != 0 {
		t.Errorf("no args: %v %v", empty.Args.Keys, err)
	}
	for _, body := range []string{`[]`, `{"ctx":{"session":"x","cutoff_at":"2026-11-05T03:30:00Z"}}`,
		`{"ctx":{"session":"2026-11-04","cutoff_at":"now"}}`,
		`{"ctx":{"session":"2026-11-04","cutoff_at":"2026-11-05T03:30:00Z"},"args":[1]}`} {
		if _, err := parse(body); err == nil {
			t.Errorf("%s: accepted", body)
		}
	}
}
