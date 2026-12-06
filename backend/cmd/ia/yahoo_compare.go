package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo"
	"github.com/boreasward/Bearing/backend/internal/marketdata/datasource/yahoo/yahooparity"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

func newYahooCompareCommand() *cobra.Command {
	var contracts, diffs string
	command := &cobra.Command{
		Use:   "yahoo-compare",
		Short: "联网对照 go-yfinance 与 contracts/yahoo 的 Python 参照（经 HTTPS_PROXY）",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if contracts == "" {
				root, err := config.RepoRoot()
				if err != nil {
					return err
				}
				contracts = filepath.Join(root, "contracts", "yahoo")
			}
			options := yahoo.Options{}
			client, err := yahoo.New(options)
			if err != nil {
				return err
			}
			defer client.Close()
			return runYahooCompare(command.Context(), client, contracts, yahoo.ProxyURL(options), diffs,
				command.OutOrStdout())
		},
	}
	command.Flags().StringVar(&contracts, "contracts", "", "参照目录（默认 <仓库根>/contracts/yahoo）")
	command.Flags().StringVar(&diffs, "diffs", "", "把全部差异写到这个 CSV 文件（报告只列每只前 20 处）")
	return command
}

// runYahooCompare prints the Markdown report and fails when any part of the gate does. diffsPath, when set, gets
// every difference as CSV.
func runYahooCompare(ctx context.Context, f yahooparity.Fetcher, contracts, proxy, diffsPath string, out io.Writer) error {
	report, err := yahooparity.Run(ctx, f, contracts, time.Now())
	if err != nil {
		return err
	}
	report.Proxy = withoutCredentials(proxy)
	if _, err := io.WriteString(out, yahooparity.RenderMarkdown(report)); err != nil {
		return err
	}
	if diffsPath != "" {
		if err := writeDiffs(diffsPath, report); err != nil {
			return err
		}
	}
	if failed := report.Failures(); len(failed) > 0 {
		return fmt.Errorf("对照未通过：%s", strings.Join(failed, "、"))
	}
	return nil
}

func writeDiffs(path string, report yahooparity.Report) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	return errors.Join(yahooparity.WriteDiffsCSV(file, report), file.Close())
}

func withoutCredentials(proxy string) string {
	if proxy == "" {
		return ""
	}
	parsed, err := url.Parse(proxy)
	if err != nil || parsed.Host == "" {
		return "（已设置）"
	}
	parsed.User = nil
	return parsed.String()
}
