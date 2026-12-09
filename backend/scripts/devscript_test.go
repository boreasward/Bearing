// Package scripts_test checks the shell scripts of backend/scripts.
package scripts_test

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

const realLooking = "postgresql://investment:secret@127.0.0.1:5432/investment_assistant"

// dev.sh starts services that write: it only takes a disposable database named in the process environment, and says so
// before anything is built or started.
func TestDevScriptGuards(t *testing.T) {
	script, err := os.ReadFile("dev.sh")
	if err != nil {
		t.Fatal(err)
	}
	// a copy in a repository of its own, whose .env names a real database, with a "go" that records being called
	root := t.TempDir()
	for _, dir := range []string{"backend/scripts", "tools", "migrations"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	built := filepath.Join(root, "built")
	for name, file := range map[string]struct {
		content string
		mode    os.FileMode
	}{
		"backend/scripts/dev.sh": {string(script), 0o700},
		".env":                   {"INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p4_from_dotenv\n", 0o600},
		"tools/go":               {"#!/bin/sh\ntouch '" + built + "'\nexit 1\n", 0o700},
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(file.content), file.mode); err != nil {
			t.Fatal(err)
		}
	}
	run := func(url *string) (int, string) {
		command := exec.Command("bash", filepath.Join(root, "backend/scripts/dev.sh"))
		command.Env = []string{"PATH=" + filepath.Join(root, "tools") + ":/usr/bin:/bin", "HOME=" + root, "IA_DEV_DRY_RUN=1"}
		if url != nil {
			command.Env = append(command.Env, "INVESTMENT_ASSISTANT_DATABASE_URL="+*url)
		}
		var stderr strings.Builder
		command.Stderr = &stderr
		err := command.Run()
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), stderr.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, stderr.String()
	}

	refused := map[string]*string{"not given": nil}
	for name, url := range map[string]string{
		"empty":                "",
		"port 5432":            realLooking,
		"default port":         "postgresql://test@127.0.0.1/p4_dev",
		"another host":         "postgresql://test@db.example:55433/p4_dev",
		"a second host":        "postgresql://test@127.0.0.1:55433,db.example:5432/p4_dev",
		"host in the query":    "postgresql://test@127.0.0.1:55433/p4_dev?host=db.example",
		"port in the query":    "postgresql://test@127.0.0.1:55433/p4_dev?sslmode=disable&port=5432",
		"local looking prefix": "postgresql://test@127.0.0.1:55433@db.example/p4_dev",
		"key value form":       "host=127.0.0.1 port=55433 dbname=p4_dev",
	} {
		refused[name] = &url
	}
	for name, url := range refused {
		code, stderr := run(url)
		if code == 0 || !strings.Contains(stderr, "55433") {
			t.Errorf("%s: exit %d, stderr %q", name, code, stderr)
		}
		if strings.Contains(stderr, "secret") {
			t.Errorf("%s: the password is in the message", name)
		}
	}

	for _, url := range []string{
		"postgresql://test@127.0.0.1:55433/p4_dev",
		"postgres://test:pw@localhost:55433/p4_dev?sslmode=disable",
	} {
		if code, stderr := run(&url); code != 0 {
			t.Errorf("%s: exit %d, stderr %q", url, code, stderr)
		}
	}
	if _, err := os.Stat(built); err == nil {
		t.Error("something was built: the checks must come first")
	}
}

