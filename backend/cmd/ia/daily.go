package main

// ia daily is python -m investment_assistant.daily: the same arguments, output and exit codes (0 a brief, 1 an error
// day or a failed step, 2 arguments or the database, 3 another session is running).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"gorm.io/gorm"

	agentrepository "github.com/boreasward/Bearing/backend/internal/agent/repository"
	"github.com/boreasward/Bearing/backend/internal/agent/runtime"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	schedulerrepository "github.com/boreasward/Bearing/backend/internal/scheduler/repository"
	"github.com/boreasward/Bearing/backend/internal/scheduler/service"
)

// runDailyJob is the job; the tests put another in its place to see what it is given.
var runDailyJob = service.RunDaily

func settingsUsage() string {
	return fmt.Sprintf("[-h] --runtime {%s} --provider PROVIDER --model MODEL", strings.Join(runtime.Names, ","))
}

// usageError is argparse's two lines on stderr and exit code 2.
func usageError(c *cobra.Command, usage, format string, args ...any) error {
	fmt.Fprintf(c.ErrOrStderr(), "usage: %s %s\n%s: error: %s\n", c.CommandPath(), usage, c.CommandPath(),
		fmt.Sprintf(format, args...))
	return exitStatus(2)
}

// strict makes a command refuse what argparse refuses, with exit code 2.
func strict(c *cobra.Command, usage string) *cobra.Command {
	c.SetFlagErrorFunc(func(c *cobra.Command, err error) error { return usageError(c, usage, "%v", err) })
	c.Args = func(c *cobra.Command, args []string) error {
		if len(args) > 0 {
			return usageError(c, usage, "unrecognized arguments: %s", strings.Join(args, " "))
		}
		return nil
	}
	return c
}

// group is a command that only has subcommands: without one it is an argument error.
func group(c *cobra.Command, usage string) *cobra.Command {
	c.SetFlagErrorFunc(func(c *cobra.Command, err error) error { return usageError(c, usage, "%v", err) })
	c.Args = cobra.ArbitraryArgs
	c.RunE = func(c *cobra.Command, args []string) error {
		if len(args) == 0 {
			return usageError(c, usage, "the following arguments are required: command")
		}
		return usageError(c, usage, "invalid choice: '%s'", args[0])
	}
	return c
}

func badRuntime(c *cobra.Command, usage, value string) error {
	if !c.Flags().Changed("runtime") || slices.Contains(runtime.Names, value) {
		return nil
	}
	choices := "'" + strings.Join(runtime.Names, "', '") + "'"
	return usageError(c, usage, "argument --runtime: invalid choice: '%s' (choose from %s)", value, choices)
}

func newDailyCommand() *cobra.Command {
	command := group(&cobra.Command{Use: "daily", Short: "每日任务：采集与事实计算、简报会话与推送；运行时设置"}, "[-h] {run,settings} ...")
	settings := group(&cobra.Command{Use: "settings", Short: "查看或修改运行时设置"}, "[-h] {show,options,set} ...")
	settings.AddCommand(newSettingsShowCommand(), newSettingsOptionsCommand(), newSettingsSetCommand())
	command.AddCommand(newDailyRunCommand(), settings)
	return command
}

// pythonList writes names as Python prints a list of them.
func pythonList(names []string) string { return "['" + strings.Join(names, "', '") + "']" }

