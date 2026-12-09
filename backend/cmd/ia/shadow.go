package main

// `ia shadow-run`: one pg_dump archive restored into two throwaway databases, the facts job of one session run by
// Python on the one and by Go on the other, both without collecting, and everything they produced compared
// (internal/research/shadow). docs/operations/go-shadow-run.md.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/boreasward/Bearing/backend/internal/domain/calendar"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
	"github.com/boreasward/Bearing/backend/internal/research/backtest"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/shadow"
)

const shadowTrigger = "manual_batch"

type shadowPlan struct {
	server       disposableServer
	dump         string
	session, now time.Time
	config       string // an assistant.json both sides start from; empty means the defaults
	python, out  string
	legacyRoot   string // the checkout that still has Python and its drivers (68e8a440): scripts/shadow/*.py run there
	withBacktest bool
	selfCheck    bool // change one field on the Go side: the comparison must report it
	keep         bool // keep the two databases to look into them
	credentials  config.Credentials
}

type shadowSide struct{ name, url, config, briefs, dir string }

// shadowOutcome is what a side's facts run (and backtest run) printed.
type shadowOutcome struct {
	Result   json.RawMessage `json:"result"`
	Backtest json.RawMessage `json:"backtest"`
}

type shadowRunner func(context.Context, shadowPlan, shadowSide) (shadowOutcome, error)

type shadowResult struct {
	differences int
	report      string
	tampered    string // what the self check changed
}

// shadowMoment is the "now" of both sides: 09:00 New York of the next trading day, so that session is the latest
// closed one and everything collected after its close is already visible.
func shadowMoment(session time.Time) time.Time {
	next := calendar.AddTradingDays(session, 1)
	return time.Date(next.Year(), next.Month(), next.Day(), 9, 0, 0, 0, calendar.NewYork()).UTC()
}

// outputs keeps a configuration from reaching outside the side's own directory: no webhooks, and every output
// directory moved under dir.
func outputs(settings map[string]any, dir string) {
	delete(settings, "notify")
	for key, value := range settings {
		switch nested := value.(type) {
		case map[string]any:
			outputs(nested, filepath.Join(dir, key))
		case string:
			if nested != "" && (strings.HasSuffix(key, "_dir") || key == "legacy_log_path") {
				settings[key] = filepath.Join(dir, key)
			}
		}
	}
}

