// Package service is the daily job (daily/job.py): one lock, the facts run, the brief row, the brief session, the
// final brief, the pushes and the weekly report. The facts, the rendering and the session belong to other services;
// this one orders them and keeps the brief row.
package service

import (
	"errors"
	"fmt"
)

// Unavailable is a run that did not start or go on because the database cannot be used.
type Unavailable struct{ Reason string }

func (u *Unavailable) Error() string { return "数据库不可用：" + u.Reason }

// Mismatch is a service that is on another database than this process.
type Mismatch struct{ Service string }

func (m *Mismatch) Error() string {
	return "数据库不一致：" + m.Service + " 连的库与本进程不同"
}

// AgentUnavailable is a session that could not be asked of the agent (the connection failed, it answered something
// other than a finished session, or it was stopping). The day is left as it was, with no signal closed and nothing
// finalised or pushed: a brief without the model's work cannot be completed later, so running again once the agent is
// back does the day.
type AgentUnavailable struct{ Reason string }

func (a *AgentUnavailable) Error() string {
	return "agent 不可用：" + a.Reason + "；当天没有定稿、没有推送，agent 恢复后重跑 ia daily run 即可"
}

// RuntimeMismatch is an agent whose runtime directory is not this process's: the two pi.lock files are not the same
// one, so the lock would not keep a chat and the brief session apart.
type RuntimeMismatch struct{ Own, Agent string }

func (r *RuntimeMismatch) Error() string {
	return "运行时目录不一致：本进程 " + r.Own + "，agent " + r.Agent + "；两边的 pi.lock 不是同一把，拒绝开跑"
}

// PushFailed is a message that did not go out: it is not recorded as pushed, so the next run sends it again.
type PushFailed struct {
	Kind   string // 简报, 错误通知 or 周报
	Reason string // never the address it was sent to
}

func (p *PushFailed) Error() string { return fmt.Sprintf("推送失败：%s：%s", p.Kind, p.Reason) }

// ExitCode is the command's exit code (daily/__main__.py): 0 a brief, 1 an error day or a failed step, 2 the database
// cannot be used, 3 another session is running.
func ExitCode(r RunResult, err error) int {
	var unavailable *Unavailable
	var mismatch *Mismatch
	switch {
	case errors.As(err, &unavailable), errors.As(err, &mismatch):
		return 2
	case err != nil, r.Status == "error":
		return 1
	case r.Status == "busy":
		return 3
	}
	return 0
}