func newDailyRunCommand() *cobra.Command {
	usage := fmt.Sprintf("[-h] [--no-collect] [--runtime {%s}] [--provider PROVIDER] [--model MODEL] [--env-file ENV_FILE] [--timeout DURATION]",
		strings.Join(runtime.Names, ","))
	var noCollect bool
	var timeout string
	var spec service.Spec
	var envFile string
	command := strict(&cobra.Command{Use: "run", Short: "跑一次每日任务（默认先采集）"}, usage)
	command.RunE = func(c *cobra.Command, _ []string) error {
		if err := badRuntime(c, usage, spec.Runtime); err != nil {
			return err
		}
		if err := config.LoadDotenv(envFile); err != nil {
			return err
		}
		options := service.Options{Collect: !noCollect}
		// the time limit is read before anything is locked or written: --timeout, else IA_DAILY_TIMEOUT, else the default
		limit, err := dailyTimeout(timeout, c.Flags().Changed("timeout"))
		if err != nil {
			fmt.Fprintln(c.ErrOrStderr(), err)
			return exitStatus(1)
		}
		options.Timeout = limit
		given := []string{}
		for _, flag := range [][2]string{{"runtime", spec.Runtime}, {"provider", spec.Provider}, {"model", spec.Model}} {
			if flag[1] != "" {
				given = append(given, flag[0])
			}
		}
		switch len(given) {
		case 0:
		case 3:
			options.Spec = &spec
		default:
			fmt.Fprintf(c.ErrOrStderr(), "临时指定运行时需要 --runtime、--provider、--model 同时给出，缺：%s\n", pythonList(given))
			return exitStatus(2)
		}
		return runDaily(c, envFile, options)
	}
	flags := command.Flags()
	flags.BoolVar(&noCollect, "no-collect", false, "跳过采集，直接用库里已有的数据")
	flags.StringVar(&spec.Runtime, "runtime", "", fmt.Sprintf("临时指定运行时 %s（需与 --provider/--model 同给）", strings.Join(runtime.Names, "|")))
	flags.StringVar(&spec.Provider, "provider", "", "临时指定提供方")
	flags.StringVar(&spec.Model, "model", "", "临时指定模型")
	flags.StringVar(&envFile, "env-file", "", "数据库连接所在的环境文件（默认加载仓库 .env）")
	flags.StringVar(&timeout, "timeout", "", "整次运行的总时限，例如 90m（默认 45m + 简报预算 + 15m；也可设 IA_DAILY_TIMEOUT）")
	return command
}

// dailyTimeout is the time limit of a run: the flag when given, else IA_DAILY_TIMEOUT; 0 is the default.
func dailyTimeout(flag string, given bool) (time.Duration, error) {
	if !given {
		return service.TimeoutFromEnv(os.Getenv)
	}
	limit, err := time.ParseDuration(flag)
	if err != nil || limit <= 0 {
		return 0, fmt.Errorf("--timeout 要写成大于 0 的时长（例如 90m），现在是 %q；总时限未设置，没有开跑", flag)
	}
	return limit, nil
}

func runDaily(c *cobra.Command, envFile string, options service.Options) error {
	stderr := c.ErrOrStderr()
	cfg, err := config.Load(envFile)
	if err != nil {
		return err
	}
	deps, err := service.Setup(cfg, stderr)
	if err != nil {
		return err
	}
	// a database that cannot be opened is reported by the job itself: it says busy first, as Python does
	conn, closeDatabase, err := openDatabase(cfg.DatabaseURL)
	var unavailable *facts.Unavailable
	if errors.As(err, &unavailable) {
		deps.DBMissing = unavailable.Reason
	} else if err != nil {
		return err
	} else {
		defer closeDatabase()
		deps.DB = conn
	}
	options.Now = time.Now().UTC()
	if now, ok, err := service.NowOverride(stderr); err != nil {
		return err
	} else if ok {
		options.Now = now
	}
	ctx, stop := signal.NotifyContext(c.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	result, err := runDailyJob(ctx, deps, options)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return exitStatus(service.ExitCode(result, err))
	}
	if err := pythonLine(c.OutOrStdout(), result); err != nil {
		return err
	}
	if code := service.ExitCode(result, nil); code != 0 {
		return exitStatus(code)
	}
	return nil
}

// settingsDatabase opens the database of the settings commands, which read the repository's .env.
func settingsDatabase(c *cobra.Command) (*gorm.DB, func(), error) {
	if err := config.LoadDotenv(""); err != nil {
		return nil, nil, err
	}
	cfg, err := config.Load("")
	if err != nil {
		return nil, nil, err
	}
	conn, closeDatabase, err := openDatabase(cfg.DatabaseURL)
	if err != nil {
		return nil, nil, reportUnavailable(c.ErrOrStderr(), err)
	}
	return conn.WithContext(c.Context()), closeDatabase, nil
}

func newSettingsShowCommand() *cobra.Command {
	command := strict(&cobra.Command{Use: "show", Short: "打印当前设置"}, "[-h]")
	command.RunE = func(c *cobra.Command, _ []string) error {
		conn, closeDatabase, err := settingsDatabase(c)
		if err != nil {
			return err
		}
		defer closeDatabase()
		selected, err := schedulerrepository.CurrentSpec(conn)
		if err != nil {
			return err
		}
		return pythonLine(c.OutOrStdout(), (*service.Spec)(selected))
	}
	return command
}