// pi-smoke.sh would start a real Pi on a real model: it refuses any database but a disposable one, and --dry-run says
// what it would do without building, connecting or starting anything.
func TestPiSmokeGuards(t *testing.T) {
	script, err := os.ReadFile("pi-smoke.sh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, dir := range []string{"backend/scripts", "tools", "migrations"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	used := filepath.Join(root, "used")
	files := map[string]string{
		"backend/scripts/pi-smoke.sh": string(script),
		".env":                        "INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p4_from_dotenv\n",
	}
	for _, tool := range []string{"go", "psql", "curl"} {
		files["tools/"+tool] = "#!/bin/sh\necho " + tool + " >>'" + used + "'\nexit 1\n"
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	run := func(url string, extra []string, args ...string) (int, string) {
		command := exec.Command("bash", append([]string{filepath.Join(root, "backend/scripts/pi-smoke.sh")}, args...)...)
		command.Env = append([]string{"PATH=" + filepath.Join(root, "tools") + ":/usr/bin:/bin", "HOME=" + root}, extra...)
		if url != "" {
			command.Env = append(command.Env, "INVESTMENT_ASSISTANT_DATABASE_URL="+url)
		}
		var output strings.Builder
		command.Stdout, command.Stderr = &output, &output
		err := command.Run()
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), output.String()
		}
		if err != nil {
			t.Fatal(err)
		}
		return 0, output.String()
	}
	model := []string{"IA_SMOKE_PROVIDER=example", "IA_SMOKE_MODEL=example-model"}

	for name, url := range map[string]string{
		"not given":         "", // the .env of the repository does not count
		"port 5432":         realLooking,
		"another host":      "postgresql://test@db.example:55433/p4_smoke",
		"host in the query": "postgresql://test@127.0.0.1:55433/p4_smoke?host=db.example",
	} {
		for _, args := range [][]string{nil, {"--dry-run"}} {
			code, output := run(url, model, args...)
			if code == 0 || !strings.Contains(output, "55433") || strings.Contains(output, "secret") {
				t.Errorf("%s %v: exit %d, output %q", name, args, code, output)
			}
		}
	}

	const disposable = "postgresql://test@127.0.0.1:55433/p4_smoke"
	// unless one is named for it, the assistant configuration is an empty one of its own: a briefs_dir of the user's
	// configuration would put the working directories and the lock of the smoke run among the real ones
	if code, output := run(disposable, nil, "--dry-run"); code != 0 || !strings.Contains(output, "agent brief run") ||
		!strings.Contains(output, filepath.Join(".local", "pi-smoke", "config.json")) {
		t.Errorf("dry run: exit %d, output %q", code, output)
	}
	if _, output := run(disposable, []string{"INVESTMENT_ASSISTANT_CONFIG=/somewhere/assistant.json"}, "--dry-run"); !strings.Contains(output, "/somewhere/assistant.json") {
		t.Errorf("a named configuration: %q", output)
	}
	if code, output := run(disposable, nil); code == 0 || !strings.Contains(output, "IA_SMOKE_MODEL") {
		t.Errorf("no model named: exit %d, output %q", code, output)
	}
	if code, output := run(disposable, model, "everything"); code == 0 || !strings.Contains(output, "brief") {
		t.Errorf("unknown mode: exit %d, output %q", code, output)
	}
	if content, err := os.ReadFile(used); err == nil {
		t.Errorf("the guards and the dry run used %q", content)
	}
}

// dev.sh starts every service, the scheduler among them, checks them, and runs no daily job: stand-ins for go and curl
// record what was asked of them.
func TestDevScriptStartsEveryService(t *testing.T) {
	script, err := os.ReadFile("dev.sh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for _, dir := range []string{"backend/scripts", "tools"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	record := filepath.Join(root, "record")
	for name, content := range map[string]string{
		"backend/scripts/dev.sh": string(script),
		// `go build -o bin/ ./cmd/x …` leaves a binary per command that records itself and waits
		"tools/go": `#!/bin/sh
echo "go $*" >>'` + record + `'
mkdir -p bin
for arg in "$@"; do
  case "$arg" in
    ./cmd/*) printf '#!/bin/sh\necho "start %s $*" >>"` + record + `"\nexec sleep 30\n' "${arg#./cmd/}" >"bin/${arg#./cmd/}"; chmod +x "bin/${arg#./cmd/}" ;;
  esac
done
`,
		"tools/curl": `#!/bin/sh
echo "curl $*" >>'` + record + `'
case "$*" in *-w*) printf '{}\n200' ;; esac
`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	environment := []string{"PATH=" + filepath.Join(root, "tools") + ":/usr/bin:/bin", "HOME=" + root,
		"INVESTMENT_ASSISTANT_DATABASE_URL=postgresql://test@127.0.0.1:55433/p5_dev"}
	addresses := map[string]string{}
	for _, name := range []string{"IA_SERVER_PORT", "IA_MARKETDATA_ADDR", "IA_RESEARCH_ADDR", "IA_PORTFOLIO_ADDR",
		"IA_AGENT_ADDR", "IA_SCHEDULER_ADDR"} {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := listener.Addr().String()
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		addresses[name] = address
		if name == "IA_SERVER_PORT" {
			address = address[strings.LastIndex(address, ":")+1:]
		}
		environment = append(environment, name+"="+address)
	}

	command := exec.Command("bash", filepath.Join(root, "backend/scripts/dev.sh"))
	command.Env = environment
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL) })
	ready := make(chan bool, 1)
	go func() {
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			if strings.Contains(lines.Text(), "全部服务已就绪") {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("dev.sh ended before it was ready")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("dev.sh was not ready in time")
	}
	// the stand-in for curl answers at once, so dev.sh can be ready before the services it has started in the background
	// have recorded themselves: stopping it now would end them unrecorded. One that never does is reported below.
	services := []string{"gateway", "marketdata", "research", "portfolio", "agent", "scheduler"}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		content, _ := os.ReadFile(record)
		if !slices.ContainsFunc(services, func(service string) bool {
			return !strings.Contains(string(content), "start "+service+" \n")
		}) {
			break
		}
	}
	if err := command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Errorf("stopping: %v", err)
	}

	content, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	said := string(content)
	for _, service := range services {
		if !strings.Contains(said, "start "+service+" \n") {
			t.Errorf("%s was not started:\n%s", service, said)
		}
	}
	if !strings.Contains(said, "http://"+addresses["IA_SCHEDULER_ADDR"]+"/internal/healthz") {
		t.Errorf("the scheduler was not checked:\n%s", said)
	}
	if strings.Contains(said, "daily") || strings.Contains(said, "start ia") {
		t.Errorf("starting the services ran or triggered the daily job:\n%s", said)
	}
}
