package contracttest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// executionModules are the golden directories written one file per function (scripts/contracts/export_golden_execution.py)
// and read with Cases. The analysis directories are one file per case and are read through internal/platform/golden.
var executionModules = []string{"account", "basis", "plan", "retrospect", "targets"}

// unreadGolden lists, sorted, the files under <root>/contracts/golden that no test reads. Every package is tested in its
// own process, so what was read cannot be collected while running: the Go sources are searched instead for
// contracttest.Cases(t, "<module>", "<function>") with literal names inside a Test function.
func unreadGolden(t testing.TB, root string) []string {
	t.Helper()
	read := map[string]bool{}
	walk(t, filepath.Join(root, "backend"), "_test.go", func(path string) {
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv != nil || !strings.HasPrefix(function.Name.Name, "Test") {
				continue
			}
			ast.Inspect(function, func(node ast.Node) bool {
				if name, ok := goldenRead(node); ok {
					read[name] = true
				}
				return true
			})
		}
	})
	golden := filepath.Join(root, "contracts", "golden")
	var unread []string
	walk(t, golden, ".json", func(path string) {
		name, err := filepath.Rel(golden, path)
		if err != nil {
			t.Fatal(err)
		}
		name = filepath.ToSlash(name)
		if module, _, _ := strings.Cut(name, "/"); !slices.Contains(executionModules, module) {
			return // read through platform/golden in its own layout (phase 3); see scripts/contracts/export_golden.py
		}
		if !read[name] {
			unread = append(unread, name)
		}
	})
	slices.Sort(unread)
	return unread
}

// goldenRead returns "<module>/<function>.json" when node is a call of contracttest.Cases with literal names.
func goldenRead(node ast.Node) (string, bool) {
	call, ok := node.(*ast.CallExpr)
	if !ok || len(call.Args) != 3 {
		return "", false
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Cases" {
		return "", false
	}
	if from, ok := selector.X.(*ast.Ident); !ok || from.Name != "contracttest" {
		return "", false
	}
	var names [2]string
	for i, argument := range call.Args[1:] {
		literal, ok := argument.(*ast.BasicLit)
		if !ok {
			return "", false
		}
		value, err := strconv.Unquote(literal.Value)
		if err != nil {
			return "", false
		}
		names[i] = value
	}
	return names[0] + "/" + names[1] + ".json", true
}

// walk calls visit for every file below dir whose name ends in suffix.
func walk(t testing.TB, dir, suffix string, visit func(path string)) {
	t.Helper()
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.HasSuffix(path, suffix) {
			visit(path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// A golden file nobody reads proves nothing, so it must not sit there looking like it does.
func TestEveryGoldenFileIsRead(t *testing.T) {
	for _, name := range unreadGolden(t, Root(t)) {
		t.Errorf("contracts/golden/%s: no Test function reads it with contracttest.Cases", name)
	}
}

func TestUnreadGoldenFindsFilesWithoutAReader(t *testing.T) {
	root := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"account/build", "account/commented", "account/helper_only", "account/zz_unread", "plan/build", "account/sub/build"} {
		write("contracts/golden/"+name+".json", "{}")
	}
	write("backend/internal/domain/account/account_test.go", `package account_test

func TestBuild(t *testing.T) {
	for _, c := range contracttest.Cases(t, "account", "build") {
		_ = c
	}
	// contracttest.Cases(t, "account", "commented")
}

func neverCalled(t *testing.T) { contracttest.Cases(t, "account", "helper_only") }
`)
	want := []string{"account/commented.json", "account/helper_only.json", "account/sub/build.json", "account/zz_unread.json", "plan/build.json"}
	if got := unreadGolden(t, root); !slices.Equal(got, want) {
		t.Errorf("unread = %q, want %q", got, want)
	}
}
