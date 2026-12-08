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
	dir := t.TempDir()
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	empty := Choices{Runtimes: []string{"pi", "fake"}, Providers: []string{}, Models: map[string][]string{}}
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
	if problems := check(Spec{Runtime: "claude"}); !slices.Equal(problems, []string{"未知运行时：claude（可选 pi、fake）"}) {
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
	if built, err := Build(Spec{Runtime: "fake"}, nil); err != nil || built.Name() != "fake" {
		t.Errorf("%v %v", built, err)
	}
	if _, err := Build(Spec{Runtime: "x"}, nil); err == nil || err.Error() != "未知运行时：x（可选 pi、fake）" {
		t.Errorf("%v", err)
	}
}
