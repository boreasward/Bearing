// The proxy a request takes, as requests chooses it. No test reads this machine's settings but the one that compares
// them with what Python reads, and nothing leaves the machine.
package httpx

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// useSystem puts settings in place of this machine's.
func useSystem(t *testing.T, settings SystemSettings) {
	t.Helper()
	before := System
	System = func() SystemSettings { return settings }
	t.Cleanup(func() { System = before })
}

func chosen(t *testing.T, variables map[string]string, address string) string {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	proxy, err := Proxy(variables)(request)
	if err != nil {
		t.Fatal(err)
	}
	if proxy == nil {
		return ""
	}
	return proxy.String()
}

const plain, secure = "http://127.0.0.1:1", "http://127.0.0.1:2"

var macSettings = SystemSettings{HTTP: plain, HTTPS: secure, ExcludeSimple: true, Exceptions: []string{
	"captive.apple.com", "192.168.1.1.dns", "localhost", "10.0.0.0/8", "*.local", "172.16.0.0/12", "169.254/16"}}

func TestProxyFromTheSystemWhenNoVariableIsSet(t *testing.T) {
	useSystem(t, macSettings)
	nothing := map[string]string{"PATH": "/usr/bin", "https_proxy": ""} // set to nothing does not count
	for address, want := range map[string]string{
		"https://discord.com/api/webhooks/1/x": secure,
		"http://api.example.com/":              plain,
		"https://CAPTIVE.apple.com/":           "",
		"https://printer.local/":               "",
		"http://10.1.2.3/":                     "",
		"http://172.31.0.1/":                   "",
		"http://172.32.0.1/":                   plain,
		"http://169.254.9.9/":                  "",
		"http://intranet/":                     "",
		"ftp://example.com/":                   "",
	} {
		if got := chosen(t, nothing, address); got != want {
			t.Errorf("%s: %q, want %q", address, got, want)
		}
	}
}

// Whatever the settings except, this machine is reached directly.
func TestProxyNeverForTheLoopback(t *testing.T) {
	useSystem(t, SystemSettings{HTTP: plain, HTTPS: secure})
	for _, variables := range []map[string]string{{}, {"http_proxy": plain}} {
		for _, address := range []string{"http://127.0.0.1:8799/x", "http://localhost:8799/x", "http://[::1]:8799/x"} {
			if got := chosen(t, variables, address); got != "" {
				t.Errorf("%v %s: through %s", variables, address, got)
			}
		}
	}
}

// Python takes the system's settings only when the environment has no <scheme>_proxy at all.
func TestProxyVariablesLeaveTheSystemOut(t *testing.T) {
	useSystem(t, SystemSettings{HTTP: plain, HTTPS: secure})
	for _, one := range []struct {
		variables map[string]string
		want      string
	}{
		{map[string]string{"https_proxy": "http://set:3"}, "http://set:3"},
		{map[string]string{"HTTPS_PROXY": "http://upper:3", "https_proxy": "http://lower:4"}, "http://lower:4"},
		{map[string]string{"ALL_PROXY": "http://all:5"}, "http://all:5"},
		{map[string]string{"http_proxy": "http://plain-only:6"}, ""},
		{map[string]string{"no_proxy": "example.test"}, ""},
		{map[string]string{"npm_config_proxy": "http://npm:7"}, ""},
		{map[string]string{"https_proxy": "http://set:3", "no_proxy": ".discord.com"}, ""},
		{map[string]string{"HTTPS_PROXY": "http://upper:3", "https_proxy": ""}, secure}, // the empty one takes it away
	} {
		if got := chosen(t, one.variables, "https://discord.com/x"); got != one.want {
			t.Errorf("%v: %q, want %q", one.variables, got, one.want)
		}
	}
}

func TestNewClientTakesTheSystemProxy(t *testing.T) {
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasSuffix(strings.ToLower(name), "_proxy") {
			t.Setenv(name, "")
		}
	}
	var asked string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.String()
		_, _ = io.WriteString(w, "{}")
	}))
	defer proxy.Close()
	useSystem(t, SystemSettings{HTTP: proxy.URL})

	response, err := NewClient(Once()).Get("http://feed.invalid/x")
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if asked != "http://feed.invalid/x" {
		t.Errorf("the proxy was asked for %q", asked)
	}
}

