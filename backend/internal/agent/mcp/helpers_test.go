package mcp_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/agent/mcp"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/contracttest"
	"github.com/boreasward/Bearing/backend/internal/portfolio"
	"github.com/boreasward/Bearing/backend/internal/research"
)

func repoFile(t *testing.T, parts ...string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{contracttest.Root(t)}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decode[T any](t *testing.T, data []byte) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// surface is the tool surface over a database, with the portfolio and research services beside it.
type surface struct {
	t    *testing.T
	conn *gorm.DB
	d    *mcp.Dispatcher
}

func newSurface(t *testing.T, conn *gorm.DB) *surface {
	t.Helper()
	now := func() time.Time { return contracttest.SeedNow }
	assistant := func() (config.Assistant, error) { return config.DefaultAssistant(), nil }
	owner := httptest.NewServer(portfolio.New(portfolio.Deps{DB: conn, Now: now, Assistant: assistant}))
	t.Cleanup(owner.Close)
	plans := portfolioclient.New(owner.URL, nil)
	facts := httptest.NewServer(research.New(research.Deps{DB: conn, Now: now, Assistant: assistant, Portfolio: plans}))
	t.Cleanup(facts.Close)
	return &surface{t: t, conn: conn, d: &mcp.Dispatcher{
		DB: conn, Portfolio: plans, Research: researchclient.New(facts.URL, nil),
		KnowledgeDir: filepath.Join(contracttest.Root(t), "docs", "knowledge"),
	}}
}

// env is the session the tool surface materials were taken in.
func env(mode, agentSession string) mcp.ToolEnv {
	day, err := time.Parse(time.DateOnly, "2026-11-04")
	if err != nil {
		panic(err)
	}
	return mcp.ToolEnv{Session: basis.DateOf(day), CutoffAt: contracttest.SeedNow, Mode: mode, AgentSession: agentSession,
		Cfg: config.DefaultAssistant()}
}

type envelope struct {
	Ref    string          `json:"ref"`
	Data   json.RawMessage `json:"data"`
	Error  string          `json:"error"`
	Detail json.RawMessage `json:"detail"`
}

func (s *surface) call(e mcp.ToolEnv, name, args string) envelope {
	s.t.Helper()
	encoded, err := json.Marshal(s.d.Call(context.Background(), e, name, json.RawMessage(args)))
	if err != nil {
		s.t.Fatal(err)
	}
	return decode[envelope](s.t, encoded)
}

type record struct {
	Seq          int
	Tool         string
	Args         string
	Result       string
	ResultSha256 *string
	Error        *string
	Truncated    bool
}

func (s *surface) records(agentSession string) []record {
	s.t.Helper()
	var out []record
	if err := s.conn.Raw("SELECT seq, tool, args::text AS args, result::text AS result, result_sha256, error, truncated "+
		"FROM v3_tool_calls WHERE agent_session = ? ORDER BY seq", agentSession).Scan(&out).Error; err != nil {
		s.t.Fatal(err)
	}
	return out
}
