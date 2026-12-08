package archtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func list(t *testing.T) []Package {
	t.Helper()
	command := exec.Command("go", "list", "-json", "-tags=live", "./...")
	command.Dir = filepath.Join("..", "..") // the module root
	var stderr bytes.Buffer
	command.Stderr = &stderr
	out, err := command.Output()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}
	var packages []Package
	decoder := json.NewDecoder(bytes.NewReader(out))
	for {
		var p Package
		if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
			return packages
		} else if err != nil {
			t.Fatal(err)
		}
		packages = append(packages, p)
	}
}

func TestArchitecture(t *testing.T) {
	packages := list(t)
	seen := func(path string) bool {
		return slices.ContainsFunc(packages, func(p Package) bool { return p.ImportPath == Module+"/"+path })
	}
	for _, path := range []string{"cmd/ia", "internal/gateway", "internal/marketdata", "internal/platform/db"} {
		if !seen(path) {
			t.Fatalf("go list did not report %s: the check would be empty", path)
		}
	}
	for _, violation := range Check(packages) {
		t.Error(violation)
	}
}

// pkg builds a synthetic package; a path or import written without a domain is relative to the module.
func pkg(path string, imports ...string) Package {
	full := func(p string) string {
		if strings.HasPrefix(p, "internal/") || strings.HasPrefix(p, "cmd/") {
			return Module + "/" + p
		}
		return p
	}
	p := Package{ImportPath: full(path)}
	for _, imported := range imports {
		p.Imports = append(p.Imports, full(imported))
	}
	return p
}

func rules(violations []Violation) []string {
	var found []string
	for _, v := range violations {
		found = append(found, v.Rule)
	}
	return found
}

func rejects(t *testing.T, rule string, p Package) {
	t.Helper()
	if found := rules(Check([]Package{p})); !slices.Equal(found, []string{rule}) {
		t.Errorf("%s importing %v: violations %v, want one %s", p.ImportPath, p.Imports, found, rule)
	}
}

func allows(t *testing.T, p Package) {
	t.Helper()
	if found := Check([]Package{p}); len(found) != 0 {
		t.Errorf("%s importing %v: %v", p.ImportPath, p.Imports, found)
	}
}

func TestRejectsUnknownTopLevel(t *testing.T) {
	rejects(t, RuleTop, pkg("internal/foo"))
	rejects(t, RuleTop, pkg("internal/foo/bar"))
	allows(t, pkg("internal/research/service"))
	allows(t, pkg("internal/clients/marketdata"))
	allows(t, pkg("cmd/ia", "internal/marketdata/datasource/yahoo", "internal/platform/db"))
}

func TestRejectsCrossServiceImport(t *testing.T) {
	rejects(t, RuleIsolation, pkg("internal/gateway", "internal/marketdata"))
	rejects(t, RuleIsolation, pkg("internal/research/service", "internal/portfolio/model"))
	rejects(t, RuleIsolation, pkg("internal/clients/marketdata", "internal/marketdata/model"))
	rejects(t, RuleIsolation, pkg("internal/platform/db", "internal/gateway"))
	rejects(t, RuleIsolation, pkg("internal/domain/rules", "internal/clients/research"))
	allows(t, pkg("internal/gateway", "internal/clients/marketdata", "internal/platform/config", "internal/domain/calendar"))
	allows(t, pkg("internal/marketdata", "internal/marketdata/datasource/yahoo"))
}

func TestRejectsLayerViolation(t *testing.T) {
	rejects(t, RuleLayer, pkg("internal/domain/x", "gorm.io/gorm"))
	rejects(t, RuleLayer, pkg("internal/domain/x", "internal/platform/db"))
	rejects(t, RuleLayer, pkg("internal/domain/x", "github.com/gin-gonic/gin"))
	rejects(t, RuleLayer, pkg("internal/domain/x", "internal/platform/config"))
	rejects(t, RuleLayer, pkg("internal/marketdata/datasource/sec", "gorm.io/gorm"))
	rejects(t, RuleLayer, pkg("internal/marketdata/datasource/sec", "internal/marketdata/repository"))
	rejects(t, RuleLayer, pkg("internal/marketdata/datasource/sec", "internal/platform/db"))
	rejects(t, RuleLayer, pkg("internal/portfolio/repository", "internal/portfolio/service"))
	rejects(t, RuleLayer, pkg("internal/portfolio/repository", "internal/platform/config"))
	rejects(t, RuleLayer, pkg("internal/portfolio/service", "internal/portfolio/handler"))
	rejects(t, RuleLayer, pkg("cmd/research", "internal/portfolio/handler"))
	rejects(t, RuleLayer, pkg("internal/agent/service", "internal/agent/mcp"))
	allows(t, pkg("internal/domain/x", "time", "encoding/json", "github.com/shopspring/decimal", "internal/domain/y"))
	allows(t, pkg("internal/portfolio/repository",
		"gorm.io/gorm", "internal/portfolio/model", "internal/domain/x", "internal/platform/db"))
	allows(t, pkg("internal/portfolio", "internal/portfolio/handler"))
	allows(t, pkg("cmd/portfolio", "internal/portfolio/handler"))
	allows(t, pkg("internal/portfolio/handler", "internal/portfolio/handler/dto"))
}

