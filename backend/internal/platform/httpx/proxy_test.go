// The proxy a request takes, as requests chooses it. No test reads this machine's settings, and nothing leaves the
// machine. (Until phase 6 two tests also ran the Python interpreter against the settings of the machine; they depended
// on live settings and cannot be frozen, and are gone: python-tests.md.)
package httpx

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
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
