package scripts_test

// The deployment templates of deploy/ and the script that renders them. Nothing here is installed or loaded: the
// script is only ever pointed at temporary directories, with a HOME of its own.

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var residents = []string{"agent", "gateway", "marketdata", "portfolio", "research", "scheduler"}

const labelPrefix = "local.investment-assistant.go."

func repository(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// render runs deploy/render.sh of root with a HOME of its own.
func render(t *testing.T, root, home string, args ...string) (string, error) {
	t.Helper()
	command := exec.Command("/bin/bash", append([]string{filepath.Join(root, "deploy", "render.sh")}, args...)...)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
	command.Dir = home
	out, err := command.CombinedOutput()
	return string(out), err
}

func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			name, _ := filepath.Rel(dir, path)
			out = append(out, filepath.ToSlash(name))
		}
		return err
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func expectedUnits() []string {
	out := []string{"launchd/" + labelPrefix + "daily.plist", "systemd/investment-assistant-go-daily.service",
		"systemd/investment-assistant-go-daily.timer"}
	for _, name := range residents {
		out = append(out, "launchd/"+labelPrefix+name+".plist", "systemd/investment-assistant-go-"+name+".service")
	}
	slices.Sort(out)
	return out
}

func lint(t *testing.T, paths []string) {
	t.Helper()
	if _, err := exec.LookPath("plutil"); err != nil {
		t.Log("no plutil on this machine: the plists are not linted")
		return
	}
	if out, err := exec.Command("plutil", append([]string{"-lint"}, paths...)...).CombinedOutput(); err != nil {
		t.Errorf("plutil: %v\n%s", err, out)
	}
}

