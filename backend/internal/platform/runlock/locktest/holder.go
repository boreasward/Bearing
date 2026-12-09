package locktest

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"sync"
	"testing"
)

type holder struct {
	command *exec.Cmd
	stdin   io.WriteCloser
	once    sync.Once
}

func (h *holder) release() {
	h.once.Do(func() {
		_ = h.stdin.Close()
		_ = h.command.Wait()
	})
}

func startHolder(t testing.TB, path, kind string) *holder {
	t.Helper()
	command := exec.Command(os.Args[0], "-test.run=^$")
	command.Env = append(os.Environ(), Env+"="+path+"\t"+kind)
	command.Stderr = os.Stderr
	stdin, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	h := &holder{command: command, stdin: stdin}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		h.release()
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "held\n" {
		t.Fatalf("the holder of %s did not take the lock: %q %v (does the package call locktest.Serve in TestMain?)", path, line, err)
	}
	return h
}
