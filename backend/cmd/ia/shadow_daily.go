package main

// `ia shadow-run --daily`: one dump restored twice, the day's brief session taken back on both
// (shadow_rollback.sql, embedded), then the whole daily job run by Python on the one and by Go on the other — no
// collection, the fake runtime replaying the day's recorded tool calls, pushes into files — and everything compared.
// Nothing here reaches out: no webhook, no Pi, and any proxy variable points nowhere. docs/operations/go-daily.md.

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/research/shadow"
)

const (
	seedSession  = "2026-11-06" // the Friday of the offline seed
	shadowPushes = "pushes.jsonl"
)

// dailyScript is the day's brief session as the fake runtime replays it: every brief-mode tool call in the order it
// was made, attempt by attempt, then the summary. It is played once.
func dailyScript(ctx context.Context, conn *gorm.DB, session string) ([]byte, int, error) {
	var calls []struct{ Tool, Args string }
	err := conn.WithContext(ctx).Raw("SELECT tool, args::text AS args FROM v3_tool_calls WHERE agent_session LIKE ? "+
		"ORDER BY length(agent_session), agent_session, called_at, id", "brief-"+session+"-%").Scan(&calls).Error
	if err != nil {
		return nil, 0, err
	}
	var summary sql.NullString
	if err := conn.WithContext(ctx).Raw("SELECT summary FROM v3_briefs WHERE session = CAST(? AS date)", session).
		Row().Scan(&summary); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, 0, err
	}
	// written by hand: the arguments keep the text the database holds
	var out bytes.Buffer
	quoted := func(text string) string {
		data, _ := json.Marshal(text)
		return string(data)
	}
	out.WriteString(`{"once": true, "items": [`)
	for _, call := range calls {
		fmt.Fprintf(&out, `{"call": %s, "args": %s}, `, quoted(call.Tool), call.Args)
	}
	fmt.Fprintf(&out, `{"kind": "text", "text": %s}, {"kind": "done"}]}`, quoted(summary.String))
	if !json.Valid(out.Bytes()) {
		return nil, 0, errors.New("脚本不是合法的 JSON")
	}
	return out.Bytes(), len(calls), nil
}

// rollbackSQL takes the day's brief session back in a restored copy (it was scripts/shadow/rollback.sql of 68e8a440;
// TestShadowRollbackEmbedded holds it to that file's hash).
//
//go:embed shadow_rollback.sql
var rollbackSQL string

type rollbackStep struct {
	name string
	rows int64
}

// rollback runs the statements of the rollback script in one transaction and says what each of them changed.
func rollback(ctx context.Context, url, file, session string) ([]rollbackStep, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	conn, err := db.Open(url)
	if err != nil {
		return nil, err
	}
	defer closeConn(conn)
	var steps []rollbackStep
	err = conn.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, part := range strings.Split(string(content), "\n-- 步骤：")[1:] {
			name, statement, _ := strings.Cut(part, "\n")
			var lines []string
			for _, line := range strings.Split(statement, "\n") {
				if !strings.HasPrefix(line, "--") {
					lines = append(lines, line)
				}
			}
			done := tx.Exec(strings.TrimSuffix(strings.TrimSpace(strings.Join(lines, "\n")), ";"),
				sql.Named("session", session), sql.Named("brief", "brief-"+session+"-%"))
			if done.Error != nil {
				return fmt.Errorf("回退「%s」失败：%w", name, done.Error)
			}
			steps = append(steps, rollbackStep{name, done.RowsAffected})
		}
		return nil
	})
	if err == nil && len(steps) == 0 {
		err = fmt.Errorf("%s 里没有回退语句", file)
	}
	return steps, err
}