// AC-52 and AC-53.
func TestRenderTemplates(t *testing.T) {
	root, work := repository(t), t.TempDir()
	home := filepath.Join(work, "home")
	agents := filepath.Join(home, "Library", "LaunchAgents")
	if err := os.MkdirAll(agents, 0o700); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(work, "out dir")
	if output, err := render(t, root, home, "--repo", "/srv/my repo", "--home", "/home/a&b", "--out", out); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	if got := files(t, out); !slices.Equal(got, expectedUnits()) {
		t.Fatalf("rendered %v", got)
	}
	placeholder := regexp.MustCompile(`__[A-Z][A-Z_]*__`)
	var plists, sources []string
	for _, name := range files(t, out) {
		content := read(t, filepath.Join(out, name))
		if found := placeholder.FindString(content); found != "" {
			t.Errorf("%s keeps %s", name, found)
		}
		if strings.HasSuffix(name, ".plist") {
			plists = append(plists, filepath.Join(out, name))
			sources = append(sources, filepath.Join(root, "deploy", name))
			if strings.Contains(content, "/home/a&b") || !strings.Contains(content, "/home/a&amp;b") {
				t.Errorf("%s: the path is not escaped for XML", name)
			}
		} else if strings.HasSuffix(name, ".service") && !strings.Contains(content, "/srv/my repo") {
			t.Errorf("%s: no repository path", name)
		}
	}
	lint(t, append(plists, sources...))

	link := filepath.Join(work, "innocent")
	if err := os.Symlink(agents, link); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(agents, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(work, "deep")
	if err := os.Symlink(filepath.Join(agents, "sub"), deep); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(work, "other-home")
	if err := os.MkdirAll(filepath.Join(elsewhere, "Library", "LaunchAgents"), 0o700); err != nil {
		t.Fatal(err)
	}
	targets := []string{agents, agents + "/", filepath.Join(agents, "new", "er"), link, filepath.Join(link, "new"), deep,
		filepath.Join(elsewhere, "Library", "LaunchAgents"), filepath.Join(work, "nowhere") + "/../home/Library/LaunchAgents"}
	if _, err := os.Stat(filepath.Join(home, "library")); err == nil { // a file system that ignores case
		targets = append(targets, filepath.Join(home, "library", "launchagents"))
	}
	for _, target := range targets {
		if output, err := render(t, root, home, "--repo", "/srv/ia", "--home", elsewhere, "--out", target); err == nil {
			t.Errorf("%s was not refused: %s", target, output)
		}
	}
	for _, dir := range []string{agents, filepath.Join(elsewhere, "Library", "LaunchAgents")} {
		if got := files(t, dir); len(got) != 0 {
			t.Errorf("written into %s: %v", dir, got)
		}
	}
	for _, args := range [][]string{{}, {"--repo", "/srv/ia"}, {"--home", "/h"}, {"--repo", "relative", "--home", "/h"},
		{"--repo", "/srv/ia", "--home", "/h", "--load"}} {
		if output, err := render(t, root, home, args...); err == nil {
			t.Errorf("%v was accepted: %s", args, output)
		}
	}
	if strings.Contains(read(t, filepath.Join(root, "deploy", "render.sh")), "launchctl") {
		t.Error("the script loads nothing and does not name the command that would")
	}

	// without --out it writes under .local of its own repository
	copyRoot := filepath.Join(work, "copy")
	for _, name := range append(expectedUnits(), "render.sh") {
		target := filepath.Join(copyRoot, "deploy", name)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(read(t, filepath.Join(root, "deploy", name))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if output, err := render(t, copyRoot, home, "--repo", "/srv/ia", "--home", "/h"); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	if got := files(t, filepath.Join(copyRoot, ".local", "deploy")); !slices.Equal(got, expectedUnits()) {
		t.Errorf("default output: %v", got)
	}
}

type launchAgent struct {
	Label                 string
	ProgramArguments      []string
	WorkingDirectory      string
	RunAtLoad             bool
	KeepAlive             bool
	AbandonProcessGroup   bool
	StartCalendarInterval []struct{ Weekday, Hour, Minute int }
	EnvironmentVariables  map[string]string
	StandardOutPath       string
	StandardErrorPath     string
}

func rendered(t *testing.T) string {
	t.Helper()
	work := t.TempDir()
	if output, err := render(t, repository(t), work, "--repo", "/srv/ia", "--home", "/home/u", "--out",
		filepath.Join(work, "out")); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	return filepath.Join(work, "out")
}

var addresses = map[string]string{"IA_MARKETDATA_ADDR": "127.0.0.1:8791", "IA_RESEARCH_ADDR": "127.0.0.1:8792",
	"IA_PORTFOLIO_ADDR": "127.0.0.1:8793", "IA_AGENT_ADDR": "127.0.0.1:8794", "IA_SCHEDULER_ADDR": "127.0.0.1:8795"}

// AC-47 and AC-48.
func TestTemplatesContent(t *testing.T) {
	if _, err := exec.LookPath("plutil"); err != nil {
		t.Skip("no plutil to read a plist with")
	}
	out := rendered(t)
	const base = "/home/u/Library/Application Support/investment-assistant"
	for _, name := range append([]string{"daily"}, residents...) {
		data, err := exec.Command("plutil", "-convert", "json", "-o", "-",
			filepath.Join(out, "launchd", labelPrefix+name+".plist")).Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var agent launchAgent
		if err := json.Unmarshal(data, &agent); err != nil {
			t.Fatal(err)
		}
		environment := agent.EnvironmentVariables
		if agent.Label != labelPrefix+name || agent.WorkingDirectory != "/srv/ia" ||
			environment["INVESTMENT_ASSISTANT_RUNTIME_BASE"] != base ||
			agent.StandardOutPath != base+"/logs/go-"+name+".stdout.log" ||
			agent.StandardErrorPath != base+"/logs/go-"+name+".stderr.log" {
			t.Errorf("%s: %+v", name, agent)
		}
		for key, value := range addresses {
			if environment[key] != value {
				t.Errorf("%s: %s = %q", name, key, environment[key])
			}
		}
		if name == "daily" {
			if !slices.Equal(agent.ProgramArguments, []string{"/srv/ia/backend/bin/ia", "daily", "run", "--env-file", "/srv/ia/.env"}) ||
				agent.RunAtLoad || agent.KeepAlive || len(agent.StartCalendarInterval) != 5 {
				t.Errorf("daily: %+v", agent)
			}
			if environment["INVESTMENT_ASSISTANT_AGY_BIN"] != "/home/u/.local/bin/agy" ||
				environment["INVESTMENT_ASSISTANT_AGY_HOME"] != "/home/u" {
				t.Errorf("daily agy env: %v", environment)
			}
			for i, at := range agent.StartCalendarInterval {
				if at.Weekday != i+2 || at.Hour != 11 || at.Minute != 30 {
					t.Errorf("daily at %+v", at)
				}
			}
			continue
		}
		if !slices.Equal(agent.ProgramArguments, []string{"/srv/ia/backend/bin/" + name}) || !agent.RunAtLoad || !agent.KeepAlive {
			t.Errorf("%s: %+v", name, agent)
		}
		// the gateway agent always binds the loopback address, whatever .env says
		if name == "gateway" && environment["HERMES_DASHBOARD_HOST"] != "127.0.0.1" {
			t.Errorf("gateway: the bind address is left to .env: %v", environment)
		}
		if name == "gateway" && (environment["IA_SERVER_PORT"] != "8787" || environment["IA_STATIC_DIR"] != "/srv/ia/frontend/dist") {
			t.Errorf("gateway: %v", environment)
		}
		if name == "agent" && (!agent.AbandonProcessGroup || environment["PI_CODING_AGENT_DIR"] != "/home/u/.pi-ia" ||
			environment["INVESTMENT_ASSISTANT_AGY_BIN"] != "/home/u/.local/bin/agy" ||
			environment["INVESTMENT_ASSISTANT_AGY_HOME"] != "/home/u" ||
			!strings.HasPrefix(environment["PATH"], "/home/u/.local/bin:")) {
			t.Errorf("agent: %+v", agent)
		}
	}
}

// No template carries a secret; the services read them from the repository's .env.
func TestTemplatesCarryNoSecrets(t *testing.T) {
	root := repository(t)
	paths := []string{
		filepath.Join(root, "Dockerfile"),
		filepath.Join(root, "deploy", "docker-compose.yml"),
		filepath.Join(root, "deploy", "pm2", "ecosystem.config.cjs"),
	}
	for _, name := range expectedUnits() {
		paths = append(paths, filepath.Join(root, "deploy", name))
	}
	secret := regexp.MustCompile(`(?i)postgres(ql)?://|webhook|discord\.com|SERVER_PWD=|PASSWORD=|API_KEY=`)
	for _, path := range paths {
		if found := secret.FindString(read(t, path)); found != "" {
			t.Errorf("%s: %q", path, found)
		}
	}
}

// AC-49.
func TestSystemdUnits(t *testing.T) {
	out := rendered(t)
	has := func(file string, lines ...string) {
		content := strings.Split(read(t, filepath.Join(out, "systemd", file)), "\n")
		for _, line := range lines {
			if !slices.Contains(content, line) {
				t.Errorf("%s has no line %q", file, line)
			}
		}
	}
	shared := []string{"WorkingDirectory=/srv/ia",
		`Environment="INVESTMENT_ASSISTANT_RUNTIME_BASE=/home/u/.local/share/investment-assistant"`}
	for key, value := range addresses {
		shared = append(shared, "Environment="+key+"="+value)
	}
	for _, name := range residents {
		file := "investment-assistant-go-" + name + ".service"
		has(file, append([]string{`ExecStart="/srv/ia/backend/bin/` + name + `"`, "Restart=always", "WantedBy=default.target"}, shared...)...)
	}
	// stopping the agent must leave a tool call in flight to finish (docs/operations/go-agent.md)
	has("investment-assistant-go-agent.service", "KillMode=process")
	has("investment-assistant-go-gateway.service", "Environment=IA_SERVER_PORT=8787", `Environment="IA_STATIC_DIR=/srv/ia/frontend/dist"`)
	has("investment-assistant-go-daily.service", append([]string{"Type=oneshot",
		`ExecStart="/srv/ia/backend/bin/ia" daily run --env-file "/srv/ia/.env"`}, shared...)...)
	// Persistent=true runs the daily job at boot, possibly before the services are up: it has to wait for all six
	for _, directive := range []string{"After=", "Wants="} {
		line := ""
		for _, l := range strings.Split(read(t, filepath.Join(out, "systemd", "investment-assistant-go-daily.service")), "\n") {
			if strings.HasPrefix(l, directive) {
				line += " " + strings.TrimPrefix(l, directive)
			}
		}
		for _, name := range residents {
			if !slices.Contains(strings.Fields(line), "investment-assistant-go-"+name+".service") {
				t.Errorf("daily unit: %s does not list the %s service", directive, name)
			}
		}
	}
	// the time zone is part of the calendar expression: a [Timer] section has no key for it
	has("investment-assistant-go-daily.timer", "OnCalendar=Tue..Sat *-*-* 11:30:00 Asia/Shanghai", "Persistent=true",
		"WantedBy=timers.target")
}

// AC-50, as far as it goes without a Docker daemon: the file is read as YAML, anchors and merge keys resolved.
func TestComposeFile(t *testing.T) {
	root := repository(t)
	var compose struct {
		Services map[string]struct {
			Command     []string          `yaml:"command"`
			NetworkMode string            `yaml:"network_mode"`
			Image       string            `yaml:"image"`
			Environment map[string]string `yaml:"environment"`
			Volumes     []string          `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(read(t, filepath.Join(root, "deploy", "docker-compose.yml"))), &compose); err != nil {
		t.Fatal(err)
	}
	if len(compose.Services) != 7 {
		t.Fatalf("%d services", len(compose.Services))
	}
	for _, name := range append([]string{"daily"}, residents...) {
		service := compose.Services[name]
		want := []string{"/app/backend/bin/" + name}
		if name == "daily" {
			want = []string{"/app/backend/bin/ia", "daily", "run"}
		}
		if !slices.Equal(service.Command, want) || service.NetworkMode != "host" || service.Image != "investment-assistant-go:local" {
			t.Errorf("%s: %+v", name, service)
		}
		for key, value := range addresses {
			if service.Environment[key] != value { // loopback only, whatever the env file says
				t.Errorf("%s: %s = %q", name, key, service.Environment[key])
			}
		}
	}
	// R5-D7: run as 1000:1001, the agent must not fall back to /.local/bin/pi and /.pi-ia
	agent := compose.Services["agent"]
	for _, key := range []string{"INVESTMENT_ASSISTANT_PI_BIN", "INVESTMENT_ASSISTANT_PI_DIR", "HOME"} {
		if agent.Environment[key] == "" {
			t.Errorf("agent: %s is not set", key)
		}
	}
	mounted := false
	for _, volume := range agent.Volumes {
		parts := strings.Split(volume, ":")
		if len(parts) >= 2 && parts[1] == agent.Environment["INVESTMENT_ASSISTANT_PI_BIN"] {
			mounted = true
		}
	}
	if agent.Environment["INVESTMENT_ASSISTANT_PI_BIN"] != "/usr/local/bin/pi" || !mounted {
		t.Errorf("agent: Pi is %q, mounted: %v", agent.Environment["INVESTMENT_ASSISTANT_PI_BIN"], mounted)
	}
	dockerfile := read(t, filepath.Join(root, "Dockerfile"))
	if strings.Contains(dockerfile, "-tags") || !strings.Contains(dockerfile, "npm run build") {
		t.Error("the image is a production build")
	}
	ignored := strings.Split(read(t, filepath.Join(root, ".dockerignore")), "\n")
	for _, line := range []string{".env", "config/local.json", "**/node_modules", ".local"} {
		if !slices.Contains(ignored, line) {
			t.Errorf(".dockerignore does not keep %s out of the image", line)
		}
	}
}

// R5-D1: only the agent (the chat, whose Pi goes out through the proxy) gets the proxy variables; every other service,
// the daily run included, goes direct as the live system does. The values come through byte for byte.
func TestRenderProxyPerService(t *testing.T) {
	root := repository(t)
	proxyKeys := []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"}
	const httpProxy = "http://u:p%40x@127.0.0.1:1082/?a=1&b=2"
	const httpsProxy = "http://127.0.0.1:1082"
	const noProxy = "localhost,127.0.0.1,.local"

	renderTo := func(args ...string) string {
		work := t.TempDir()
		out := filepath.Join(work, "out")
		all := append([]string{"--repo", "/srv/ia", "--home", "/home/u", "--out", out}, args...)
		if output, err := render(t, root, work, all...); err != nil {
			t.Fatalf("%v\n%s", err, output)
		}
		return out
	}
	environmentOf := func(out, name string) map[string]string {
		path := filepath.Join(out, "launchd", labelPrefix+name+".plist")
		data, err := exec.Command("plutil", "-convert", "json", "-o", "-", path).Output()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var agent launchAgent
		if err := json.Unmarshal(data, &agent); err != nil {
			t.Fatal(err)
		}
		return agent.EnvironmentVariables
	}
	if _, err := exec.LookPath("plutil"); err != nil {
		t.Skip("no plutil to read a plist with")
	}

	out := renderTo("--http-proxy", httpProxy, "--https-proxy", httpsProxy, "--no-proxy", noProxy)
	lint(t, []string{filepath.Join(out, "launchd", labelPrefix+"agent.plist")})
	want := map[string]string{"HTTP_PROXY": httpProxy, "HTTPS_PROXY": httpsProxy, "NO_PROXY": noProxy}
	for _, name := range append([]string{"daily"}, residents...) {
		environment := environmentOf(out, name)
		for _, key := range proxyKeys {
			value, set := environment[key]
			if name == "agent" && (!set || value != want[key]) {
				t.Errorf("agent: %s = %q, want %q", key, value, want[key])
			}
			if name != "agent" && set {
				t.Errorf("%s: %s must not be set", name, key)
			}
		}
	}
	for _, name := range append([]string{"daily"}, residents...) {
		content := read(t, filepath.Join(out, "systemd", "investment-assistant-go-"+name+".service"))
		for _, key := range proxyKeys {
			line := `Environment="` + key + "="
			if name == "agent" && !strings.Contains(content, line) {
				t.Errorf("agent unit lacks %s", key)
			}
			if name != "agent" && strings.Contains(content, line) {
				t.Errorf("%s unit has %s", name, key)
			}
		}
		if name == "agent" && !strings.Contains(content, `Environment="HTTP_PROXY=http://u:p%%40x@127.0.0.1:1082/?a=1&b=2"`) {
			t.Errorf("agent unit: the percent sign is read as a specifier:\n%s", content)
		}
	}

	// a single value is enough; the others are left out
	only := renderTo("--no-proxy", "localhost")
	environment := environmentOf(only, "agent")
	if environment["NO_PROXY"] != "localhost" || environment["HTTP_PROXY"] != "" || environment["HTTPS_PROXY"] != "" {
		t.Errorf("only --no-proxy: %v", environment)
	}

	// no proxy given: nothing carries the variables and no marker is left
	none := renderTo()
	for _, name := range files(t, none) {
		content := read(t, filepath.Join(none, name))
		for _, key := range proxyKeys {
			if strings.Contains(content, key) {
				t.Errorf("%s names %s without a proxy", name, key)
			}
		}
		if strings.Contains(content, "__PROXY_ENV__") {
			t.Errorf("%s keeps its marker", name)
		}
	}

	// a value that cannot be written safely into a unit file is refused
	work := t.TempDir()
	for _, bad := range []string{"http://h/\"x", "http://h/\\x", "http://h/\nx"} {
		if output, err := render(t, root, work, "--repo", "/srv/ia", "--home", "/home/u", "--out", filepath.Join(work, "o"),
			"--http-proxy", bad); err == nil {
			t.Errorf("%q was accepted: %s", bad, output)
		}
	}
}

func TestPM2EcosystemTemplate(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node to evaluate ecosystem.config.cjs")
	}
	root := repository(t)
	ecoPath := filepath.Join(root, "deploy", "pm2", "ecosystem.config.cjs")

	type pm2App struct {
		Name        string            `json:"name"`
		Cwd         string            `json:"cwd"`
		Script      string            `json:"script"`
		KillTimeout int               `json:"kill_timeout"`
		Treekill    *bool             `json:"treekill"`
		Env         map[string]string `json:"env"`
	}
	load := func(extraEnv []string) map[string]pm2App {
		t.Helper()
		cmd := exec.Command("node", "-e", "console.log(JSON.stringify(require(process.argv[1])))", ecoPath)
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, extraEnv...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("node load ecosystem.config.cjs: %v\n%s", err, out)
		}
		var cfg struct {
			Apps []pm2App `json:"apps"`
		}
		if err := json.Unmarshal(out, &cfg); err != nil {
			t.Fatalf("unmarshal ecosystem json: %v\n%s", err, out)
		}
		if len(cfg.Apps) != 6 {
			t.Fatalf("expected 6 PM2 apps, got %d", len(cfg.Apps))
		}
		byName := make(map[string]pm2App, len(cfg.Apps))
		for _, app := range cfg.Apps {
			byName[app.Name] = app
		}
		return byName
	}

	// 1. Default sanitized mode (no IA_* overrides)
	defaults := load(nil)
	for _, name := range []string{"ia-marketdata", "ia-research", "ia-portfolio", "ia-agent", "ia-scheduler", "ia-gateway"} {
		if _, ok := defaults[name]; !ok {
			t.Fatalf("missing app %s", name)
		}
	}
	if defaults["ia-gateway"].Env["HERMES_DASHBOARD_HOST"] != "127.0.0.1" ||
		defaults["ia-gateway"].Env["HERMES_DASHBOARD_ALLOW_PUBLIC"] != "0" {
		t.Errorf("default gateway env: %+v", defaults["ia-gateway"].Env)
	}
	if defaults["ia-agent"].KillTimeout != 150000 || defaults["ia-agent"].Treekill == nil || *defaults["ia-agent"].Treekill {
		t.Errorf("ia-agent graceful shutdown config: %+v", defaults["ia-agent"])
	}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		if _, exists := defaults["ia-agent"].Env[key]; exists {
			t.Errorf("default ia-agent unexpectedly sets %s", key)
		}
	}

	// 2. Local macOS production override mode
	macApps := load([]string{
		"IA_APP_DIR=/srv/ia",
		"IA_RUNTIME_BASE=/Users/u/Library/Application Support/investment-assistant",
		"IA_CONFIG_PATH=/srv/ia/config/local.json",
		"IA_BIND_HOST=100.93.79.113",
		"IA_SERVER_PORT=8787",
		"IA_HOME=/Users/u",
		"IA_PI_BIN=/Users/u/.local/bin/pi",
		"IA_PI_DIR=/Users/u/.pi-ia",
		"IA_AGY_BIN=/Users/u/.local/bin/agy",
		"IA_AGY_HOME=/Users/u",
		"IA_AGENT_HTTP_PROXY=http://127.0.0.1:1082",
		"IA_AGENT_HTTPS_PROXY=http://127.0.0.1:1082",
		"IA_AGENT_NO_PROXY=127.0.0.1,localhost,::1",
		"IA_PATH=/Users/u/.local/bin:/opt/homebrew/bin:/usr/bin:/bin",
	})
	for name, app := range macApps {
		if app.Env["INVESTMENT_ASSISTANT_CONFIG"] != "/srv/ia/config/local.json" {
			t.Errorf("%s INVESTMENT_ASSISTANT_CONFIG = %q", name, app.Env["INVESTMENT_ASSISTANT_CONFIG"])
		}
		if app.Env["INVESTMENT_ASSISTANT_RUNTIME_BASE"] != "/Users/u/Library/Application Support/investment-assistant" {
			t.Errorf("%s INVESTMENT_ASSISTANT_RUNTIME_BASE = %q", name, app.Env["INVESTMENT_ASSISTANT_RUNTIME_BASE"])
		}
		if name != "ia-agent" {
			for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
				if _, exists := app.Env[key]; exists {
					t.Errorf("%s must not carry %s", name, key)
				}
			}
		}
	}
	gw := macApps["ia-gateway"].Env
	if gw["HERMES_DASHBOARD_HOST"] != "100.93.79.113" || gw["HERMES_DASHBOARD_ALLOW_PUBLIC"] != "1" || gw["IA_STATIC_DIR"] != "/srv/ia/frontend/dist" {
		t.Errorf("mac gateway env: %+v", gw)
	}
	ag := macApps["ia-agent"].Env
	wantAgent := map[string]string{
		"HOME":                         "/Users/u",
		"INVESTMENT_ASSISTANT_PI_BIN":  "/Users/u/.local/bin/pi",
		"INVESTMENT_ASSISTANT_PI_DIR":  "/Users/u/.pi-ia",
		"PI_CODING_AGENT_DIR":          "/Users/u/.pi-ia",
		"INVESTMENT_ASSISTANT_AGY_BIN": "/Users/u/.local/bin/agy",
		"INVESTMENT_ASSISTANT_AGY_HOME": "/Users/u",
		"HTTP_PROXY":                   "http://127.0.0.1:1082",
		"HTTPS_PROXY":                  "http://127.0.0.1:1082",
		"NO_PROXY":                     "127.0.0.1,localhost,::1",
		"PATH":                         "/Users/u/.local/bin:/opt/homebrew/bin:/usr/bin:/bin",
	}
	for k, want := range wantAgent {
		if ag[k] != want {
			t.Errorf("mac ia-agent %s = %q, want %q", k, ag[k], want)
		}
	}
}
