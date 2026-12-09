//go:build !fakescript

package runtime

import "time"

func fakeNow() time.Time { return time.Now().UTC() }

// ScriptInjection is false in the normal build: the fake runtime cannot be scripted from outside.
var ScriptInjection = false

// ScriptFromEnv gives no script in the normal build.
func ScriptFromEnv() (Script, bool) { return Script{}, false }