// dailyEnvironment is what both sides run with: their own database and directories, a Pi that must not be started, no
// webhooks, and proxies that lead nowhere.
func dailyEnvironment(plan shadowPlan, side shadowSide, run string) map[string]string {
	const nowhere = "http://127.0.0.1:1"
	return map[string]string{
		"INVESTMENT_ASSISTANT_DATABASE_URL": side.url,
		"INVESTMENT_ASSISTANT_CONFIG":       side.config,
		"INVESTMENT_ASSISTANT_RUNTIME_BASE": side.dir,
		"INVESTMENT_ASSISTANT_PI_BIN":       filepath.Join(run, "pi"),
		"INVESTMENT_ASSISTANT_PI_DIR":       filepath.Join(side.dir, "pi-home"),
		"FRED_API_KEY":                      plan.credentials.FREDAPIKey,
		"SEC_USER_AGENT":                    plan.credentials.SECUserAgent,
		"DISCORD_WEBHOOK_SIGNALS":           "",
		"DISCORD_WEBHOOK_EARNINGS":          "",
		"HTTP_PROXY":                        nowhere, "HTTPS_PROXY": nowhere, "ALL_PROXY": nowhere,
		"http_proxy": nowhere, "https_proxy": nowhere, "all_proxy": nowhere,
		"NO_PROXY": "127.0.0.1,localhost", "no_proxy": "127.0.0.1,localhost",
		"PYTHONDONTWRITEBYTECODE": "1",
	}
}

// logged runs a command, keeps its output in log and returns its stdout. An exit code listed in accept is not an error.
func logged(command *exec.Cmd, log string, accept ...int) (string, error) {
	var stdout, stderr bytes.Buffer
	command.Stdout, command.Stderr = &stdout, &stderr
	err := command.Run()
	if writeErr := os.WriteFile(log, append(stdout.Bytes(), stderr.Bytes()...), 0o600); writeErr != nil {
		return "", writeErr
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) && slices.Contains(accept, exited.ExitCode()) {
		err = nil
	}
	if err != nil {
		tail := stderr.String()
		return "", fmt.Errorf("%s：%w（输出见 %s）：%s", filepath.Base(command.Path), err, log, tail[max(0, len(tail)-1500):])
	}
	return stdout.String(), nil
}

// pythonDaily runs scripts/shadow/py_daily.py of the legacy checkout and returns the result it printed.
func pythonDaily(ctx context.Context, plan shadowPlan, side shadowSide, _, run, script string) ([]byte, error) {
	answer := filepath.Join(side.dir, "answer.json")
	command := legacyCommand(ctx, plan, "py_daily.py",
		"--now", plan.now.Format(time.RFC3339), "--out", answer, "--script", script,
		"--sink", filepath.Join(side.dir, shadowPushes))
	environment := dailyEnvironment(plan, side, run)
	environment["PYTHONPATH"] = plan.legacyRoot
	command.Env = childEnv(environment)
	if _, err := logged(command, filepath.Join(side.dir, "python.log")); err != nil {
		return nil, err
	}
	return os.ReadFile(answer)
}

func freeLoopback() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer listener.Close()
	return listener.Addr().String(), nil
}

