//go:build fakescript

package runtime

import (
	"fmt"
	"os"
)

// ScriptInjection reports a build that lets the environment script the fake runtime: tests and the comparison with
// Python only.
var ScriptInjection = true

// ScriptFromEnv reads the script IA_AGENT_FAKE_SCRIPT names.
func ScriptFromEnv() (Script, bool) {
	path := os.Getenv("IA_AGENT_FAKE_SCRIPT")
	if path == "" {
		return Script{}, false
	}
	script, err := LoadScript(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "IA_AGENT_FAKE_SCRIPT:", err)
		return Script{}, false
	}
	return script, true
}
