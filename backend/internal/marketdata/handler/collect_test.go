package handler_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"

	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/handler"
	"github.com/boreasward/Bearing/backend/internal/marketdata/model"
)

type service struct {
	err     error
	seen    []any
	context context.Context
}

func (s *service) Collect(ctx context.Context, run collect.Run, scope string, families []string,
	facts collect.TargetFacts, explicit []string) ([]model.FetchRun, collect.WriteStatus, error) {
	s.seen, s.context = []any{run, scope, families, facts, explicit}, ctx
	day := time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)
	return []model.FetchRun{{ID: 7, Family: "bars", Job: "v3", Scope: scope, Session: &day, Status: "ok",
		StartedAt: day, FinishedAt: day}}, collect.WriteStatus{Written: 1}, s.err
}

func (s *service) BacktestBars(_ context.Context, ticker string, start, end time.Time) (collect.BarRows, error) {
	s.seen = []any{ticker, start, end}
	six := decimal.RequireFromString("1.500000")
	return collect.BarRows{Rows: []model.Bar{{Date: end, Open: six, High: six, Low: six, Close: six, AdjClose: six,
		Volume: 10, SplitFactor: decimal.NewFromInt(1)}}, Skipped: []time.Time{start}}, s.err
}

func (s *service) BacktestSectors(_ context.Context, tickers []string, now time.Time) (collect.Sectors, error) {
	s.seen = []any{tickers, now}
	return collect.Sectors{Added: []string{"NVDA"}, Groups: map[string]string{"NVDA": "半导体"},
		Failed: map[string]string{}}, s.err
}

func post(t *testing.T, s *service, path, body string) (int, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	handler.Register(engine, s)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	return recorder.Code, recorder.Body.String()
}

const request = `{"families": ["bars"], "scope": "daily", "trigger": "manual_batch", "run_id": "v3-x",
 "session": "2026-12-04", "now": "2026-12-05T01:00:00Z", "facts": {"pool": ["NVDA"]}}`

func TestCollect(t *testing.T) {
	s := &service{}
	status, body := post(t, s, "/internal/collect", request)
	if status != 200 || !strings.Contains(body, `"family":"bars"`) || !strings.Contains(body, `"session":"2026-12-04"`) ||
		!strings.Contains(body, `"write_status":{"written":1,"error":null}`) {
		t.Errorf("%d %s", status, body)
	}
	run := s.seen[0].(collect.Run)
	if run.RunID != "v3-x" || run.Trigger != "manual_batch" || run.Session.Format(time.DateOnly) != "2026-12-04" ||
		run.Now.Hour() != 1 || s.seen[3].(collect.TargetFacts).Pool[0] != "NVDA" {
		t.Errorf("seen %+v", s.seen)
	}
	// the collection finishes and records its runs even if the caller goes away
	if s.context.Done() != nil {
		t.Error("the collection is cancelled with the request")
	}
}

func TestRefusedRequests(t *testing.T) {
	for _, body := range []string{
		`{`, `{}`,
		strings.Replace(request, `["bars"]`, `[]`, 1),
		strings.Replace(request, `"daily"`, `"weekly"`, 1),
		strings.Replace(request, `"2026-12-04"`, `"4 Dec"`, 1),
		strings.Replace(request, `"v3-x"`, `""`, 1),
		strings.Replace(request, `, "facts": {"pool": ["NVDA"]}`, ``, 1),
	} {
		s := &service{}
		status, answer := post(t, s, "/internal/collect", body)
		if status != 400 || !strings.Contains(answer, `"error":"invalid_request"`) || s.seen != nil {
			t.Errorf("%s: %d %s", body, status, answer)
		}
	}
}

func TestErrorBodies(t *testing.T) {
	for _, c := range []struct {
		path, body string
		err        error
		status     int
		want       string
	}{
		{"/internal/collect", request, &collect.UnavailableError{Reason: "数据库不可达"}, 503,
			`{"error":"database_unavailable","message":"数据库不可达"}`},
		{"/internal/collect", request, &collect.InvalidError{Reason: "未知数据族：x"}, 400,
			`{"error":"invalid_request","message":"未知数据族：x"}`},
		{"/internal/collect", request, errors.New("boom"), 500, `{"error":"internal","message":"boom"}`},
		{"/internal/backtest/bars", `{"ticker": "NVDA", "start": "2014-07-01", "end": "2026-12-04"}`,
			errors.New("no usable bars for NVDA"), 502, `{"error":"fetch_failed","message":"no usable bars for NVDA"}`},
		{"/internal/backtest/sectors", `{"tickers": ["NVDA"], "now": "2026-12-05T01:00:00Z"}`,
			&collect.UnavailableError{Reason: "数据库不可达"}, 503,
			`{"error":"database_unavailable","message":"数据库不可达"}`},
		{"/internal/backtest/bars", `{"ticker": "NVDA", "start": "x", "end": "2026-12-04"}`, nil, 400, ""},
		{"/internal/backtest/sectors", `{"tickers": ["NVDA"]}`, nil, 400, ""},
	} {
		status, body := post(t, &service{err: c.err}, c.path, c.body)
		if status != c.status || c.want != "" && body != c.want {
			t.Errorf("%s %v: %d %s", c.path, c.err, status, body)
		}
	}
}

func TestBacktestAnswers(t *testing.T) {
	_, body := post(t, &service{}, "/internal/backtest/bars", `{"ticker": "NVDA", "start": "2014-07-01", "end": "2026-12-04"}`)
	want := `{"bars":[{"date":"2026-12-04","open":"1.500000","high":"1.500000","low":"1.500000","close":"1.500000",` +
		`"adj_close":"1.500000","volume":10,"split_factor":"1"}],"skipped":["2014-07-01"]}`
	if body != want {
		t.Errorf("bars: %s", body)
	}
	_, body = post(t, &service{}, "/internal/backtest/sectors", `{"tickers": ["NVDA"], "now": "2026-12-05T01:00:00Z"}`)
	if want := `{"added":["NVDA"],"groups":{"NVDA":"半导体"},"failed":{}}`; body != want {
		t.Errorf("sectors: %s", body)
	}
}