// goDaily starts the services of the job against the side's database and runs `ia daily run`. They work in a directory
// that looks like the repository and holds no .env.
func goDaily(ctx context.Context, plan shadowPlan, side shadowSide, root, run, script string) (result []byte, failure error) {
	work := filepath.Join(side.dir, "root")
	if err := os.MkdirAll(work, 0o700); err != nil {
		return nil, err
	}
	for _, name := range []string{"backend", "agent", "docs", "config"} {
		if err := os.Symlink(filepath.Join(root, name), filepath.Join(work, name)); err != nil {
			return nil, err
		}
	}
	environment := dailyEnvironment(plan, side, run)
	addresses := map[string]string{}
	for _, service := range []string{"research", "portfolio", "agent"} {
		address, err := freeLoopback()
		if err != nil {
			return nil, err
		}
		addresses[service] = address
		environment["IA_"+strings.ToUpper(service)+"_ADDR"] = address
	}
	for key, value := range map[string]string{
		"IA_MARKETDATA_ADDR": "127.0.0.1:1", "IA_AGENT_FAKE_SCRIPT": script, "GIN_MODE": "release",
		"IA_DAILY_NOW": plan.now.Format(time.RFC3339), "IA_NOTIFY_SINK": filepath.Join(side.dir, shadowPushes),
	} {
		environment[key] = value
	}
	env := childEnv(environment)
	for service, address := range addresses {
		log, err := os.Create(filepath.Join(side.dir, service+".log"))
		if err != nil {
			return nil, err
		}
		defer log.Close()
		process := exec.Command(filepath.Join(run, "bin", service))
		process.Dir, process.Env, process.Stdout, process.Stderr = work, env, log, log
		if err := process.Start(); err != nil {
			return nil, err
		}
		exited := make(chan struct{})
		go func() { _ = process.Wait(); close(exited) }()
		defer func() {
			_ = process.Process.Signal(os.Interrupt)
			select {
			case <-exited:
			case <-time.After(30 * time.Second):
				_ = process.Process.Kill()
				<-exited
			}
		}()
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			connection, err := net.DialTimeout("tcp", address, time.Second)
			if err == nil {
				_ = connection.Close()
				break
			}
			select {
			case <-exited:
				return nil, fmt.Errorf("%s 没有起来（日志见 %s）", service, log.Name())
			default:
			}
			if time.Now().After(deadline) || ctx.Err() != nil {
				return nil, fmt.Errorf("%s 没有起来（日志见 %s）", service, log.Name())
			}
		}
	}
	envFile := filepath.Join(side.dir, "env")
	if err := os.WriteFile(envFile, nil, 0o600); err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, filepath.Join(run, "bin", "ia"), "daily", "run", "--no-collect",
		"--runtime", "fake", "--provider", "fake", "--model", "fake", "--env-file", envFile)
	command.Dir, command.Env = work, env
	stdout, err := logged(command, filepath.Join(side.dir, "daily.log"), 1) // 1: an error day, which is a result too
	return []byte(strings.TrimSpace(stdout)), err
}

// seededDump builds the offline seed into a database of its own and returns it as a dump.
func seededDump(ctx context.Context, plan shadowPlan, root, run string) (dump string, failure error) {
	name := plan.server.Own("sd_seed")
	url, drop, err := plan.server.Create(ctx, name)
	if err != nil {
		return "", err
	}
	defer dropOwn(&failure, name, drop)
	conn, err := db.Open(url)
	if err != nil {
		return "", err
	}
	_, err = db.Migrate(conn, filepath.Join(root, "backend", "migrations"), true)
	closeConn(conn)
	if err != nil {
		return "", err
	}
	dump = filepath.Join(run, "seed.dump")
	command := legacyCommand(ctx, plan, "build_input.py", "--offline", "--database-url", url, "--out", dump)
	command.Env = childEnv(map[string]string{"PYTHONPATH": plan.legacyRoot, "PYTHONDONTWRITEBYTECODE": "1"})
	_, err = logged(command, filepath.Join(run, "seed.log"))
	return dump, err
}

func readDailySide(side shadowSide, session string, result []byte, since time.Time) (shadow.DailySnapshot, error) {
	var none shadow.DailySnapshot
	conn, err := db.Open(side.url)
	if err != nil {
		return none, err
	}
	defer closeConn(conn)
	var line shadow.Row
	run := ""
	if result != nil {
		decoder := json.NewDecoder(bytes.NewReader(result))
		decoder.UseNumber()
		if err := decoder.Decode(&line); err != nil {
			return none, fmt.Errorf("%s 一侧没有给出运行结果：%s", side.name, result)
		}
		if line["status"] == "busy" {
			return none, fmt.Errorf("%s 一侧没有拿到锁", side.name)
		}
		if err := conn.Raw("SELECT run_id FROM v3_runs WHERE session = CAST(? AS date) ORDER BY id DESC LIMIT 1", session).
			Scan(&run).Error; err != nil {
			return none, err
		}
	}
	out, err := shadow.ReadDaily(conn, session, run)
	if err != nil {
		return none, err
	}
	if line != nil {
		out.Result = []shadow.Row{line}
	}
	out.Dir, out.Since = side.dir, since
	return out, out.ReadFiles(side.briefs, session, filepath.Join(side.dir, shadowPushes))
}

