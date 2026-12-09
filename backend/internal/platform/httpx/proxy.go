package httpx

import (
	"context"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/http/httpproxy"
)

// How requests chooses a proxy (urllib.request.getproxies / proxy_bypass): the <scheme>_proxy variables when there is
// any, else on macOS the system's settings and their exceptions. Unlike Python, the loopback is never proxied.

// SystemSettings is the operating system's proxy settings.
type SystemSettings struct {
	HTTP, HTTPS   string // the proxy's address, "http://host:port"; empty when that one is off
	Exceptions    []string
	ExcludeSimple bool // a host name without a dot is reached directly
}

// System reads them; a variable so that a test does not depend on the machine it runs on.
var System = readSystem

// readSystem is `scutil --proxy` on macOS and nothing elsewhere. It cannot fail the request: unread is none.
func readSystem() SystemSettings {
	if runtime.GOOS != "darwin" {
		return SystemSettings{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return SystemSettings{}
	}
	return parseScutil(string(out))
}

// parseScutil reads the top dictionary of scutil's output; the per-interface ones nested in it are not the system's.
func parseScutil(text string) SystemSettings {
	var out SystemSettings
	values := map[string]string{}
	depth, exceptions := 0, false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		key, value, pair := strings.Cut(line, " : ")
		switch {
		case strings.HasSuffix(line, "{"):
			depth++
			exceptions = depth == 2 && key == "ExceptionsList"
		case line == "}":
			depth--
			exceptions = false
		case pair && exceptions:
			out.Exceptions = append(out.Exceptions, value)
		case pair && depth == 1:
			values[key] = value
		}
	}
	address := func(scheme string) string {
		host := values[scheme+"Proxy"]
		if enabled, _ := strconv.Atoi(values[scheme+"Enable"]); enabled == 0 || host == "" {
			return ""
		}
		if port := values[scheme+"Port"]; port != "" {
			return "http://" + net.JoinHostPort(host, port)
		}
		return "http://" + host
	}
	out.HTTP, out.HTTPS = address("HTTP"), address("HTTPS")
	simple, _ := strconv.Atoi(values["ExcludeSimpleHostnames"])
	out.ExcludeSimple = simple != 0
	return out
}

// Proxy chooses the proxy of a request, for http.Transport. variables is the environment as os.environ would hold it,
// name to value. The system's settings are read at each request, as Python reads them.
func Proxy(variables map[string]string) func(*http.Request) (*url.URL, error) {
	if set := proxiesOf(variables); len(set) > 0 {
		either := func(scheme string) string {
			if set[scheme] != "" {
				return set[scheme]
			}
			return set["all"]
		}
		// requests drops the leading dots of no_proxy (".example.com" excepts example.com itself too) and knows no
		// wildcard of subdomains: "*.example.com" excepts nothing
		var excepted []string
		for _, entry := range strings.Split(set["no"], ",") {
			if entry = strings.TrimLeft(strings.TrimSpace(entry), "."); !strings.HasPrefix(entry, "*.") {
				excepted = append(excepted, entry)
			}
		}
		choose := (&httpproxy.Config{HTTPProxy: either("http"), HTTPSProxy: either("https"),
			NoProxy: strings.Join(excepted, ",")}).ProxyFunc()
		return func(r *http.Request) (*url.URL, error) { return choose(r.URL) }
	}
	return func(r *http.Request) (*url.URL, error) {
		host := strings.ToLower(r.URL.Hostname())
		if ip := net.ParseIP(host); host == "localhost" || ip != nil && ip.IsLoopback() {
			return nil, nil
		}
		settings := System()
		address := map[string]string{"http": settings.HTTP, "https": settings.HTTPS}[r.URL.Scheme]
		if address == "" || excepts(settings, host) {
			return nil, nil
		}
		return url.Parse(address)
	}
}

// proxiesOf is urllib's getproxies_environment: scheme ("no" for no_proxy) to value. A name in lower case wins, and
// set to nothing it takes the scheme away.
func proxiesOf(variables map[string]string) map[string]string {
	const suffix = "_proxy"
	names := slices.Sorted(maps.Keys(variables))
	out := map[string]string{}
	for _, name := range names {
		if scheme, found := strings.CutSuffix(strings.ToLower(name), suffix); found && variables[name] != "" {
			out[scheme] = variables[name]
		}
	}
	for _, name := range names {
		if !strings.HasSuffix(name, suffix) {
			continue
		}
		scheme := strings.ToLower(strings.TrimSuffix(name, suffix))
		if value := variables[name]; value != "" {
			out[scheme] = value
		} else {
			delete(out, scheme)
		}
	}
	return out
}

// processVariables is the process environment as a map.
func processVariables() map[string]string {
	out := map[string]string{}
	for _, entry := range os.Environ() {
		name, value, _ := strings.Cut(entry, "=")
		out[name] = value
	}
	return out
}

var network = regexp.MustCompile(`^(\d+(?:\.\d+)*)(/\d+)?`)

// excepts is urllib's _proxy_bypass_macosx_sysconf: simple names, IPv4 networks ("10/8", "169.254/16") and shell
// patterns of host names.
func excepts(settings SystemSettings, host string) bool {
	if settings.ExcludeSimple && !strings.Contains(host, ".") {
		return true
	}
	number := func(text string) (n uint32) {
		parts := strings.Split(text, ".")
		for i := range 4 {
			var part int
			if i < len(parts) {
				part, _ = strconv.Atoi(parts[i])
			}
			n = n<<8 | uint32(part)
		}
		return n
	}
	address, err := netip.ParseAddr(host)
	isIPv4 := err == nil && address.Is4()
	for _, exception := range settings.Exceptions {
		if m := network.FindStringSubmatch(exception); m != nil && isIPv4 {
			bits := 8 * (strings.Count(m[1], ".") + 1)
			if m[2] != "" {
				bits, _ = strconv.Atoi(m[2][1:])
			}
			if bits >= 0 && bits <= 32 && number(host)>>(32-bits) == number(m[1])>>(32-bits) {
				return true
			}
		} else if matched, _ := path.Match(exception, host); matched {
			return true
		}
	}
	return false
}
