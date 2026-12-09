package main

// `ia collect-parity`: the same sample of stocks and the same session collected by Python and by Go, each into its own
// throwaway database, then compared row by row (internal/marketdata/collectparity). It only reads public sources.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/marketdata"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collect"
	"github.com/boreasward/Bearing/backend/internal/marketdata/collectparity"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/nasdaq"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/httpx"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
)

const (
	defaultServer = "postgresql://test@127.0.0.1:" + disposablePort + "/workbench_test_p3"
	paritySample  = "NVDA,AAPL,KO,ARM"
	parityTrigger = "manual_batch"
)

// parityPlan is one comparison.
type parityPlan struct {
	server       disposableServer
	session, now time.Time
	tickers      []string // the sample: watchlist and stock range of both sides
	barTickers   []string // the benchmark, the sector ETFs and the sample
	families     []string // the daily families, in their order
	texts        bool     // also fetch the SEC filing texts
	offline      map[string]string
	python, out  string
	credentials  config.Credentials
}

// paritySide is one implementation's own database and directories.
type paritySide struct {
	name, url, config, filings, dir string
}

// collectOnce collects into one side and returns what it saw outside the database.
type collectOnce func(context.Context, parityPlan, paritySide) (collectparity.Side, error)

type parityResult struct {
	differences int
	report      string
}

func parityDatabase(ctx context.Context, plan parityPlan, root string, side *paritySide) (func() error, error) {
	url, drop, err := plan.server.Create(ctx, plan.server.Own("cmp_"+side.name))
	if err != nil {
		return nil, err
	}
	side.url = url
	conn, err := db.Open(url)
	if err != nil {
		return drop, err
	}
	defer closeConn(conn)
	if _, err := db.Migrate(conn, filepath.Join(root, "backend", "migrations"), false); err != nil {
		return drop, err
	}
	for _, ticker := range plan.tickers {
		if err := conn.Exec("INSERT INTO watchlist_items (ticker) VALUES (?)", ticker).Error; err != nil {
			return drop, err
		}
	}
	return drop, nil
}

// runParity creates the two databases, collects into each, compares and drops them.
func runParity(ctx context.Context, plan parityPlan, python, golang collectOnce) (result parityResult, failure error) {
	root, err := config.RepoRoot()
	if err != nil {
		return result, err
	}
	out, err := filepath.Abs(plan.out)
	if err != nil {
		return result, err
	}
	random := make([]byte, 3)
	if _, err := rand.Read(random); err != nil {
		return result, err
	}
	// a folder of its own, so nothing of an earlier run is overwritten
	run := filepath.Join(out, plan.session.Format(time.DateOnly)+"-"+hex.EncodeToString(random))
	input := collectparity.Input{Tickers: plan.tickers, BarTickers: plan.barTickers, Families: plan.families,
		Offline: plan.offline}
	if plan.texts {
		input.Families = append(slices.Clone(input.Families), "sec_text")
	}
	for _, each := range []struct {
		name    string
		collect collectOnce
		into    *collectparity.Side
	}{{"py", python, &input.Python}, {"go", golang, &input.Go}} {
		side := paritySide{name: each.name, dir: filepath.Join(run, each.name)}
		side.filings, side.config = filepath.Join(side.dir, "filings"), filepath.Join(side.dir, "assistant.json")
		if err := os.MkdirAll(side.filings, 0o700); err != nil {
			return result, err
		}
		settings, err := json.Marshal(map[string]any{
			"v3":      map[string]any{"collect_workers": 2, "sec_workers": 1}, // gentle on the sources
			"filings": map[string]any{"output_dir": side.filings},
		})
		if err != nil {
			return result, err
		}
		if err := os.WriteFile(side.config, settings, 0o600); err != nil {
			return result, err
		}
		drop, err := parityDatabase(ctx, plan, root, &side)
		if drop != nil {
			defer dropOwn(&failure, plan.server.Own("cmp_"+side.name), drop)
		}
		if err != nil {
			return result, err
		}
		found, err := each.collect(ctx, plan, side)
		if err != nil {
			return result, fmt.Errorf("%s 一侧采集失败：%w", each.name, err)
		}
		conn, err := db.Open(side.url)
		if err != nil {
			return result, err
		}
		found.Rows, err = collectparity.Read(conn, side.filings)
		closeConn(conn)
		if err != nil {
			return result, err
		}
		*each.into = found
	}
	sections := collectparity.Sections(input)
	result.differences = collectparity.Differences(sections)
	result.report = filepath.Join(run, "report.md")
	report := collectparity.Render("采集对照 "+plan.session.Format(time.DateOnly), []string{
		"股票样本：" + strings.Join(plan.tickers, "、") + "（日线另含基准与行业 ETF，共 " +
			fmt.Sprint(len(plan.barTickers)) + " 只）",
		"两边共用的采集时刻：" + plan.now.Format(time.RFC3339),
		"采集的数据族：" + strings.Join(input.Families, "、"),
	}, sections)
	return result, os.WriteFile(result.report, []byte(report), 0o600)
}

