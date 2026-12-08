package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/boreasward/Bearing/backend/internal/agent/mcp"
	portfolioclient "github.com/boreasward/Bearing/backend/internal/clients/portfolio"
	researchclient "github.com/boreasward/Bearing/backend/internal/clients/research"
	"github.com/boreasward/Bearing/backend/internal/domain/basis"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

// runMCP is `agent mcp`, the tool surface over stdio for one trading session and one mode (toolsurface/__main__.py).
// Its settings come from the process environment and --env-file only: the repository's .env is not read. The exit code
// is 2 for bad arguments, as argparse answers, and 1 when it cannot start.
func runMCP(ctx context.Context, args []string, in io.Reader, out, errOut io.Writer) int {
	flags := flag.NewFlagSet("agent mcp", flag.ContinueOnError)
	flags.SetOutput(errOut)
	session := flags.String("session", "", "交易日 YYYY-MM-DD（所有读工具的数据边界）")
	mode := flags.String("mode", "", "brief（简报）或 chat（对话）")
	agentSession := flags.String("agent-session", "", "会话编号，写进每次工具调用记录")
	envFile := flags.String("env-file", "", "数据库连接所在的环境文件；不指定则用进程环境里的连接串")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	fail := func(code int, format string, a ...any) int {
		fmt.Fprintf(errOut, "agent mcp: "+format+"\n", a...)
		return code
	}
	if flags.NArg() > 0 {
		return fail(2, "unrecognized arguments: %v", flags.Args())
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for _, name := range []string{"session", "mode", "agent-session"} {
		if !given[name] {
			return fail(2, "the following arguments are required: --%s", name)
		}
	}
	if *mode != "brief" && *mode != "chat" {
		return fail(2, "argument --mode: invalid choice: %q (choose from brief, chat)", *mode)
	}
	day, err := time.Parse(time.DateOnly, *session)
	if err != nil {
		if day, err = time.Parse("20060102", *session); err != nil {
			return fail(2, "--session 需为 YYYY-MM-DD：%s", *session)
		}
	}

	if *envFile == "" {
		*envFile = os.DevNull // not the repository's .env
	}
	cfg, err := config.Load(*envFile)
	if err != nil {
		return fail(1, "%v", err)
	}
	if cfg.DatabaseURL == "" {
		return fail(1, "INVESTMENT_ASSISTANT_DATABASE_URL is not set")
	}
	assistant, err := config.LoadAssistant(cfg.AssistantConfigPath)
	if err != nil {
		return fail(1, "%v", err)
	}
	conn, err := db.Open(cfg.DatabaseURL)
	if err != nil {
		return fail(1, "open the database: %v", err)
	}
	if pool, err := conn.DB(); err == nil {
		defer pool.Close()
	}
	surface := &mcp.Dispatcher{
		DB: conn, Portfolio: portfolioclient.New("http://"+cfg.PortfolioAddr, nil),
		Research: researchclient.New("http://"+cfg.ResearchAddr, nil),
	}
	if root, err := config.RepoRoot(); err == nil {
		surface.KnowledgeDir = filepath.Join(root, "docs", "knowledge")
	}
	// the day and the data cutoff are fixed for as long as the process runs
	env := mcp.ToolEnv{Session: basis.DateOf(day), CutoffAt: time.Now().UTC(), Mode: *mode, AgentSession: *agentSession,
		Cfg: assistant}
	if err := mcp.Serve(ctx, surface, env, in, out); err != nil {
		return fail(1, "%v", err)
	}
	return 0
}
