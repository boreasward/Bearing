package runtime

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// The host does not start Pi itself: it starts its own executable as `pi-guard`, which starts Pi and holds the read
// end of a pipe whose only write end is in the host. The kernel closes that end however the host dies (SIGKILL
// included), so the guard learns of it at once and kills Pi. macOS has no Pdeathsig, and this works on Linux too.
// Only Pi is killed, never its process group: the tool surface Pi started sees its stdin end, finishes the call in
// flight, records it and exits (agent mcp).

// GuardArg is the first argument that turns an executable holding this package into the guard.
const GuardArg = "pi-guard"

// the descriptors the host hands the guard: what ExtraFiles puts after stdin, stdout and stderr
const (
	lifelineFD = 3 // ends when the host closes it or dies: kill Pi
	statusFD   = 4 // why Pi could not be started; closed once it has
)

// The dispatch is here rather than in the commands' main so that every program able to start a Pi turn, test
// binaries included, is also able to be its guard: a program that missed it would run itself instead of Pi.
func init() {
	if len(os.Args) > 2 && os.Args[1] == GuardArg {
		os.Exit(guard(os.Args[2], os.Args[3:]))
	}
}

// guard runs binary until it ends or the host goes away, and exits with its status (137 when it was killed).
func guard(binary string, args []string) int {
	lifeline, status := os.NewFile(lifelineFD, "lifeline"), os.NewFile(statusFD, "status")
	syscall.CloseOnExec(lifelineFD) // neither is Pi's
	syscall.CloseOnExec(statusFD)
	// a signal to the guard (a terminal's, or the host's group being stopped) ends Pi too
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)

	cmd := exec.Command(binary, args...) // its environment and directory are the guard's, which the host chose
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		fmt.Fprint(status, osError(err, binary))
		return 127
	}
	_ = status.Close()

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	orphaned := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, lifeline)
		close(orphaned)
	}()
	var err error
	select {
	case err = <-exited:
	case <-orphaned:
		_ = cmd.Process.Kill()
		err = <-exited
	case <-signals:
		_ = cmd.Process.Kill()
		err = <-exited
	}
	var failed *exec.ExitError
	if errors.As(err, &failed) {
		if state, ok := failed.Sys().(syscall.WaitStatus); ok && state.Signaled() {
			return 128 + int(state.Signal())
		}
		return failed.ExitCode()
	}
	if err != nil {
		return 1
	}
	return 0
}

// guarded is a Pi process under its guard.
type guarded struct {
	cmd      *exec.Cmd
	lifeline *os.File // closing it kills Pi
}

// startGuarded starts binary under the guard, with stdout on the given file; the error of a binary that cannot be
// started is worded as Python words it.
func startGuarded(binary string, args []string, dir string, env []string, stdout *os.File) (*guarded, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	lifeRead, lifeWrite, err := os.Pipe() // both close-on-exec: no other child ever holds the write end
	if err != nil {
		return nil, err
	}
	defer lifeRead.Close()
	statusRead, statusWrite, err := os.Pipe()
	if err != nil {
		_ = lifeWrite.Close()
		return nil, err
	}
	defer statusRead.Close()

	cmd := exec.Command(executable, append([]string{GuardArg, binary}, args...)...)
	cmd.Dir, cmd.Env, cmd.Stdout = dir, env, stdout // stdin and stderr are the null device
	cmd.ExtraFiles = []*os.File{lifeRead, statusWrite}
	err = cmd.Start()
	_ = statusWrite.Close()
	if err != nil {
		_ = lifeWrite.Close()
		return nil, errors.New(osError(err, binary))
	}
	if message, _ := io.ReadAll(statusRead); len(message) > 0 {
		_ = cmd.Wait()
		_ = lifeWrite.Close()
		return nil, errors.New(string(message))
	}
	return &guarded{cmd: cmd, lifeline: lifeWrite}, nil
}
