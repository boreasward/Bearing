package runtime

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestSettingsOptionsAndCheck(t *testing.T) {
	// Point agy at a non-existent path by default so host installations do not affect Pi-only assertions.
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", filepath.Join(t.TempDir(), "absent-agy"))

	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	empty := Choices{Runtimes: []string{"pi", "agy", "fake"}, Providers: []string{}, Models: map[string][]string{}}
	if got := Options(dir); !reflect.DeepEqual(got, empty) {
		t.Errorf("no files: %+v", got)
	}
	write("models.json", "{not json")
	write("auth.json", "[1]")
	if got := Options(dir); !reflect.DeepEqual(got, empty) {
		t.Errorf("bad files: %+v", got)
	}
	write("models.json", `{"providers": {"zeta": {"models": [{"id": "z1"}, {"id": ""}, {}]}, "alpha": null}}`)
	write("auth.json", `{"mid": {}, "alpha": {}}`)
	got := Options(dir)
	if !slices.Equal(got.Providers, []string{"alpha", "mid", "zeta"}) ||
		!reflect.DeepEqual(got.Models, map[string][]string{"zeta": {"z1"}, "alpha": {}}) {
		t.Errorf("%+v", got)
	}

	binary := fakePi(t)
	t.Setenv("INVESTMENT_ASSISTANT_PI_BIN", binary)
	next := filepath.Join(filepath.Dir(binary), "fake.json") // "auth check" reads its configuration next to the binary
	log := filepath.Join(t.TempDir(), "record.json")
	check := func(spec Spec) []string { return Check(context.Background(), spec, dir) }

	if problems := check(Spec{Runtime: "fake", Provider: "x", Model: "y"}); len(problems) != 0 {
		t.Errorf("fake: %q", problems)
	}
	if problems := check(Spec{Runtime: "claude"}); !slices.Equal(problems, []string{"未知运行时：claude（可选 pi、agy、fake）"}) {
		t.Errorf("unknown: %q", problems)
	}
	writeJSON(t, next, map[string]any{"record": log, "auth": "missing"})
	if problems := check(Spec{Runtime: "pi", Provider: "zeta", Model: "z1"}); len(problems) != 0 {
		t.Errorf("known provider: %q", problems)
	}
	if _, err := os.Stat(log); err == nil {
		t.Error("a known provider was checked with pi")
	}
	if problems := check(Spec{Runtime: "pi", Provider: "other"}); !slices.Equal(problems,
		[]string{"提供方 other 未登录也未定义（pi auth check 不是 ready）"}) {
		t.Errorf("not ready: %q", problems)
	}
	if argv := readRecord(t, log).Argv; !slices.Equal(argv, []string{"auth", "check", "--provider", "other", "--json"}) {
		t.Errorf("argv %q", argv)
	}
	writeJSON(t, next, map[string]any{"auth": "ready", "exit": 1})
	if problems := check(Spec{Runtime: "pi", Provider: "other"}); len(problems) != 0 {
		t.Errorf("ready (the exit status does not matter): %q", problems)
	}
	absent := filepath.Join(t.TempDir(), "absent")
	t.Setenv("INVESTMENT_ASSISTANT_PI_BIN", absent)
	if problems := check(Spec{Runtime: "pi", Provider: "other"}); !slices.Equal(problems,
		[]string{"无法运行 pi auth check（[Errno 2] No such file or directory: '" + absent + "'）"}) {
		t.Errorf("no binary: %q", problems)
	}
	if err := os.WriteFile(absent, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if problems := check(Spec{Runtime: "pi", Provider: "other"}); len(problems) != 1 ||
		!strings.Contains(problems[0], "[Errno 13] Permission denied") {
		t.Errorf("not executable: %q", problems)
	}

	if built, err := Build(Spec{Runtime: "pi"}, nil); err != nil || built.Name() != "pi" {
		t.Errorf("%v %v", built, err)
	}
	if built, err := Build(Spec{Runtime: "agy"}, nil); err != nil || built.Name() != "agy" {
		t.Errorf("%v %v", built, err)
	}
	if built, err := Build(Spec{Runtime: "fake"}, nil); err != nil || built.Name() != "fake" {
		t.Errorf("%v %v", built, err)
	}
	if _, err := Build(Spec{Runtime: "x"}, nil); err == nil || err.Error() != "未知运行时：x（可选 pi、agy、fake）" {
		t.Errorf("%v", err)
	}
}

func TestSettingsAgyOptionsAndCheck(t *testing.T) {
	piDir := t.TempDir()
	agyHome := t.TempDir()
	t.Setenv("INVESTMENT_ASSISTANT_AGY_HOME", agyHome)
	t.Setenv("INVESTMENT_ASSISTANT_DATABASE_URL", "postgresql://secret")

	binary := fakeAgy(t)
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", binary)
	log := filepath.Join(t.TempDir(), "record.json")

	// Options: parses tab-separated agy models output, skipping Fetching lines, non-tab lines, blanks, duplicates
	configureFakeAgy(t, binary, map[string]any{
		"record": log,
		"models_stdout": strings.Join([]string{
			"Fetching available models...",
			"",
			"header without tab",
			"gemini-4-neon-high\tGemini 4 Neon (High)",
			"gemini-4-neon-low\tGemini 4 Neon (Low)",
			"gemini-4-neon-high\tDuplicate",
			"  claude-sonnet-4  \tClaude Sonnet 4",
		}, "\n") + "\n",
	})
	got := Options(piDir)
	if !slices.Equal(got.Runtimes, []string{"pi", "agy", "fake"}) {
		t.Errorf("runtimes = %q", got.Runtimes)
	}
	if !slices.Equal(got.Providers, []string{AgyProvider}) {
		t.Errorf("providers = %q", got.Providers)
	}
	wantModels := []string{"gemini-4-neon-high", "gemini-4-neon-low", "claude-sonnet-4"}
	if !slices.Equal(got.Models[AgyProvider], wantModels) {
		t.Errorf("models = %q, want %q", got.Models[AgyProvider], wantModels)
	}
	rec := readRecord(t, log)
	if !slices.Equal(rec.Argv, []string{"models"}) {
		t.Errorf("models argv = %q", rec.Argv)
	}
	if !slices.Contains(rec.Env, "HOME="+agyHome) {
		t.Errorf("models env missing HOME=%s: %q", agyHome, rec.Env)
	}
	for _, entry := range rec.Env {
		if strings.HasPrefix(entry, "INVESTMENT_ASSISTANT_DATABASE_URL=") {
			t.Error("models env leaked INVESTMENT_ASSISTANT_DATABASE_URL")
		}
	}

	// Options: degrades gracefully to empty slice when agy models exits non-zero
	configureFakeAgy(t, binary, map[string]any{
		"models_exit":   1,
		"models_stderr": "network error",
	})
	degraded := Options(piDir)
	if !slices.Equal(degraded.Providers, []string{AgyProvider}) {
		t.Errorf("degraded providers = %q", degraded.Providers)
	}
	if degraded.Models[AgyProvider] == nil || len(degraded.Models[AgyProvider]) != 0 {
		t.Errorf("degraded models = %#v, want empty non-nil slice", degraded.Models[AgyProvider])
	}

	// Check: logged in (exit 0) + valid provider
	configureFakeAgy(t, binary, map[string]any{
		"record":     log,
		"login_exit": 0,
	})
	if problems := Check(context.Background(), Spec{Runtime: "agy", Provider: AgyProvider, Model: "gemini-4-neon-high"}, piDir); len(problems) != 0 {
		t.Errorf("logged in: %q", problems)
	}
	loginRec := readRecord(t, log)
	if !slices.Equal(loginRec.Argv, []string{"login", "--status"}) {
		t.Errorf("login argv = %q", loginRec.Argv)
	}
	if !slices.Contains(loginRec.Env, "HOME="+agyHome) {
		t.Errorf("login env missing HOME=%s: %q", agyHome, loginRec.Env)
	}

	// Check: wrong provider
	if problems := Check(context.Background(), Spec{Runtime: "agy", Provider: "xai", Model: "m"}, piDir); !slices.Equal(problems,
		[]string{"agy 运行时的提供方必须为 antigravity"}) {
		t.Errorf("wrong provider: %q", problems)
	}

	// Check: not logged in (non-zero exit)
	configureFakeAgy(t, binary, map[string]any{
		"login_exit":   1,
		"login_stderr": "not logged in",
	})
	if problems := Check(context.Background(), Spec{Runtime: "agy", Provider: AgyProvider, Model: "m"}, piDir); !slices.Equal(problems,
		[]string{"agy 未登录（请先在宿主机执行 agy login --no-browser）"}) {
		t.Errorf("not logged in: %q", problems)
	}

	// Check: missing binary
	absent := filepath.Join(t.TempDir(), "absent-agy")
	t.Setenv("INVESTMENT_ASSISTANT_AGY_BIN", absent)
	if problems := Check(context.Background(), Spec{Runtime: "agy", Provider: AgyProvider, Model: "m"}, piDir); !slices.Equal(problems,
		[]string{"无法运行 agy login --status（[Errno 2] No such file or directory: '" + absent + "'）"}) {
		t.Errorf("missing binary: %q", problems)
	}

	// Check: non-executable binary
	if err := os.WriteFile(absent, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if problems := Check(context.Background(), Spec{Runtime: "agy", Provider: AgyProvider, Model: "m"}, piDir); len(problems) != 1 ||
		!strings.Contains(problems[0], "[Errno 13] Permission denied") {
		t.Errorf("not executable: %q", problems)
	}
}