// orderedModels writes the providers in the order of models.json, as the Python dict keeps them.
type orderedModels struct {
	order  []string
	models map[string][]string
}

func (o orderedModels) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	out.WriteByte('{')
	for i, name := range o.order {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := encoder.Encode(name); err != nil {
			return nil, err
		}
		out.WriteByte(':')
		if err := encoder.Encode(o.models[name]); err != nil {
			return nil, err
		}
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// providerOrder is the order of the keys of "providers" in models.json; the names not found there come last, sorted.
func providerOrder(path string, models map[string][]string) []string {
	order := []string{}
	var file struct {
		Providers json.RawMessage `json:"providers"`
	}
	if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &file) == nil {
		decoder := json.NewDecoder(bytes.NewReader(file.Providers))
		if token, err := decoder.Token(); err == nil && token == json.Delim('{') {
			for decoder.More() {
				key, err := decoder.Token()
				var skipped json.RawMessage
				if err != nil || decoder.Decode(&skipped) != nil {
					break
				}
				if name, ok := key.(string); ok && models[name] != nil && !slices.Contains(order, name) {
					order = append(order, name)
				}
			}
		}
	}
	rest := []string{}
	for name := range models {
		if !slices.Contains(order, name) {
			rest = append(rest, name)
		}
	}
	slices.Sort(rest)
	return append(order, rest...)
}

func newSettingsOptionsCommand() *cobra.Command {
	command := strict(&cobra.Command{Use: "options", Short: "列出可选的运行时、提供方与模型"}, "[-h]")
	command.RunE = func(c *cobra.Command, _ []string) error {
		if err := config.LoadDotenv(""); err != nil {
			return err
		}
		piDir := runtime.DefaultPiDir()
		choices := runtime.Options(piDir)
		return pythonLine(c.OutOrStdout(), struct {
			Runtimes  []string      `json:"runtimes"`
			Providers []string      `json:"providers"`
			Models    orderedModels `json:"models"`
		}{choices.Runtimes, choices.Providers,
			orderedModels{providerOrder(filepath.Join(piDir, "models.json"), choices.Models), choices.Models}})
	}
	return command
}

func newSettingsSetCommand() *cobra.Command {
	var spec runtime.Spec
	usage := settingsUsage()
	command := strict(&cobra.Command{Use: "set", Short: "保存设置（保存前检查可用性）"}, usage)
	command.RunE = func(c *cobra.Command, _ []string) error {
		if err := badRuntime(c, usage, spec.Runtime); err != nil {
			return err
		}
		missing := []string{}
		for _, name := range []string{"runtime", "provider", "model"} {
			if !c.Flags().Changed(name) {
				missing = append(missing, "--"+name)
			}
		}
		if len(missing) > 0 {
			return usageError(c, usage, "the following arguments are required: %s", strings.Join(missing, ", "))
		}
		if spec.Runtime == "" || spec.Provider == "" || spec.Model == "" {
			fmt.Fprintln(c.ErrOrStderr(), "settings set 需要 --runtime、--provider、--model 全部给出")
			return exitStatus(2)
		}
		conn, closeDatabase, err := settingsDatabase(c)
		if err != nil {
			return err
		}
		defer closeDatabase()
		return saveSettings(c.Context(), c, conn, spec)
	}
	flags := command.Flags()
	flags.StringVar(&spec.Runtime, "runtime", "", "运行时 "+strings.Join(runtime.Names, "|"))
	flags.StringVar(&spec.Provider, "provider", "", "提供方")
	flags.StringVar(&spec.Model, "model", "", "模型")
	return command
}

// saveSettings checks and stores the three keys (runtime.settings.save): unlike the settings page it leaves the chats
// as they are, as the Python command does.
func saveSettings(ctx context.Context, c *cobra.Command, conn *gorm.DB, spec runtime.Spec) error {
	if problems := runtime.Check(ctx, spec, runtime.DefaultPiDir()); len(problems) > 0 {
		fmt.Fprintln(c.ErrOrStderr(), strings.Join(problems, "\n"))
		return exitStatus(2)
	}
	err := conn.Transaction(func(tx *gorm.DB) error {
		for _, entry := range [][2]string{{"runtime", spec.Runtime}, {"provider", spec.Provider}, {"model", spec.Model}} {
			if err := agentrepository.SetSetting(tx, entry[0], entry[1]); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(c.OutOrStdout(), "已保存。")
	return nil
}
