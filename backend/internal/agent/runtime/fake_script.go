//go:build fakescript

package runtime

import (
	"fmt"
	"os"
	"time"
)

// fakeNow is the data cutoff of the scripted tool calls: IA_DAILY_NOW pins it for the comparison with Python.
func fakeNow() time.Time {
	if pinned, err := time.Parse(time.RFC3339, os.Getenv("IA_DAILY_NOW")); err == nil {
		return pinned.UTC()
	}
	return time.Now().UTC()
}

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