func TestRejectsGoYfinanceOutsideYahoo(t *testing.T) {
	const library = "github.com/wnjoon/go-yfinance/pkg/ticker"
	rejects(t, RuleLibrary, pkg("internal/marketdata/service", library))
	rejects(t, RuleLibrary, pkg("internal/marketdata/datasource/yahoo/yahooparity", library))
	rejects(t, RuleLibrary, pkg("cmd/ia", library))
	tests := pkg("internal/marketdata")
	tests.TestImports = []string{library}
	rejects(t, RuleLibrary, tests)
	external := pkg("cmd/ia")
	external.XTestImports = []string{library}
	rejects(t, RuleLibrary, external)
	allows(t, pkg("internal/marketdata/datasource/yahoo", library, "github.com/wnjoon/go-yfinance/pkg/models"))
}

// through builds a package whose forbidden dependency arrives through an intermediate package: the direct import is
// allowed and only the dependency list gives it away.
func through(path, intermediate string, deps ...string) Package {
	p := pkg(path, intermediate)
	p.Deps = pkg(path, append([]string{intermediate}, deps...)...).Imports
	return p
}

func TestRejectsTransitiveDatabaseDependency(t *testing.T) {
	const datasource, domain = "internal/marketdata/datasource/sec", "internal/domain/rules"
	for _, forbidden := range []string{"gorm.io/gorm", "database/sql", "github.com/jackc/pgx/v5/stdlib"} {
		rejects(t, RuleDeps, through(datasource, "internal/platform/httpx", forbidden))
		rejects(t, RuleDeps, through(domain, "internal/domain/calendar", forbidden))
	}
	// A platform package that reaches the database, or one that reaches another layer of the service.
	rejects(t, RuleDeps, through(datasource, "internal/platform/httpx", "internal/platform/db"))
	rejects(t, RuleDeps, through(datasource, "internal/platform/httpx", "internal/marketdata/model"))
	// decimal implements sql's value interfaces; the driver package is not a database.
	allows(t, through(domain, "github.com/shopspring/decimal", "database/sql/driver"))
	allows(t, through(datasource, "internal/platform/httpx", "net/http", "database/sql/driver"))
	// Other layers may reach the database.
	allows(t, through("internal/marketdata/repository", "internal/platform/db", "gorm.io/gorm", "database/sql"))
}

func TestDatasourceImportsOnlyPlatformFromTheModule(t *testing.T) {
	const datasource = "internal/marketdata/datasource/sec"
	rejects(t, RuleLayer, pkg(datasource, "internal/domain/calendar"))
	rejects(t, RuleLayer, pkg(datasource, "internal/marketdata/model"))
	rejects(t, RuleLayer, pkg(datasource, "internal/platform/db/dbtest"))
	allows(t, pkg(datasource, "internal/platform/httpx", "internal/platform/config", "net/http"))
	allows(t, pkg("internal/marketdata/datasource/yahoo/yahooparity", "internal/marketdata/datasource/yahoo"))
}

func TestListReportsDependencies(t *testing.T) {
	for _, p := range list(t) {
		if p.ImportPath == Module+"/internal/marketdata/datasource/yahoo" {
			if len(p.Deps) <= len(p.Imports) {
				t.Fatalf("go list reported %d dependencies for %d imports: the transitive check would be empty",
					len(p.Deps), len(p.Imports))
			}
			return
		}
	}
	t.Fatal("go list did not report the Yahoo wrapper")
}

// The temporary exceptions of the migration were settled in phase 5: none is left worded as still to be done.
func TestOwnershipHasNoPendingPhase5(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "OWNERSHIP.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, pending := range []string{"第 5 期改", "第 5 期之后"} {
		if strings.Contains(string(data), pending) {
			t.Errorf("OWNERSHIP.md still says %q", pending)
		}
	}
}
