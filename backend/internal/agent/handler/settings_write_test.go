package handler_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPutSettings(t *testing.T) {
	h := newHarness(t, nil)
	state := func() string {
		var out string
		if err := h.db.Raw("SELECT (SELECT string_agg(key || '=' || value, ',' ORDER BY key) FROM v3_settings) || ' ' || " +
			"(SELECT string_agg(runtime || ':' || read_only, ',' ORDER BY id) FROM v3_chats)").Scan(&out).Error; err != nil {
			t.Fatal(err)
		}
		return out
	}
	h.exec("INSERT INTO v3_chats (chat_id, title, runtime, provider, model) VALUES ('other', '', 'pi', 'example', 'm')")
	before := state()
	for body, want := range map[string]string{
		`{"runtime": 0, "provider": [], "model": null}`:      "invalid_argument: 缺少设置项 runtime、provider、model",
		`{"runtime": "x", "provider": "p", "model": "m"}`:    "未知运行时：x（可选 pi、agy、fake）",
		`{"runtime": "pi", "provider": "no", "model": "m"}`:  "提供方 no 未登录也未定义（pi auth check 不是 ready）",
		`{"runtime": "fake", "provider": "p", "model": " "}`: "invalid_argument: 缺少设置项 model",
	} {
		response := h.send("PUT", "/api/settings", body)
		if response.Code != 400 || !strings.Contains(response.Body.String(), `"error": "`+want+`"`) {
			t.Errorf("%s: %d %s", body, response.Code, response.Body)
		}
	}
	if got := state(); got != before {
		t.Errorf("a refused save wrote: %s", got)
	}
	// values that are not strings are saved as Python's str() of them
	response := h.send("PUT", "/api/settings", `{"runtime": "fake", "provider": 5, "model": 1.50}`)
	if response.Code != 200 || response.Body.String() != "{\n  \"runtime\": \"fake\",\n  \"provider\": \"5\",\n  \"model\": \"1.5\"\n}" {
		t.Errorf("%d %s", response.Code, response.Body)
	}
	if got, want := state(), "model=1.5,provider=5,runtime=fake fake:false,pi:true"; got != want {
		t.Errorf("state %s, want %s", got, want)
	}
}

func TestPutSettingsAgy(t *testing.T) {
	h := newHarness(t, nil)
	state := func() string {
		var out string
		if err := h.db.Raw("SELECT (SELECT string_agg(key || '=' || value, ',' ORDER BY key) FROM v3_settings) || ' ' || " +
			"(SELECT string_agg(runtime || ':' || read_only, ',' ORDER BY id) FROM v3_chats)").Scan(&out).Error; err != nil {
			t.Fatal(err)
		}
		return out
	}
	h.exec("INSERT INTO v3_chats (chat_id, title, runtime, provider, model) VALUES ('agy-chat', '', 'agy', 'antigravity', 'gemini-4-neon-high')")
	before := state()

	// default harness isolates INVESTMENT_ASSISTANT_AGY_BIN to a nonexistent path
	if resp := h.send("PUT", "/api/settings", `{"runtime": "agy", "provider": "antigravity", "model": "gemini-4-neon-high"}`); resp.Code != 400 ||
		!strings.Contains(resp.Body.String(), "无法运行 agy login --status") {
		t.Fatalf("missing binary: %d %s", resp.Code, resp.Body)
	}

	writeScript := func(name, body string) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// not logged in (login --status exits 1)
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", writeScript("agy-fail", "exit 1"))
	if resp := h.send("PUT", "/api/settings", `{"runtime": "agy", "provider": "antigravity", "model": "gemini-4-neon-high"}`); resp.Code != 400 ||
		!strings.Contains(resp.Body.String(), "agy 未登录（请先在宿主机执行 agy login --no-browser）") {
		t.Fatalf("not logged in: %d %s", resp.Code, resp.Body)
	}
	// wrong provider
	if resp := h.send("PUT", "/api/settings", `{"runtime": "agy", "provider": "xai", "model": "gemini-4-neon-high"}`); resp.Code != 400 ||
		!strings.Contains(resp.Body.String(), "agy 运行时的提供方必须为 antigravity") {
		t.Fatalf("wrong provider: %d %s", resp.Code, resp.Body)
	}
	if got := state(); got != before {
		t.Fatalf("a refused agy save wrote: %s", got)
	}

	// logged in (login --status exits 0)
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", writeScript("agy-ok", `if [ "$1" = "login" ] && [ "$2" = "--status" ]; then exit 0; fi; exit 1`))
	resp := h.send("PUT", "/api/settings", `{"runtime": "agy", "provider": "antigravity", "model": "gemini-4-neon-high"}`)
	wantBody := "{\n  \"runtime\": \"agy\",\n  \"provider\": \"antigravity\",\n  \"model\": \"gemini-4-neon-high\"\n}"
	if resp.Code != 200 || resp.Body.String() != wantBody {
		t.Fatalf("save agy: %d %s", resp.Code, resp.Body)
	}
	if got, want := state(), "model=gemini-4-neon-high,provider=antigravity,runtime=agy fake:true,agy:false"; got != want {
		t.Errorf("state %s, want %s", got, want)
	}
}

func TestStartChatNeedsAllThreeSettings(t *testing.T) {
	h := newHarness(t, nil)
	h.exec("UPDATE v3_settings SET value = '' WHERE key = 'model'")
	if response := h.send("POST", "/api/chats", ""); response.Code != 400 || !strings.Contains(response.Body.String(), "no_runtime_selected") {
		t.Errorf("%d %s", response.Code, response.Body)
	}
	h.exec("UPDATE v3_settings SET value = 'm' WHERE key = 'model'")
	for _, body := range []string{"", "{}", "null"} {
		if response := h.send("POST", "/api/chats", body); response.Code != 200 {
			t.Errorf("%q: %d %s", body, response.Code, response.Body)
		}
	}
	if response := h.send("POST", "/api/chats", "[1]"); response.Code != 400 || !strings.Contains(response.Body.String(), "dict_type") {
		t.Errorf("%d %s", response.Code, response.Body)
	}
}
