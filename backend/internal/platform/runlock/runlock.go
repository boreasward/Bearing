// Package runlock is the lock that lets one unattended model session run at a time (runtime/lock.py): a non-blocking
// flock on <base>/pi.lock, shared by the daily brief and every chat turn of both the Python and the Go services.
//
// The daily job holds it from before the facts job until the last push, while the brief session itself runs in the
// agent service. The job therefore takes a lease: the lock plus a token that is only honoured while the process that
// took it is alive, so that a caller can show the agent whose lock it is without anyone else being able to borrow it.
package runlock

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/boreasward/Bearing/backend/internal/domain/identity"
	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

const (
	lockName  = "pi.lock"
	leaseName = "pi.lock.lease"
	// briefKind is the word Python's daily job writes: whoever reads it answers brief_running.
	briefKind = "brief"
	// leaseWait outlasts a concurrent VerifyLease, which holds the lease file for the length of one system call.
	leaseWait = time.Second
)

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
	return config.ParentDir(briefs), nil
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
	if err := overwrite(file, kind); err != nil {
		_ = file.Close()
		return nil, err
	}
	return sync.OnceFunc(func() { _ = file.Close() }), nil // closing releases the lock
}

func overwrite(file *os.File, content string) error {
	if err := file.Truncate(0); err != nil {
		return err
	}
	_, err := file.WriteAt([]byte(content), 0)
	return err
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

// Lease is the proof that its owner holds the lock.
type Lease struct{ Token string }

// AcquireLease takes the lock as a brief session and then <base>/pi.lock.lease, which holds a random token under its
// own flock: the token is only honoured while this process keeps that second lock.
func AcquireLease(base string) (Lease, func(), error) {
	release, err := Acquire(base, briefKind)
	if err != nil {
		return Lease{}, nil, err
	}
	file, token, err := writeLease(base)
	if err != nil {
		release()
		return Lease{}, nil, err
	}
	return Lease{Token: token}, sync.OnceFunc(func() {
		_ = file.Truncate(0)
		_ = file.Close()
		release()
	}), nil
}

func writeLease(base string) (*os.File, string, error) {
	random := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, random); err != nil {
		return nil, "", err
	}
	token := hex.EncodeToString(random)
	file, err := os.OpenFile(filepath.Join(base, leaseName), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, "", err
	}
	// pi.lock is ours, so only a VerifyLease in passing can be in the way
	deadline := time.Now().Add(leaseWait)
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil || !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		err = &Busy{Kind: briefKind}
	}
	if err == nil {
		err = file.Chmod(0o600) // a file left over from an earlier run keeps its mode otherwise
	}
	if err == nil {
		err = overwrite(file, token)
	}
	if err != nil {
		_ = file.Close()
		return nil, "", err
	}
	return file, token, nil
}

// VerifyLease reports whether token is the lease of whoever holds the lock of base right now.
func VerifyLease(base, token string) bool {
	if token == "" {
		return false
	}
	if kind, held := Holder(base); !held || kind != briefKind {
		return false
	}
	file, err := os.Open(filepath.Join(base, leaseName))
	if err != nil {
		return false
	}
	defer file.Close()
	// a shared lock only fails against the holder's exclusive one, so two verifiers never mistake each other for it
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err == nil {
		return false // nobody holds it: the process that wrote the token is gone
	} else if !errors.Is(err, syscall.EWOULDBLOCK) {
		return false
	}
	stored, err := io.ReadAll(io.LimitReader(file, 1024))
	return err == nil && subtle.ConstantTimeCompare(stored, []byte(token)) == 1
}