// sideConfig writes the side's assistant.json: the given one with its own briefs directory and nothing that leads
// outside.
func sideConfig(plan shadowPlan, side shadowSide) error {
	settings := map[string]any{}
	if plan.config != "" {
		data, err := os.ReadFile(plan.config)
		if err != nil {
			return fmt.Errorf("读不到 --config：%w", err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err := decoder.Decode(&settings); err != nil {
			return fmt.Errorf("--config 不是 JSON 对象：%w", err)
		}
	}
	outputs(settings, side.dir)
	v3, ok := settings["v3"].(map[string]any)
	if !ok {
		v3 = map[string]any{}
		settings["v3"] = v3
	}
	v3["briefs_dir"] = side.briefs
	data, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	return os.WriteFile(side.config, data, 0o600)
}

// tamper changes one field of the Go side's results, for the self check.
func tamper(url string) (string, error) {
	conn, err := db.Open(url)
	if err != nil {
		return "", err
	}
	defer closeConn(conn)
	for _, each := range []struct{ what, statement string }{
		{"信号的收盘价 +0.01", "UPDATE v3_signals SET close = close + 0.01 WHERE id = (SELECT min(id) FROM v3_signals) " +
			"RETURNING ticker || ' ' || kind || ' ' || session"},
		{"体检的趋势", "UPDATE v3_checkups SET trend = CASE trend WHEN 'up' THEN 'down' ELSE 'up' END " +
			"WHERE id = (SELECT max(id) FROM v3_checkups) RETURNING ticker"},
		{"运行记录的草稿", "UPDATE v3_runs SET draft_md = draft_md || ' x' WHERE id = (SELECT max(id) FROM v3_runs) " +
			"RETURNING run_id"},
	} {
		var changed []string
		if err := conn.Raw(each.statement).Scan(&changed).Error; err != nil {
			return "", err
		}
		if len(changed) > 0 {
			return each.what + "（" + changed[0] + "）", nil
		}
	}
	return "", errors.New("自检失败：没有可改的结果行")
}

func readSide(plan shadowPlan, side shadowSide, outcome shadowOutcome) (shadow.Snapshot, error) {
	var none shadow.Snapshot
	var run struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(outcome.Result, &run); err != nil || run.RunID == "" {
		return none, fmt.Errorf("%s 一侧没有给出运行结果：%s", side.name, outcome.Result)
	}
	var tested struct {
		RunID int64 `json:"run_id"`
	}
	if plan.withBacktest {
		if err := json.Unmarshal(outcome.Backtest, &tested); err != nil || tested.RunID == 0 {
			return none, fmt.Errorf("%s 一侧的回测没有给出结果：%s", side.name, outcome.Backtest)
		}
	}
	conn, err := db.Open(side.url)
	if err != nil {
		return none, err
	}
	defer closeConn(conn)
	out, err := shadow.Read(conn, run.RunID, tested.RunID)
	if err != nil {
		return out, err
	}
	if out.Review, err = shadow.Review(outcome.Result); err != nil {
		return out, err
	}
	draft, err := os.ReadFile(filepath.Join(side.briefs, plan.session.Format(time.DateOnly)+".draft.md"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) { // a missing file shows up as a difference
		return out, err
	}
	out.DraftFile = string(draft)
	return out, nil
}

// runShadow restores, runs both sides, compares and drops the databases it made.
func runShadow(ctx context.Context, plan shadowPlan, python, golang shadowRunner) (result shadowResult, failure error) {
	if err := shadow.CheckDump(plan.dump); err != nil {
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
	session := plan.session.Format(time.DateOnly)
	run := filepath.Join(out, session+"-"+hex.EncodeToString(random)) // nothing of an earlier run is overwritten
	var sides [2]shadowSide
	var outcomes [2]shadowOutcome
	for i, runner := range []shadowRunner{python, golang} {
		side := &sides[i]
		side.name = []string{"py", "go"}[i]
		side.dir = filepath.Join(run, side.name)
		side.briefs, side.config = filepath.Join(side.dir, "briefs"), filepath.Join(side.dir, "assistant.json")
		if err := os.MkdirAll(side.briefs, 0o700); err != nil {
			return result, err
		}
		if err := sideConfig(plan, *side); err != nil {
			return result, err
		}
		name := plan.server.Own("shadow_" + side.name)
		url, drop, err := plan.server.Create(ctx, name)
		if err != nil {
			return result, err
		}
		side.url = url
		if !plan.keep {
			defer dropOwn(&failure, name, drop)
		}
		if err := shadow.Restore(ctx, plan.dump, side.url, childEnv(nil)); err != nil {
			return result, err
		}
		if outcomes[i], err = runner(ctx, plan, *side); err != nil {
			return result, fmt.Errorf("%s 一侧运行失败：%w", side.name, err)
		}
	}
	if plan.selfCheck {
		if result.tampered, err = tamper(sides[1].url); err != nil {
			return result, err
		}
	}
	var snapshots [2]shadow.Snapshot
	for i := range sides {
		if snapshots[i], err = readSide(plan, sides[i], outcomes[i]); err != nil {
			return result, err
		}
	}
	categories := shadow.Compare(snapshots[0], snapshots[1])
	result.differences = shadow.Differences(categories)
	preamble := []string{"dump：" + filepath.Base(plan.dump), "两边共用的时刻：" + plan.now.Format(time.RFC3339),
		"两边都不采集（--no-collect）"}
	if result.tampered != "" {
		preamble = append(preamble, "自检：比对前人为改了 Go 一侧的"+result.tampered+"，下面应当报出差异")
	}
	result.report = filepath.Join(run, "report.md")
	return result, os.WriteFile(result.report, []byte(shadow.Render(session, preamble, categories)), 0o600)
}

// legacyRootHelp is what a missing --legacy-root is told.
const legacyRootHelp = "要用 --legacy-root 指向一个保留 Python 的检出：其中要有 investment_assistant/ 与 scripts/shadow/ 下的驱动脚本" +
	"（例如 git worktree add --detach .local/legacy-68e8a440 68e8a440）"

// legacyRoot checks the checkout that holds the Python side and returns its absolute path with links resolved. It runs
// before anything else of the command: before the server is looked at, before credentials are read, before a process
// starts. The drivers are those the run needs: the facts job needs py_facts.py, --daily py_daily.py, --seed also
// build_input.py.
func legacyRoot(dir string, daily, seed bool) (string, error) {
	if dir == "" {
		return "", errors.New(legacyRootHelp)
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	} else {
		return "", fmt.Errorf("--legacy-root %s 不存在或不能读：%w", root, err)
	}
	need := []string{"investment_assistant"}
	switch {
	case daily:
		need = append(need, filepath.Join("scripts", "shadow", "py_daily.py"))
		if seed {
			need = append(need, filepath.Join("scripts", "shadow", "build_input.py"))
		}
	default:
		need = append(need, filepath.Join("scripts", "shadow", "py_facts.py"))
	}
	for _, name := range need {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil || info.IsDir() == (filepath.Ext(name) == ".py") {
			shown := filepath.ToSlash(name)
			if filepath.Ext(name) != ".py" {
				shown += "/"
			}
			return "", fmt.Errorf("--legacy-root %s 里缺 %s", root, shown)
		}
	}
	return root, nil
}

// legacyCommand is the interpreter running a driver script of the legacy checkout, in that checkout.
func legacyCommand(ctx context.Context, plan shadowPlan, script string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, plan.python, append([]string{filepath.Join(plan.legacyRoot, "scripts", "shadow", script)}, args...)...)
	command.Dir = plan.legacyRoot
	return command
}

// pythonShadow runs scripts/shadow/py_facts.py of the legacy checkout against the side's database.
func pythonShadow(ctx context.Context, plan shadowPlan, side shadowSide) (shadowOutcome, error) {
	var out shadowOutcome
	answer := filepath.Join(side.dir, "answer.json")
	args := []string{"--now", plan.now.Format(time.RFC3339), "--out", answer}
	if plan.withBacktest {
		args = append(args, "--backtest")
	}
	command := legacyCommand(ctx, plan, "py_facts.py", args...)
	command.Env = childEnv(map[string]string{
		"INVESTMENT_ASSISTANT_DATABASE_URL": side.url,
		"INVESTMENT_ASSISTANT_CONFIG":       side.config,
		"INVESTMENT_ASSISTANT_RUNTIME_BASE": side.dir,
		"PYTHONPATH":                        plan.legacyRoot,
		"FRED_API_KEY":                      plan.credentials.FREDAPIKey,
		"SEC_USER_AGENT":                    plan.credentials.SECUserAgent,
	})
	var output strings.Builder
	command.Stdout, command.Stderr = &output, &output
	if err := command.Run(); err != nil {
		_ = os.WriteFile(filepath.Join(side.dir, "python.log"), []byte(output.String()), 0o600)
		tail := output.String()
		return out, fmt.Errorf("py_facts.py：%w：%s", err, tail[max(0, len(tail)-2000):])
	}
	data, err := os.ReadFile(answer)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(data, &out)
}

// goShadow runs the Go facts job (and backtest) in this process.
func goShadow(ctx context.Context, plan shadowPlan, side shadowSide) (shadowOutcome, error) {
	var out shadowOutcome
	root, err := config.RepoRoot()
	if err != nil {
		return out, err
	}
	assistant, err := config.LoadAssistant(side.config)
	if err != nil {
		return out, err
	}
	conn, closeDB, err := openDatabase(side.url)
	if err != nil {
		return out, err
	}
	defer closeDB()
	universePath := filepath.Join(root, universe.DefaultPath)
	job := facts.Job{DB: conn, Config: assistant, BriefsDir: side.briefs, UniversePath: universePath,
		FREDConfigured: plan.credentials.FREDAPIKey != "", Clock: func() time.Time { return time.Now().UTC() }}
	result, err := job.Run(ctx, plan.now, shadowTrigger, false)
	if err != nil {
		return out, err
	}
	if out.Result, err = json.Marshal(result); err != nil || !plan.withBacktest {
		return out, err
	}
	tested, err := backtest.Backtest{DB: conn, Config: assistant, PoolPath: filepath.Join(root, backtest.PoolFile),
		Market: func() ([]string, error) {
			found, err := universe.Load(universePath)
			return found.Tickers, err
		}}.Run(ctx, plan.now)
	if err != nil {
		return out, err
	}
	out.Backtest, err = json.Marshal(tested)
	return out, err
}

func newShadowRunCommand() *cobra.Command {
	var plan shadowPlan
	var sessionText, nowText, server string
	var daily, seed bool
	command := &cobra.Command{
		Use:   "shadow-run",
		Short: "把一份 pg_dump 还原到两个一次性库，legacy 检出里的 Python 与 Go 各跑一次事实任务（--daily：整个每日任务）并比对",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			err := func() (err error) {
				if plan.legacyRoot, err = legacyRoot(plan.legacyRoot, daily, seed); err != nil {
					return err // first: before the server, the credentials and any process
				}
				switch {
				case seed && (!daily || plan.dump != ""):
					return errors.New("--seed 只用于 --daily，且不与 --dump 同给")
				case daily && plan.withBacktest:
					return errors.New("--daily 不比回测")
				case seed && sessionText == "":
					sessionText = seedSession
				}
				if plan.dump == "" && !seed || sessionText == "" {
					return errors.New("要给出 --dump 和 --session（或 --daily --seed）")
				}
				if plan.server, err = openDisposableServer(server); err != nil {
					return err
				}
				plan.session, err = time.Parse(time.DateOnly, sessionText)
				if err != nil || !calendar.IsTradingDay(plan.session) {
					return fmt.Errorf("--session 要是交易日（YYYY-MM-DD），不是 %q", sessionText)
				}
				plan.now = shadowMoment(plan.session)
				if nowText != "" {
					if plan.now, err = time.Parse(time.RFC3339, nowText); err != nil ||
						!calendar.LatestClosedSession(plan.now).Equal(plan.session) {
						return fmt.Errorf("--now 要是最近收盘交易日为 %s 的 RFC3339 时刻", sessionText)
					}
				}
				plan.credentials, err = config.LoadCredentials("")
				return err
			}()
			var result shadowResult
			if err == nil {
				ctx, stop := signal.NotifyContext(command.Context(), os.Interrupt)
				defer stop()
				if daily {
					result, err = runDailyShadow(ctx, plan, seed)
				} else {
					result, err = runShadow(ctx, plan, pythonShadow, goShadow)
				}
			}
			if err != nil {
				fmt.Fprintln(command.ErrOrStderr(), err)
				return exitStatus(2)
			}
			stdout := command.OutOrStdout()
			fmt.Fprintf(stdout, "差异 %d 处，报告：%s\n", result.differences, result.report)
			if plan.selfCheck {
				if result.differences == 0 {
					fmt.Fprintln(command.ErrOrStderr(), "自检失败：人为改动没有被报出")
					return exitStatus(2)
				}
				fmt.Fprintln(stdout, "自检通过：人为改动的"+result.tampered+"被报出")
			}
			if result.differences > 0 {
				return exitStatus(1)
			}
			return nil
		},
	}
	flags := command.Flags()
	flags.BoolVar(&daily, "daily", false, "比对整个每日任务（事实任务、假会话、终稿、推送、周报）")
	flags.BoolVar(&seed, "seed", false, "与 --daily 同用：离线构造一份种子当输入（默认交易日 "+seedSession+"）")
	flags.StringVar(&plan.dump, "dump", "", "pg_dump -Fc 导出的文件")
	flags.StringVar(&sessionText, "session", "", "要重放的交易日 YYYY-MM-DD")
	flags.StringVar(&nowText, "now", "", "两边使用的时刻（默认下一交易日纽约 09:00）")
	flags.StringVar(&plan.config, "config", "", "两边共用的 assistant.json（默认值之外的设置）")
	flags.StringVar(&plan.legacyRoot, "legacy-root", "", "保留 Python 的检出（68e8a440），其中的 scripts/shadow/ 驱动脚本与 investment_assistant/ 在这里运行；必给")
	flags.StringVar(&plan.python, "python", "python3", "运行 legacy 驱动脚本的 Python 解释器（要装好 legacy 检出的依赖）")
	flags.StringVar(&server, "server", defaultServer, "一次性库服务器（只接受本机 55433 端口）")
	flags.StringVar(&plan.out, "out", ".local/shadow", "报告与中间文件目录")
	flags.BoolVar(&plan.withBacktest, "with-backtest", false, "另外比对 backtest-run")
	flags.BoolVar(&plan.selfCheck, "self-check", false, "比对前人为改 Go 一侧的一个字段，确认能报出（退出 1）")
	flags.BoolVar(&plan.keep, "keep", false, "保留两个一次性库供查看")
	return command
}