func TestParseScutil(t *testing.T) {
	got := parseScutil(`<dictionary> {
  ExceptionsList : <array> {
    0 : captive.apple.com
    1 : *.local
    2 : 10.0.0.0/8
  }
  ExcludeSimpleHostnames : 1
  HTTPEnable : 0
  HTTPPort : 8080
  HTTPProxy : off.example
  HTTPSEnable : 1
  HTTPSPort : 1082
  HTTPSProxy : 127.0.0.1
  __SCOPED__ : <dictionary> {
    en0 : <dictionary> {
      ExceptionsList : <array> {
        0 : scoped.example
      }
      HTTPEnable : 1
      HTTPProxy : scoped.example
      HTTPSProxy : scoped.example
    }
  }
}
`)
	want := SystemSettings{HTTPS: "http://127.0.0.1:1082", ExcludeSimple: true,
		Exceptions: []string{"captive.apple.com", "*.local", "10.0.0.0/8"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	portless := parseScutil("<dictionary> {\n  HTTPEnable : 1\n  HTTPProxy : proxy.example\n}\n")
	if portless.HTTP != "http://proxy.example" || portless.HTTPS != "" {
		t.Errorf("%+v", portless)
	}
	if empty := parseScutil(""); !reflect.DeepEqual(empty, SystemSettings{}) {
		t.Errorf("%+v", empty)
	}
}

// python runs code in the interpreter of IA_TEST_PYTHON on macOS, where requests reads the system's settings.
func python(t *testing.T, code string, input, output any) {
	t.Helper()
	interpreter := os.Getenv("IA_TEST_PYTHON")
	if interpreter == "" {
		t.Skip("IA_TEST_PYTHON is not set: no Python interpreter to compare with")
	}
	if runtime.GOOS != "darwin" {
		t.Skip("Python reads system proxy settings only on macOS")
	}
	sent, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(interpreter, "-I", "-c", code)
	command.Stdin = strings.NewReader(string(sent))
	command.Stderr = os.Stderr
	answered, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(answered, output); err != nil {
		t.Fatal(err)
	}
}

func TestProxyChoiceMatchesPython(t *testing.T) {
	type one struct {
		Variables map[string]string `json:"variables"`
		URL       string            `json:"url"`
	}
	environments := []map[string]string{
		{},
		{"https_proxy": ""},
		{"https_proxy": "http://set:3"},
		{"HTTPS_PROXY": "http://upper:3", "https_proxy": "http://lower:4", "HTTP_PROXY": "http://plain:5"},
		{"all_proxy": "http://all:6"},
		{"no_proxy": "example.com"},
		{"https_proxy": "http://set:3", "no_proxy": ".discord.com, example.com,10.0.0.0/8"},
		{"https_proxy": "http://set:3", "http_proxy": "http://set:3", "no_proxy": "*"},
		{"HTTPS_PROXY": "http://upper:3", "https_proxy": ""},
		{"ftp_proxy": "http://ftp:7"},
		{"https_proxy": "http://set:3", "http_proxy": "http://set:3", "no_proxy": "*.example.com"},
	}
	addresses := []string{"https://discord.com/x", "http://api.example.com/", "https://example.com:8443/", "http://10.1.2.3/",
		"http://172.31.0.1/", "http://172.32.0.1/", "http://169.254.9.9/", "http://192.168.1.1/", "https://printer.local/",
		"https://captive.apple.com/", "http://intranet/"}
	var cases []one
	for _, variables := range environments {
		for _, address := range addresses {
			cases = append(cases, one{variables, address})
		}
	}
	settings := macSettings
	var want []string
	python(t, `
import json, os, sys, urllib.request
import requests, requests.utils
given = json.load(sys.stdin)
system = given["system"]
urllib.request._get_proxies = lambda: {"http": system["HTTP"], "https": system["HTTPS"]}
urllib.request._get_proxy_settings = lambda: {"exclude_simple": system["ExcludeSimple"], "exceptions": system["Exceptions"]}
chosen = []
for case in given["cases"]:
    os.environ.clear()
    os.environ.update(case["variables"])
    proxies = requests.Session().merge_environment_settings(case["url"], {}, None, None, None)["proxies"]
    chosen.append(requests.utils.select_proxy(case["url"], proxies) or "")
print(json.dumps(chosen))
`, map[string]any{"system": settings, "cases": cases}, &want)
	if len(want) != len(cases) {
		t.Fatalf("%d answers to %d cases", len(want), len(cases))
	}
	useSystem(t, settings)
	for i, c := range cases {
		if got := chosen(t, c.Variables, c.URL); got != want[i] {
			t.Errorf("%v %s: %q, Python %q", c.Variables, c.URL, got, want[i])
		}
	}
}

// Read only: what scutil says here against what Python's _scproxy reads.
func TestSystemSettingsMatchPython(t *testing.T) {
	var want struct {
		Proxies    map[string]string `json:"proxies"`
		Simple     bool              `json:"simple"`
		Exceptions []string          `json:"exceptions"`
	}
	python(t, `
import json, urllib.request
settings = urllib.request._get_proxy_settings()
print(json.dumps({"proxies": urllib.request._get_proxies(), "simple": bool(settings["exclude_simple"]),
                  "exceptions": list(settings.get("exceptions") or [])}))
`, nil, &want)
	got := readSystem()
	if got.HTTP != want.Proxies["http"] || got.HTTPS != want.Proxies["https"] {
		t.Errorf("proxies %q %q, Python %v", got.HTTP, got.HTTPS, want.Proxies)
	}
	// without a proxy the exceptions decide nothing, and Python reports them only in some of these states
	if got.HTTP == "" && got.HTTPS == "" {
		return
	}
	if got.ExcludeSimple != want.Simple || strings.Join(got.Exceptions, " ") != strings.Join(want.Exceptions, " ") {
		t.Errorf("exceptions %v %v, Python %v %v", got.ExcludeSimple, got.Exceptions, want.Simple, want.Exceptions)
	}
}