// pythonParity runs scripts/shadow/py_collect.py against the side's database.
func pythonParity(ctx context.Context, plan parityPlan, side paritySide) (collectparity.Side, error) {
	var out collectparity.Side
	root, err := config.RepoRoot()
	if err != nil {
		return out, err
	}
	answer := filepath.Join(side.dir, "answer.json")
	command := exec.CommandContext(ctx, plan.python, filepath.Join(root, "scripts", "shadow", "py_collect.py"),
		"--session", plan.session.Format(time.DateOnly), "--now", plan.now.Format(time.RFC3339Nano),
		"--tickers", strings.Join(plan.tickers, ","), "--families", strings.Join(plan.families, ","),
		"--texts="+fmt.Sprint(plan.texts), "--out", answer)
	command.Dir = root
	command.Env = childEnv(map[string]string{
		"INVESTMENT_ASSISTANT_DATABASE_URL": side.url,
		"INVESTMENT_ASSISTANT_CONFIG":       side.config,
		"INVESTMENT_ASSISTANT_RUNTIME_BASE": side.dir,
		"PYTHONPATH":                        root,
		"FRED_API_KEY":                      plan.credentials.FREDAPIKey,
		"SEC_USER_AGENT":                    plan.credentials.SECUserAgent,
	})
	command.Stdout, command.Stderr = os.Stderr, os.Stderr
	if err := command.Run(); err != nil {
		return out, fmt.Errorf("py_collect.py：%w", err)
	}
	data, err := os.ReadFile(answer)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(data, &out)
}

// goParity collects in this process through the same service marketdata runs.
func goParity(ctx context.Context, plan parityPlan, side paritySide) (collectparity.Side, error) {
	var out collectparity.Side
	root, err := config.RepoRoot()
	if err != nil {
		return out, err
	}
	assistant, err := config.LoadAssistant(side.config)
	if err != nil {
		return out, err
	}
	service, closeSources, err := marketdata.NewService(config.Config{DatabaseURL: side.url},
		func() (config.Assistant, config.Credentials, error) { return assistant, plan.credentials, nil })
	if err != nil {
		return out, err
	}
	defer closeSources()
	sample := func() (collect.UniverseRange, error) {
		return collect.UniverseRange{Name: "parity-sample", AsOf: plan.session,
			Source: "collect-parity", Tickers: plan.tickers}, nil
	}
	sources := service.Datasources
	service.Datasources = func() (collect.Datasources, error) {
		ds, err := sources()
		ds.Universe = sample
		return ds, err
	}
	conn, err := db.Open(side.url)
	if err != nil {
		return out, err
	}
	targets, err := facts.CollectionTargets(conn, assistant)
	closeConn(conn)
	if err != nil {
		return out, err
	}
	run := collect.Run{Session: plan.session, Now: plan.now, RunID: "parity-go", Trigger: parityTrigger}
	_, written, err := service.Collect(ctx, run, "daily", plan.families, collect.TargetFacts{Pool: targets.Pool,
		Holdings: targets.Holdings, PaperHoldings: targets.PaperHoldings, ActiveChains: targets.ActiveChains,
		SectorETFs: targets.SectorETFs}, nil)
	if err == nil && written.Error != nil {
		err = errors.New(*written.Error)
	}
	if err != nil {
		return out, err
	}
	if plan.texts {
		if _, _, err := service.Collect(ctx, run, "screen_new_members", []string{"sec_text"}, collect.TargetFacts{},
			plan.tickers); err != nil {
			return out, err
		}
	}
	file, err := universe.Load(filepath.Join(root, universe.DefaultPath))
	if err != nil {
		return out, err
	}
	out.UniverseFile = collectparity.Universe{Name: file.Name, AsOf: file.AsOf.Format(time.DateOnly), Source: file.Source, Tickers: file.Tickers}
	out.Nasdaq = map[string]collectparity.Nasdaq{}
	if slices.Contains(plan.families, "earnings") {
		client := &nasdaq.Client{}
		for _, ticker := range plan.tickers {
			var answer collectparity.Nasdaq
			date, err := client.EarningsDate(ctx, ticker, plan.session)
			switch {
			case err != nil:
				reason := httpx.SanitizeReason(err.Error())
				answer.Error = &reason
			case date != nil:
				text := date.Format(time.DateOnly)
				answer.Date = &text
			}
			out.Nasdaq[ticker] = answer
		}
	}
	return out, nil
}

