package scripts_test

// docs/operations/go-cutover.md is a manual for a person at a terminal, so what it says is tested as text: the parts
// that went wrong in the review of phase 5 stay out, the parts that fixed them stay in, every repository path it
// names exists, and the one ordering that matters (the old worktree goes last) holds.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func repoPath(t *testing.T, parts ...string) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(append([]string{root}, parts...)...)
}

func manual(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(repoPath(t, "docs", "operations", "go-cutover.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// section is the text from the heading that starts with title to the next heading of the same level.
func section(t *testing.T, text, title string) string {
	t.Helper()
	start := strings.Index(text, title)
	if start < 0 {
		t.Fatalf("no section %q", title)
	}
	rest := text[start+len(title):]
	if end := strings.Index(rest, "\n## "); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

func TestCutoverManual(t *testing.T) {
	text := manual(t)

	// R5-D2, D3, D6, AC-39: the commands that were wrong are gone.
	for _, gone := range []string{"worktree add --detach $GO go-react-migration", "merge --ff-only go-react-migration",
		"python3 -m json.tool", "scripts/launchd/", "deploy/legacy-python", "local-service.md"} {
		if strings.Contains(text, gone) {
			t.Errorf("the manual still has %q", gone)
		}
	}
	// the proxy goes to the services' own environment; nothing writes .env (it says it is left alone)
	for _, write := range []string{`>>\s*\S*\.env\b`, `[^>]>\s*\S*\.env\b`, `sed -i[^\n]*\.env\b`, `echo[^\n]*\.env\b`, `tee[^\n]*\.env\b`} {
		if found := regexp.MustCompile(write).FindString(text); found != "" {
			t.Errorf("a command writes .env: %q", found)
		}
	}
	// what has to be in it
	for _, want := range []string{"ACCEPTED_SHA", "PRE_MERGE_SHA", "ia_check_accepted", "ia_wait_ready", "ia_compare", "ia_reinstall",
		"ia_remove", "ia_install", "--live", "--http-proxy", "--https-proxy", "--no-proxy", "cutover-lib.sh", "pre-merge-sha",
		"附录 A", "附录 B", "合并后的回滚"} {
		if !strings.Contains(text, want) {
			t.Errorf("the manual lacks %q", want)
		}
	}

	// the ia_ functions it calls are those the library defines
	lib, err := os.ReadFile(repoPath(t, "deploy", "cutover-lib.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range regexp.MustCompile(`\bia_[a-z_]+\b`).FindAllString(text, -1) {
		if !regexp.MustCompile(`(?m)^` + name + `\(\)`).Match(lib) {
			t.Errorf("%s is used in the manual and not defined in deploy/cutover-lib.sh", name)
		}
	}

	// AC-8: a path of the repository in backticks is there. Paths with $, <, *, spaces are patterns, not files.
	pathLike := regexp.MustCompile("`((?:deploy|backend|docs|frontend|agent|config)/[^`\\s$<*]*)`")
	for _, found := range pathLike.FindAllStringSubmatch(text, -1) {
		name := strings.TrimRight(strings.SplitN(found[1], "#", 2)[0], ".,;:)")
		if _, err := os.Stat(repoPath(t, filepath.FromSlash(name))); err != nil {
			t.Errorf("the manual names %s, which is not in the repository", found[1])
		}
	}
	// and so does a relative link
	for _, found := range regexp.MustCompile(`\]\(([^)#:]+\.md)(?:#[^)]*)?\)`).FindAllStringSubmatch(text, -1) {
		if _, err := os.Stat(repoPath(t, "docs", "operations", filepath.FromSlash(found[1]))); err != nil {
			t.Errorf("link to %s: %v", found[1], err)
		}
	}
}

// R5-D4: the old worktree is removed last, and only if the reinstall succeeded: the two are one && chain.
func TestCutoverManualRemovesTheOldWorktreeLast(t *testing.T) {
	step := section(t, manual(t), "## 第 8 步")
	reinstall := strings.Index(step, "ia_reinstall")
	if reinstall < 0 {
		t.Fatal("step 8 does not reinstall")
	}
	chain := regexp.MustCompile(`ia_reinstall[^\n]*&&[ \t]*(?:\\\n[ \t]*)?git -C \$MAIN worktree remove`)
	if !chain.MatchString(step) {
		t.Error("step 8: worktree remove must follow ia_reinstall in one && chain")
	}
	if remove := strings.Index(step, "worktree remove"); remove < reinstall {
		t.Error("step 8 removes the worktree before it has reinstalled")
	}
	// the checks before the merge: the accepted commit is what $GO is on, and main has not moved
	for _, want := range []string{"ia_check_accepted $GO \"$ACCEPTED_SHA\"", "rev-parse main", "PRE_MERGE_SHA", "merge --ff-only \"$ACCEPTED_SHA\""} {
		if !strings.Contains(step, want) {
			t.Errorf("step 8 lacks %q", want)
		}
	}
	if strings.Index(step, "ia_check_accepted") > strings.Index(step, "merge --ff-only") {
		t.Error("step 8 merges before it has checked")
	}
}

// R5-D1: only the agent gets a proxy; the manual reads the Python service's, not the daily job's, and says so.
func TestCutoverManualCopiesTheProxy(t *testing.T) {
	step := section(t, manual(t), "## 第 1 步")
	for _, want := range []string{"plutil -extract EnvironmentVariables.", "PY_HTTP_PROXY", "PY_HTTPS_PROXY", "PY_NO_PROXY", "`.env` 不改"} {
		if !strings.Contains(step, want) {
			t.Errorf("step 1 lacks %q", want)
		}
	}
	// zsh does not word-split ${x:+--flag "value"}: the arguments come from an array that holds only the non-empty ones
	if !strings.Contains(step, `PROXY_ARGS+=(--http-proxy "$PY_HTTP_PROXY")`) {
		t.Error("step 1 does not build PROXY_ARGS from the non-empty proxies")
	}
	if strings.Contains(manual(t), ":+--http-proxy") {
		t.Error("the manual uses ${x:+--flag \"value\"}, which zsh does not split")
	}
	for _, name := range []string{"## 第 2 步", "## 第 8 步"} {
		if !strings.Contains(section(t, manual(t), name), `render.sh --repo`) || !strings.Contains(section(t, manual(t), name), `"${PROXY_ARGS[@]}"`) {
			t.Errorf("%s does not pass \"${PROXY_ARGS[@]}\" to render.sh", name)
		}
	}
}
