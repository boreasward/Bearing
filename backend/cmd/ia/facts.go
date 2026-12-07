package main

// ia facts: the facts job and its draft (python -m investment_assistant.facts). What it prints, where, and the exit
// codes are the Python command's.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"
	"gorm.io/gorm"

	marketclient "github.com/boreasward/Bearing/backend/internal/clients/marketdata"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
	"github.com/boreasward/Bearing/backend/internal/platform/db"
	"github.com/boreasward/Bearing/backend/internal/platform/universe"
	"github.com/boreasward/Bearing/backend/internal/research/facts"
	"github.com/boreasward/Bearing/backend/internal/research/repository"
)

var triggers = []string{"scheduled", "manual_batch"}

// factsSetup is the job without its database, and where the database is.
type factsSetup struct {
	databaseURL string
	job         facts.Job
}

func setupFacts() (factsSetup, error) {
	var out factsSetup
	cfg, err := config.Load("")
	if err != nil {
		return out, err
	}
	assistant, err := config.LoadAssistant("")
	if err != nil {
		return out, err
	}
	credentials, err := config.LoadCredentials("")
	if err != nil {
		return out, err
	}
	briefs, err := config.BriefsDir(assistant, "")
	if err != nil {
		return out, err
	}
	root, err := config.RepoRoot()
	if err != nil {
		return out, err
	}
	out.databaseURL = cfg.DatabaseURL
	out.job = facts.Job{Marketdata: marketclient.New("http://"+cfg.MarketdataAddr, nil), Config: assistant,
		BriefsDir: briefs, UniversePath: filepath.Join(root, universe.DefaultPath),
		FREDConfigured: credentials.FREDAPIKey != "", Clock: func() time.Time { return time.Now().UTC() }}
	return out, nil
}

// openDatabase never puts the URL into an error.
func openDatabase(url string) (*gorm.DB, func(), error) {
	if url == "" {
		return nil, nil, &facts.Unavailable{Reason: "数据库未配置"}
	}
	conn, err := db.Open(url)
	if err != nil {
		return nil, nil, &facts.Unavailable{Reason: "数据库不可达"}
	}
	return conn, func() {
		if pool, err := conn.DB(); err == nil {
			_ = pool.Close()
		}
	}, nil
}

// reportUnavailable turns an unavailable database into its line and exit code 2.
func reportUnavailable(stderr io.Writer, err error) error {
	var unavailable *facts.Unavailable
	if !errors.As(err, &unavailable) {
		return err
	}
	fmt.Fprintf(stderr, "数据库不可用：%s\n", unavailable.Reason)
	return exitStatus(2)
}

// pythonLine writes value as json.dumps(value, ensure_ascii=False) does: the keys in their order, a space after each
// comma and colon, text left unescaped.
func pythonLine(out io.Writer, value any) error {
	var compact bytes.Buffer
	encoder := json.NewEncoder(&compact)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return err
	}
	line := make([]byte, 0, compact.Len()+compact.Len()/8)
	quoted, escaped := false, false
	for _, c := range compact.Bytes() {
		line = append(line, c)
		switch {
		case escaped:
			escaped = false
		case quoted:
			quoted, escaped = c != '"', c == '\\'
		case c == '"':
			quoted = true
		case c == ',' || c == ':':
			line = append(line, ' ')
		}
	}
	_, err := out.Write(line)
	return err
}

func newFactsCommand() *cobra.Command {
	command := &cobra.Command{Use: "facts", Short: "每日事实任务：跑一天的采集与体检，或查看草稿"}
	command.AddCommand(newFactsRunCommand(), newFactsShowCommand())
	return command
}

func newFactsRunCommand() *cobra.Command {
	var noCollect bool
	var trigger, at string
	command := &cobra.Command{
		Use:   "run",
		Short: "跑一次事实任务（默认先经 marketdata 采集再计算）",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if trigger != triggers[0] && trigger != triggers[1] {
				fmt.Fprintf(command.ErrOrStderr(), "argument --trigger: invalid choice: '%s' (choose from '%s', '%s')\n",
					trigger, triggers[0], triggers[1])
				return exitStatus(2)
			}
			now := time.Now().UTC()
			if at != "" {
				parsed, err := time.Parse(time.RFC3339, at)
				if err != nil {
					return fmt.Errorf("--now: %w", err)
				}
				now = parsed.UTC()
			}
			setup, err := setupFacts()
			if err != nil {
				return err
			}
			conn, closeDB, err := openDatabase(setup.databaseURL)
			if err != nil {
				return reportUnavailable(command.ErrOrStderr(), err)
			}
			defer closeDB()
			setup.job.DB = conn
			result, err := setup.job.Run(command.Context(), now, trigger, !noCollect)
			if err != nil {
				return reportUnavailable(command.ErrOrStderr(), err)
			}
			if err := pythonLine(command.OutOrStdout(), result); err != nil {
				return err
			}
			if result.Status != "ok" {
				return exitStatus(1)
			}
			return nil
		},
	}
	command.Flags().BoolVar(&noCollect, "no-collect", false, "跳过采集，直接用库里已有的数据")
	command.Flags().StringVar(&trigger, "trigger", "manual_batch", "写进运行记录的触发来源：scheduled 或 manual_batch")
	// for comparing a run with the Python one on the same data: everything is cut off at this moment
	command.Flags().StringVar(&at, "now", "", "按这个时刻运行（RFC 3339）")
	if err := command.Flags().MarkHidden("now"); err != nil {
		panic(err)
	}
	return command
}

func newFactsShowCommand() *cobra.Command {
	var day string
	command := &cobra.Command{
		Use:   "show",
		Short: "打印某交易日最新一条运行的草稿",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			var session *time.Time
			if day != "" {
				parsed, err := time.Parse(time.DateOnly, day)
				if err != nil {
					return fmt.Errorf("--session: %w", err)
				}
				session = &parsed
			}
			cfg, err := config.Load("")
			if err != nil {
				return err
			}
			conn, closeDB, err := openDatabase(cfg.DatabaseURL)
			if err != nil {
				return reportUnavailable(command.ErrOrStderr(), err)
			}
			defer closeDB()
			var draft *string
			err = facts.Transaction(command.Context(), conn, true, func(tx *gorm.DB) error {
				run, err := repository.LatestRun(tx, session)
				if run != nil {
					draft = &run.DraftMD
				}
				return err
			})
			if err != nil {
				return reportUnavailable(command.ErrOrStderr(), err)
			}
			if draft == nil {
				fmt.Fprintln(command.OutOrStdout(), "还没有运行记录。")
				return exitStatus(1)
			}
			_, err = io.WriteString(command.OutOrStdout(), *draft)
			return err
		},
	}
	command.Flags().StringVar(&day, "session", "", "交易日 YYYY-MM-DD，缺省为最新一条运行")
	return command
}
