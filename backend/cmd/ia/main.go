// Command ia is the operations command of the Go backend; it does not stay running.
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// exitStatus ends the command with that code; what had to be said is already printed.
type exitStatus int

func (e exitStatus) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func newRootCommand() *cobra.Command {
	root := &cobra.Command{
		Use:               "ia",
		Short:             "投资助手 Go 后端的运维命令",
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
	}
	root.AddCommand(newMigrateCommand(), newYahooCompareCommand(), newFactsCommand(), newCollectParityCommand(), newShadowRunCommand(),
		newDailyCommand())
	return root
}

func main() {
	if err := newRootCommand().Execute(); err != nil {
		var status exitStatus
		if errors.As(err, &status) {
			os.Exit(int(status))
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