// runDailyShadow restores, takes the day back, runs both sides, compares and drops the databases it made. With seed it
// first builds its own dump.
func runDailyShadow(ctx context.Context, plan shadowPlan, seed bool) (result shadowResult, failure error) {
	since := time.Now().UTC().Add(-time.Minute)
	root, err := config.RepoRoot()
	if err != nil {
		return result, err
	}
	if !seed {
		if err := shadow.CheckDump(plan.dump); err != nil {
			return result, err
		}
	}
	out, err := filepath.Abs(plan.out)
	if err == nil {
		err = os.MkdirAll(out, 0o700)
	}
	if err == nil {
		out, err = filepath.EvalSymlinks(out) // both languages must write the same prefix
	}
	if err != nil {
		return result, err
	}
	random := make([]byte, 3)
	if _, err := rand.Read(random); err != nil {
		return result, err
	}
	session := plan.session.Format(time.DateOnly)
	run := filepath.Join(out, session+"-"+hex.EncodeToString(random))
	if err := os.MkdirAll(run, 0o700); err != nil {
		return result, err
	}
	started := filepath.Join(run, "pi-started")
	if err := os.WriteFile(filepath.Join(run, "pi"), []byte("#!/bin/sh\ntouch '"+started+"'\nexit 1\n"), 0o700); err != nil {
		return result, err
	}
	build := exec.CommandContext(ctx, "go", "build", "-tags", "fakescript", "-o", filepath.Join(run, "bin")+string(filepath.Separator),
		"./cmd/research", "./cmd/portfolio", "./cmd/agent", "./cmd/ia")
	build.Dir = filepath.Join(root, "backend")
	if output, err := build.CombinedOutput(); err != nil {
		return result, fmt.Errorf("编译 Go 一侧失败：%w：%s", err, output)
	}
	source := "dump：" + filepath.Base(plan.dump)
	if seed {
		if plan.dump, err = seededDump(ctx, plan, root, run); err != nil {
			return result, err
		}
		source = "输入：离线种子（legacy 检出的 scripts/shadow/build_input.py --offline）"
	}

	var sides [2]shadowSide
	for i := range sides {
		side := &sides[i]
		side.name = []string{"py", "go"}[i] // two letters each: the paths in the pushes are as long on both sides
		side.dir = filepath.Join(run, side.name)
		side.briefs, side.config = filepath.Join(side.dir, "briefs"), filepath.Join(side.dir, "assistant.json")
		if err := os.MkdirAll(side.briefs, 0o700); err != nil {
			return result, err
		}
		if err := sideConfig(plan, *side); err != nil {
			return result, err
		}
		name := plan.server.Own("sd_" + side.name)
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
	}

	conn, err := db.Open(sides[0].url)
	if err != nil {
		return result, err
	}
	script, calls, err := dailyScript(ctx, conn, session)
	closeConn(conn)
	if err != nil {
		return result, err
	}
	scriptFile := filepath.Join(run, "script.json")
	if err := os.WriteFile(scriptFile, script, 0o600); err != nil {
		return result, err
	}
	rollbackFile := filepath.Join(run, "shadow_rollback.sql") // the embedded script, written where the run can be audited
	if err := os.WriteFile(rollbackFile, []byte(rollbackSQL), 0o600); err != nil {
		return result, err
	}
	var undone [2][]rollbackStep
	for i, side := range sides {
		if undone[i], err = rollback(ctx, side.url, rollbackFile, session); err != nil {
			return result, err
		}
	}
	if !slices.Equal(undone[0], undone[1]) {
		return result, fmt.Errorf("两个库回退的行数不同：%v / %v", undone[0], undone[1])
	}
	before, err := readDailySide(sides[0], session, nil, since)
	if err != nil {
		return result, err
	}

	var answers [2][]byte
	for i, runner := range []func(context.Context, shadowPlan, shadowSide, string, string, string) ([]byte, error){pythonDaily, goDaily} {
		if answers[i], err = runner(ctx, plan, sides[i], root, run, scriptFile); err != nil {
			return result, fmt.Errorf("%s 一侧运行失败：%w", sides[i].name, err)
		}
	}
	if _, err := os.Stat(started); !errors.Is(err, fs.ErrNotExist) {
		return result, fmt.Errorf("Pi 被启动了（%s）", started)
	}
	if plan.selfCheck {
		changed, err := tamperDaily(sides[1].url, session)
		if err != nil {
			return result, err
		}
		result.tampered = changed
	}
	var snapshots [2]shadow.DailySnapshot
	for i := range sides {
		if snapshots[i], err = readDailySide(sides[i], session, answers[i], since); err != nil {
			return result, err
		}
	}
	python, golang := snapshots[0], snapshots[1]
	categories := shadow.CompareDaily(python, golang)

	// a run that did nothing compares equal: say so as a difference
	checks := shadow.Category{Name: "空跑检查"}
	if len(python.ToolCalls) != calls || len(golang.ToolCalls) != calls {
		checks.Diffs = append(checks.Diffs, fmt.Sprintf("执行的工具调用与脚本条数不同：脚本 %d，Python %d，Go %d", calls,
			len(python.ToolCalls), len(golang.ToolCalls)))
	}
	if len(python.Pushes) == 0 || len(golang.Pushes) == 0 {
		checks.Diffs = append(checks.Diffs, "没有任何推送消息")
	}
	if len(checks.Diffs) > 0 {
		categories = append(categories, checks)
	}
	result.differences = shadow.Differences(categories)

	attempts := func(s shadow.DailySnapshot) any { return s.Result[0]["attempts"] }
	preamble := []string{source, "两边共用的时刻：" + plan.now.Format(time.RFC3339),
		"两边都不采集（--no-collect）、运行时 fake、推送写文件",
		fmt.Sprintf("工具调用：脚本 %d 条，Python 执行 %d 条，Go 执行 %d 条", calls, len(python.ToolCalls), len(golang.ToolCalls)),
		fmt.Sprintf("会话尝试：Python %v，Go %v", attempts(python), attempts(golang))}
	var steps []string
	for _, step := range undone[0] {
		steps = append(steps, fmt.Sprintf("%s %d 行", step.name, step.rows))
	}
	preamble = append(preamble, "回退（两库执行同一段 shadow_rollback.sql）："+strings.Join(steps, "；"))
	if untouched := shadow.Unchanged(before, python); len(untouched) > 0 {
		preamble = append(preamble, "本次没有新写入、只比到已有行的类别："+strings.Join(untouched, "、"))
	}
	if result.tampered != "" {
		preamble = append(preamble, "自检：比对前人为改了 Go 一侧的"+result.tampered+"，下面应当报出差异")
	}
	result.report = filepath.Join(run, "report.md")
	return result, os.WriteFile(result.report, []byte(shadow.RenderDaily(session, preamble, categories)), 0o600)
}

// tamperDaily changes one character of the Go side's final brief, for the self check.
func tamperDaily(url, session string) (string, error) {
	conn, err := db.Open(url)
	if err != nil {
		return "", err
	}
	defer closeConn(conn)
	done := conn.Exec("UPDATE v3_briefs SET final_md = final_md || 'x' WHERE session = CAST(? AS date) AND final_md IS NOT NULL",
		session)
	if done.Error != nil || done.RowsAffected != 1 {
		return "", errors.Join(done.Error, errors.New("自检失败：没有可改的简报行"))
	}
	return "简报行的终稿多一个字符", nil
}
