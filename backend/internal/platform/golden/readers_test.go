package golden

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

	"github.com/boreasward/Bearing/backend/internal/platform/config"
)

// A golden file nobody reads proves nothing, so it must not sit there looking like it does. Every package is tested in
// its own process, so what was read cannot be collected while running: the Go sources are searched instead for
// golden.Cases(t, "<module>", "<prefix>") and golden.One(t, "<module>", "<name>") with literal names inside a Test
// function.
func unread(t testing.TB, root string) []string {
	t.Helper()
	type read struct {
		module, name string
		prefix       bool
	}
	var reads []read
	walkFiles(t, filepath.Join(root, "backend"), "_test.go", func(path string) {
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
				if kind, module, name, ok := goldenCall(node); ok {
					reads = append(reads, read{module, name, kind == "Cases"})
				}
				return true
			})
		}
	})
	golden := filepath.Join(root, "backend", "testdata", "golden")
	var out []string
	walkFiles(t, golden, ".json", func(path string) {
		relative, err := filepath.Rel(golden, path)
		if err != nil {
			t.Fatal(err)
		}
		relative = filepath.ToSlash(relative)
		cut := strings.LastIndex(relative, "/")
		module, name := relative[:max(cut, 0)], strings.TrimSuffix(relative[cut+1:], ".json")
		if !slices.ContainsFunc(reads, func(r read) bool {
			return r.module == module && (r.name == name || r.prefix && strings.HasPrefix(name, r.name))
		}) {
			out = append(out, relative)
		}
	})
	slices.Sort(out)
	return out
}

// goldenCall is a call of golden.Cases or golden.One whose module and name are literals.
func goldenCall(node ast.Node) (kind, module, name string, ok bool) {
	call, isCall := node.(*ast.CallExpr)
	if !isCall || len(call.Args) != 3 {
		return "", "", "", false
	}
	selector, isSelector := call.Fun.(*ast.SelectorExpr)
	if !isSelector || selector.Sel.Name != "Cases" && selector.Sel.Name != "One" {
		return "", "", "", false
	}
	if from, isIdent := selector.X.(*ast.Ident); !isIdent || from.Name != "golden" {
		return "", "", "", false
	}
	var literals [2]string
	for i, argument := range call.Args[1:] {
		literal, isLiteral := argument.(*ast.BasicLit)
		if !isLiteral {
			return "", "", "", false
		}
		value, err := strconv.Unquote(literal.Value)
		if err != nil {
			return "", "", "", false
		}
		literals[i] = value
	}
	return selector.Sel.Name, literals[0], literals[1], true
}

// walkFiles calls visit for every file below dir whose name ends in suffix.
func walkFiles(t testing.TB, dir, suffix string, visit func(path string)) {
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

func TestEveryGoldenFileIsRead(t *testing.T) {
	root, err := config.RepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range unread(t, root) {
		t.Errorf("testdata/golden/%s: no Test function reads it with golden.Cases or golden.One", name)
	}
}

func TestReaderScanFindsUnreadFile(t *testing.T) {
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
	for _, name := range []string{"account/build.one", "account/build.two", "account/named", "account/commented",
		"account/helper_only", "account/zz_unread", "plan/build.one", "account/sub/build.one", "adapters/bars/x"} {
		write("backend/testdata/golden/"+name+".json", "{}")
	}
	write("backend/internal/domain/account/account_test.go", `package account_test

func TestBuild(t *testing.T) {
	for _, c := range golden.Cases(t, "account", "build.") {
		_ = c
	}
	golden.One(t, "account", "named")
	for _, c := range golden.Cases(t, "adapters/bars", "") {
		_ = c
	}
	// golden.One(t, "account", "commented")
}

func neverCalled(t *testing.T) { golden.One(t, "account", "helper_only") }
`)
	want := []string{"account/commented.json", "account/helper_only.json", "account/sub/build.one.json",
		"account/zz_unread.json", "plan/build.one.json"}
	if got := unread(t, root); !slices.Equal(got, want) {
		t.Errorf("unread = %q, want %q", got, want)
	}
}
