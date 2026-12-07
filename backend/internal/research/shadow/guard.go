// Package shadow is the comparison of a shadow run (`ia shadow-run`): the same dump of the database restored twice,
// the facts job run once by Python and once by Go, and everything it produced compared.
package shadow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

// CheckDump accepts only a pg_dump custom-format archive (pg_dump -Fc). A plain SQL dump is run by psql, where a
// \connect line would write into whatever database it names; pg_restore of an archive stays in the one it is given.
func CheckDump(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("读不到 dump 文件：%w", err)
	}
	defer file.Close()
	magic := make([]byte, 5)
	if _, err := io.ReadFull(file, magic); err != nil || !bytes.Equal(magic, []byte("PGDMP")) {
		return errors.New("dump 文件不是 pg_dump 的自定义格式，请用 pg_dump -Fc 导出")
	}
	return nil
}

// Restore loads the archive into the database at url (a throwaway one the caller created). Owners and grants of the
// source are left out. env is the child's environment.
func Restore(ctx context.Context, dump, url string, env []string) error {
	command := exec.CommandContext(ctx, "pg_restore", "--no-owner", "--no-privileges", "--exit-on-error",
		"--dbname", url, dump)
	command.Env = env
	var stderr strings.Builder
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return fmt.Errorf("pg_restore 失败：%w：%s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
