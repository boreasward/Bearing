// Package locktest is the test-side stand-in for a process of the Python system that holds pi.lock. Python was the
// other party of the lock until phase 6; its code is gone, but a running Python session or chat turn is still what a
// Go session meets on a machine that has not been cut over, so the tests keep a holder that locks the way it did.
// Tests import this package; nothing else does.
//
// The holder follows investment_assistant/runtime/lock.py (68e8a440, acquire, lines 34–49):
//
//	path.parent.mkdir(parents=True, exist_ok=True)                  line 38
//	fd = os.open(path, os.O_RDWR | os.O_CREAT, 0o644)               line 39
//	fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB), else Busy       line 42
//	os.truncate(fd, 0); os.write(fd, kind.encode("utf-8"))          lines 45–46
//	os.close(fd) releases the lock (flock goes with the open file description)   line 49
//
// A test package that uses Hold calls Serve first thing in TestMain: Hold starts the test binary again, with Env set,
// and that copy is the holder.
//
// This package must not import runlock: runlock's own tests import it.
package locktest

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// Env names the lock file and the kind of the holder, "<pi.lock path>\t<kind>". Serve acts only when it is set.
const Env = "IA_LOCKTEST_HOLD"

// Serve makes this process the holder when Env is set: it takes the lock, says "held" on standard output, waits for
// standard input to close, and exits 0. When the lock is taken it says "busy" and exits 3 (Python's Busy), without
// touching the file. Without Env it returns at once.
func Serve() {
	spec, ok := os.LookupEnv(Env)
	if !ok {
		return
	}
	path, kind, found := strings.Cut(spec, "\t")
	if !found {
		fmt.Fprintf(os.Stderr, "%s must be <path>\\t<kind>\n", Env)
		os.Exit(2)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		fmt.Println("busy")
		os.Exit(3)
	}
	if err := file.Truncate(0); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if _, err := file.WriteString(kind); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	fmt.Println("held")
	_, _ = bufio.NewReader(os.Stdin).ReadByte() // until the test closes our standard input
	_ = file.Close()
	os.Exit(0)
}

// Hold starts a holder of base/pi.lock of the given kind ("brief" or "chat") and returns once it holds the lock.
// release lets it go and waits for it to exit; it is safe to call twice, and t.Cleanup calls it as a backstop.
func Hold(t testing.TB, base, kind string) (release func()) {
	t.Helper()
	holder := startHolder(t, filepath.Join(base, "pi.lock"), kind)
	return holder.release
}
