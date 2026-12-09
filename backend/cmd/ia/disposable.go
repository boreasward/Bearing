package main

// The throwaway databases of the comparison command (shadow-run). Only the shared disposable
// server is ever used: a loopback address, port 55433, and a run's test database workbench_test_p<N> or one of its
// p<N>_* databases. The commands name their own databases with the same p<N>_, create them and drop them again; one that
// already exists is left alone.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/boreasward/Bearing/backend/internal/platform/db"
)

const disposablePort = "55433"

// defaultServer is what shadow-run uses when --server is not given: the test database of this phase.
const defaultServer = "postgresql://test@127.0.0.1:" + disposablePort + "/workbench_test_p6"

var (
	disposableName = regexp.MustCompile(`^(?:workbench_test_p([0-9]+)|p([0-9]+)_[a-z0-9_]+)$`)
	ownSuffix      = regexp.MustCompile(`^[a-z0-9_]+$`)
)

// disposableServer is an accepted server; admin is the database it was named with, prefix what the databases created
// for it start with.
type disposableServer struct {
	admin  string
	url    url.URL
	prefix string
}

// Own is the name of a database a command creates on this server.
func (s disposableServer) Own(suffix string) string { return s.prefix + suffix }

func openDisposableServer(raw string) (disposableServer, error) {
	refuse := func(why string) (disposableServer, error) {
		return disposableServer{}, fmt.Errorf("拒绝使用这个数据库地址：%s（只接受 127.0.0.1 / localhost 端口 %s 上的 workbench_test_p<期号> 或 p<期号>_* 库）",
			why, disposablePort)
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "postgresql" && parsed.Scheme != "postgres") {
		return refuse("不是 postgresql:// 地址")
	}
	if host := parsed.Hostname(); (host != "127.0.0.1" && host != "localhost") || strings.Contains(parsed.Host, ",") {
		return refuse("主机不是本机回环地址")
	}
	if parsed.Port() != disposablePort {
		return refuse("端口不是 " + disposablePort)
	}
	name := strings.TrimPrefix(parsed.Path, "/")
	phase := disposableName.FindStringSubmatch(name)
	if phase == nil {
		return refuse(fmt.Sprintf("库名 %q 不在允许范围", name))
	}
	for key := range parsed.Query() {
		if key != "sslmode" { // host, dbname, service and the like would point somewhere else
			return refuse("不接受地址参数 " + key)
		}
	}
	return disposableServer{admin: raw, url: *parsed, prefix: "p" + phase[1] + phase[2] + "_"}, nil
}

// URL is the address of another database of the same server.
func (s disposableServer) URL(name string) string {
	out := s.url
	out.Path = "/" + name
	return out.String()
}

func closeConn(conn *gorm.DB) {
	if pool, err := conn.DB(); err == nil {
		_ = pool.Close()
	}
}

func (s disposableServer) exec(ctx context.Context, statement string) error {
	conn, err := db.Open(s.admin)
	if err != nil {
		return errors.New("一次性库不可达")
	}
	defer closeConn(conn)
	return conn.WithContext(ctx).Exec(statement).Error
}

// Create makes a new database of this server's own and returns its address and what drops it (also while connections are open, and
// after the command's context was cancelled).
func (s disposableServer) Create(ctx context.Context, name string) (string, func() error, error) {
	if suffix, own := strings.CutPrefix(name, s.prefix); !own || !ownSuffix.MatchString(suffix) {
		return "", nil, fmt.Errorf("只能创建 %s* 库，不是 %q", s.prefix, name)
	}
	if err := s.exec(ctx, `CREATE DATABASE "`+name+`"`); err != nil {
		return "", nil, fmt.Errorf("创建一次性库 %s 失败（已存在时请确认没有别的对照在跑，再手工删掉）：%w", name, err)
	}
	drop := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		return s.exec(ctx, `DROP DATABASE "`+name+`" WITH (FORCE)`)
	}
	return s.URL(name), drop, nil
}

// dropOwn drops a database this command created; failing to is added to the command's error.
func dropOwn(failure *error, name string, drop func() error) {
	if err := drop(); err != nil {
		*failure = errors.Join(*failure, fmt.Errorf("删除一次性库失败，请手工删掉 %s：%w", name, err))
	}
}

// childEnv is the environment of a child process: this one without any database or runtime setting that could point
// it elsewhere (PG*, INVESTMENT_ASSISTANT_*), plus the given values.
func childEnv(set map[string]string) []string {
	var out []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := set[name]; replaced || strings.HasPrefix(name, "PG") ||
			strings.HasPrefix(name, "INVESTMENT_ASSISTANT_") {
			continue
		}
		out = append(out, entry)
	}
	var added []string
	for name, value := range set {
		added = append(added, name+"="+value)
	}
	slices.Sort(added)
	return append(out, added...)
}
