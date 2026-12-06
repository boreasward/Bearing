// Package archtest holds the structure rules of the module. TestArchitecture runs them on every package; rules about
// packages that do not exist yet simply pass until a later phase adds them.
package archtest

import (
	"fmt"
	"slices"
	"strings"
)

// Module is the module path.
const Module = "github.com/boreasward/Bearing/backend"

const (
	internalPrefix = Module + "/internal/"
	yahooPackage   = Module + "/internal/marketdata/datasource/yahoo"
	yahooLibrary   = "github.com/wnjoon/go-yfinance"
)

// The rules a Violation can name.
const (
	RuleTop       = "top-level"   // internal/ holds only services and the shared directories
	RuleIsolation = "isolation"   // services do not import each other
	RuleLayer     = "layering"    // spec §4.1, inside every service
	RuleLibrary   = "go-yfinance" // only the Yahoo wrapper imports the library
)

var services = []string{"gateway", "marketdata", "research", "portfolio", "agent", "scheduler"}

var shared = []string{"platform", "domain", "clients", "archtest"}

// Package is the part of `go list -json` the rules read.
type Package struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

// Violation is one import (or, for RuleTop, one package) that breaks a rule.
type Violation struct {
	Rule    string
	Package string
	Import  string
}

func (v Violation) String() string {
	if v.Import == "" {
		return fmt.Sprintf("[%s] %s is not an allowed directory", v.Rule, v.Package)
	}
	return fmt.Sprintf("[%s] %s must not import %s", v.Rule, v.Package, v.Import)
}

// under reports whether path is root or lies below it.
func under(path, root string) bool { return path == root || strings.HasPrefix(path, root+"/") }

// split returns the directories of a package below internal/, or nil outside it.
func split(path string) []string {
	rest, found := strings.CutPrefix(path, internalPrefix)
	if !found {
		return nil
	}
	return strings.Split(rest, "/")
}

// serviceOf returns the service a package belongs to, or "".
func serviceOf(path string) string {
	if parts := split(path); parts != nil && slices.Contains(services, parts[0]) {
		return parts[0]
	}
	return ""
}

// Check applies every rule to packages. Layering and isolation look at the imports of the shipped code; the library
// boundary also looks at test files.
func Check(packages []Package) []Violation {
	var found []Violation
	for _, p := range packages {
		if parts := split(p.ImportPath); parts != nil &&
			!slices.Contains(services, parts[0]) && !slices.Contains(shared, parts[0]) {
			found = append(found, Violation{Rule: RuleTop, Package: p.ImportPath})
		}
		for _, imported := range p.Imports {
			if breaksIsolation(p.ImportPath, imported) {
				found = append(found, Violation{RuleIsolation, p.ImportPath, imported})
			} else if breaksLayering(p.ImportPath, imported) {
				found = append(found, Violation{RuleLayer, p.ImportPath, imported})
			}
		}
		if p.ImportPath == yahooPackage {
			continue
		}
		for _, imported := range slices.Concat(p.Imports, p.TestImports, p.XTestImports) {
			if under(imported, yahooLibrary) {
				found = append(found, Violation{RuleLibrary, p.ImportPath, imported})
			}
		}
	}
	return found
}

// breaksIsolation: internal/<a> never imports internal/<b>; shared and client packages import no service, and shared
// packages no client either. cmd/ assembles programs and may import any of them.
func breaksIsolation(path, imported string) bool {
	parts := split(path)
	if parts == nil {
		return false
	}
	target := serviceOf(imported)
	switch parts[0] {
	case "platform", "domain":
		return target != "" || under(imported, internalPrefix+"clients")
	case "clients":
		return target != ""
	}
	own := serviceOf(path)
	return own != "" && target != "" && own != target
}

// breaksLayering applies spec §4.1 inside each service and to domain/.
func breaksLayering(path, imported string) bool {
	targetParts := split(imported)
	// handler, router and mcp are the outer edge: only their service's assembly package and command import them.
	if owner := serviceOf(imported); owner != "" && len(targetParts) > 1 &&
		slices.Contains([]string{"handler", "router", "mcp"}, targetParts[1]) {
		edge := internalPrefix + owner + "/" + targetParts[1]
		if !under(path, edge) && path != internalPrefix+owner && path != Module+"/cmd/"+owner {
			return true
		}
	}
	parts := split(path)
	if parts == nil {
		return false
	}
	gorm := under(imported, "gorm.io")
	repository := len(targetParts) > 1 && targetParts[1] == "repository"
	database := under(imported, internalPrefix+"platform/db")
	if parts[0] == "domain" {
		standard := !strings.Contains(strings.Split(imported, "/")[0], ".")
		return !standard && imported != "github.com/shopspring/decimal" && !under(imported, internalPrefix+"domain")
	}
	if serviceOf(path) == "" || len(parts) < 2 {
		return false
	}
	switch parts[1] {
	case "datasource":
		return gorm || repository || database
	case "repository":
		return under(imported, Module) && !database &&
			!under(imported, internalPrefix+parts[0]+"/model") &&
			!under(imported, internalPrefix+parts[0]+"/repository") &&
			!under(imported, internalPrefix+"domain")
	}
	return false
}