// parityFamilies are the families that can be compared with these credentials, and why the others cannot.
func parityFamilies(credentials config.Credentials) (families []string, texts bool, offline map[string]string) {
	offline = map[string]string{}
	if credentials.FREDAPIKey == "" {
		offline["fred"] = "没有 FRED_API_KEY（两边都记为跳过、不发请求）"
	}
	if credentials.SECUserAgent == "" {
		for _, family := range []string{"sector", "sec_filings", "sec_text", "fundamentals"} {
			offline[family] = "没有 SEC_USER_AGENT（SEC 要求带联系方式）"
		}
	}
	for _, family := range collect.DailyFamilies {
		if family == "fred" || offline[family] == "" {
			families = append(families, family)
		}
	}
	return families, credentials.SECUserAgent != "", offline
}

func newCollectParityCommand() *cobra.Command {
	var sessionText, tickerText, familyText, python, server, out string
	command := &cobra.Command{
		Use:   "collect-parity",
		Short: "同一组股票、同一交易日用 Python 与 Go 各采集到一次性库并比对（联网只读）",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			plan, err := func() (parityPlan, error) {
				plan := parityPlan{python: python, out: out, now: time.Now().UTC().Truncate(time.Microsecond)}
				var err error
				if plan.server, err = openDisposableServer(server); err != nil {
					return plan, err
				}
				plan.session = calendar.LatestClosedSession(plan.now)
				if sessionText != "" {
					given, err := time.Parse(time.DateOnly, sessionText)
					if err != nil || !calendar.IsTradingDay(given) || given.After(plan.session) {
						return plan, fmt.Errorf("--session 要是已收盘的交易日（YYYY-MM-DD），不是 %q", sessionText)
					}
					plan.session = given
				}
				if plan.credentials, err = config.LoadCredentials(""); err != nil {
					return plan, err
				}
				assistant, err := config.LoadAssistant(filepath.Join(plan.out, "defaults-only")) // the default ETFs
				if err != nil {
					return plan, err
				}
				plan.tickers = upperList(tickerText)
				plan.barTickers = append([]string{"SPY"}, assistant.V3.SectorETFs...)
				for _, ticker := range plan.tickers {
					if !slices.Contains(plan.barTickers, ticker) {
						plan.barTickers = append(plan.barTickers, ticker)
					}
				}
				plan.families, plan.texts, plan.offline = parityFamilies(plan.credentials)
				if familyText != "" {
					wanted := strings.Split(familyText, ",")
					plan.families = slices.DeleteFunc(plan.families, func(f string) bool { return !slices.Contains(wanted, f) })
					plan.texts = plan.texts && slices.Contains(wanted, "sec_text")
				}
				return plan, nil
			}()
			if err != nil {
				fmt.Fprintln(command.ErrOrStderr(), err)
				return exitStatus(2)
			}
			ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt)
			defer stop()
			result, err := runParity(ctx, plan, pythonParity, goParity)
			if err != nil {
				fmt.Fprintln(command.ErrOrStderr(), err)
				return exitStatus(2)
			}
			fmt.Fprintf(command.OutOrStdout(), "差异 %d 处，报告：%s\n", result.differences, result.report)
			if result.differences > 0 {
				return exitStatus(1)
			}
			return nil
		},
	}
	flags := command.Flags()
	flags.StringVar(&sessionText, "session", "", "已收盘的交易日（默认最近一个）")
	flags.StringVar(&tickerText, "tickers", paritySample, "股票样本，逗号分隔")
	flags.StringVar(&familyText, "families", "", "只对照这些数据族（默认：凭据允许的全部）")
	flags.StringVar(&python, "python", "python3", "装好依赖的 Python 解释器")
	flags.StringVar(&server, "server", defaultServer, "一次性库服务器（只接受本机 55433 端口）")
	flags.StringVar(&out, "out", ".local/parity", "报告与中间文件目录")
	return command
}

func upperList(text string) []string {
	var out []string
	for _, item := range strings.Split(text, ",") {
		if item = strings.ToUpper(strings.TrimSpace(item)); item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	slices.Sort(out)
	return out
}
