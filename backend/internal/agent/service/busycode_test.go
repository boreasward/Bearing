package service

import "testing"

// What the chat route's _busy_code (investment_assistant/api/routes/chats.py, 68e8a440) answered for each holder of
// pi.lock: the 409 and the error frame of a refused turn say who is running. Frozen from that function; until phase 6
// the test of the runlock package asked the interpreter.
func TestBusyCodeMatchesFrozenPython(t *testing.T) {
	for holder, want := range map[string]string{
		"brief":   "brief_running",
		"chat":    "chat_running",
		"":        "chat_running", // Python's None: the lock was free again by the time it was asked
		"unknown": "chat_running", // a lock file that said nothing readable
		"Brief":   "chat_running",
	} {
		if got := BusyCode(holder); got != want {
			t.Errorf("BusyCode(%q) = %q, want %q", holder, got, want)
		}
	}
}
