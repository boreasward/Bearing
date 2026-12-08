package runtime

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// One unattended runtime process at a time (runtime/lock.py): a non-blocking flock on <base>/pi.lock, shared by the
// brief session and every chat turn of both the Python and the Go services.

const lockName = "pi.lock"

// RuntimeBase is the base of all runtime files, as an absolute path: the parent of the briefs directory.
func RuntimeBase(cfg config.Assistant) (string, error) {
	envFile := ""
	if _, err := config.RepoRoot(); err != nil {
		envFile = os.DevNull // started outside the repository: there is no .env to read
	}
	briefs, err := config.BriefsDir(cfg, envFile)
	if err != nil {
		return "", err
	}
	return filepath.Dir(briefs), nil
}

// Busy means another session holds the lock; Kind is the kind that was refused.
type Busy struct{ Kind string }

func (b *Busy) Error() string { return "已有 " + b.Kind + " 会话在运行" }

// Acquire takes the lock without waiting and records kind ("brief" or "chat") in the file.
func Acquire(base, kind string) (release func(), err error) {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(base, lockName), os.O_RDWR|os.O_CREATE, 0o644) // not inherited by children
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, &Busy{Kind: kind}
		}
		return nil, err
	}
	if err := file.Truncate(0); err == nil {
		_, err = file.WriteString(kind)
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return sync.OnceFunc(func() { _ = file.Close() }), nil // closing releases the lock
}

// Holder is the kind of session that holds the lock now; false when it is free or was never taken.
func Holder(base string) (string, bool) {
	path := filepath.Join(base, lockName)
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return "", false
	}
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		data, _ := os.ReadFile(path)
		if kind := identity.Strip(string(data)); kind != "" {
			return kind, true
		}
		return "unknown", true
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	return "", false
}
