package scripts_test

// The relative links of the live documents must point at files that exist. The checker is the Go counterpart of the
// old tests/test_docs_links.py and follows its rules: fenced code blocks and inline code are not links, http(s),
// mailto and in-page anchors are skipped, a fragment is cut off, and the target is resolved from the document's own
// directory. docs/specs, docs/plans, docs/team and docs/archive are history and are not checked.

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// excluded are the directories of history and of build output: nothing below them is a live document.
var excluded = []string{"docs/specs", "docs/plans", "docs/team", "docs/archive"}

// liveDocuments lists, absolute and sorted, README.md, the Markdown files of docs/ outside the history directories,
// and those of backend/, frontend/ and deploy/ outside node_modules and dist.
func liveDocuments(root string) ([]string, error) {
	var documents []string
	if _, err := os.Stat(filepath.Join(root, "README.md")); err == nil {
		documents = append(documents, filepath.Join(root, "README.md"))
	}
	for _, top := range []string{"docs", "backend", "frontend", "deploy"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) && path == filepath.Join(root, top) {
					return nil
				}
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if entry.IsDir() {
				if entry.Name() == "node_modules" || entry.Name() == "dist" || slices.Contains(excluded, rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(entry.Name(), ".md") {
				documents = append(documents, path)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(documents)
	return documents, nil
}

var (
	inlineCode = regexp.MustCompile("`[^`\n]*`")
	link       = regexp.MustCompile(`\[[^\]]*\]\(([^)\s]+)(?:\s+"[^"]*")?\)`)
)

// withoutCode drops the fenced code blocks (``` and ~~~) and the inline code spans, where a bracket pair followed by
// parentheses is an example and not a link.
func withoutCode(text string) string {
	var kept []string
	fence := ""
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
		case strings.HasPrefix(trimmed, "```"):
			fence = "```"
		case strings.HasPrefix(trimmed, "~~~"):
			fence = "~~~"
		default:
			kept = append(kept, inlineCode.ReplaceAllString(line, ""))
		}
	}
	return strings.Join(kept, "\n")
}

// brokenLinks reports "document → target" (the document relative to root, the target without its fragment) for each
// relative link whose file does not exist. Links to http(s), mailto and in-page anchors are skipped.
func brokenLinks(root string, documents []string) []string {
	var broken []string
	for _, document := range documents {
		data, err := os.ReadFile(document)
		if err != nil {
			rel, _ := filepath.Rel(root, document)
			broken = append(broken, filepath.ToSlash(rel)+" → (unreadable)")
			continue
		}
		for _, match := range link.FindAllStringSubmatch(withoutCode(string(data)), -1) {
			target := match[1]
			if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "mailto:") || strings.HasPrefix(target, "#") {
				continue
			}
			target, _, _ = strings.Cut(target, "#")
			if target == "" {
				continue
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(document), filepath.FromSlash(target))); err != nil {
				rel, _ := filepath.Rel(root, document)
				broken = append(broken, filepath.ToSlash(rel)+" → "+target)
			}
		}
	}
	return broken
}

func TestLiveDocLinks(t *testing.T) {
	root := repoPath(t)
	documents, err := liveDocuments(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(documents) < 30 {
		t.Fatalf("only %d live documents found, the walk is wrong: %v", len(documents), documents)
	}
	for _, want := range []string{"README.md", "docs/README.md", "docs/operations/go-cutover.md", "backend/README.md", "frontend/README.md", "deploy/README.md"} {
		if !slices.Contains(documents, filepath.Join(root, filepath.FromSlash(want))) {
			t.Errorf("%s is not among the live documents", want)
		}
	}
	for _, document := range documents {
		rel, _ := filepath.Rel(root, document)
		for _, skipped := range []string{"docs/specs/", "docs/plans/", "docs/team/", "docs/archive/", "/node_modules/", "/dist/"} {
			if strings.Contains("/"+filepath.ToSlash(rel), skipped) {
				t.Errorf("%s should not be checked", rel)
			}
		}
	}
	for _, broken := range brokenLinks(root, documents) {
		t.Errorf("broken link: %s", broken)
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A broken link in a sample document is reported; the same link inside a fence, an inline code span, or in a
// document outside the checked set is not.
func TestDocLinkCheckerCatches(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "README.md"), "# sample\n\n"+
		"[good](docs/there.md) [with fragment](docs/there.md#part) [titled](docs/there.md \"title\")\n"+
		"[anchor](#top) [web](https://example.com/x) [web2](http://example.com/y) [mail](mailto:a@b.c)\n"+
		"[broken](docs/missing.md)\n"+
		"[broken with fragment](docs/gone.md#part)\n"+
		"`[inline](docs/inline-missing.md)`\n\n"+
		"```\n[fenced](docs/fenced-missing.md)\n```\n\n"+
		"~~~\n[tilde](docs/tilde-missing.md)\n~~~\n")
	write(t, filepath.Join(dir, "docs", "there.md"), "[up](../README.md) [sibling](missing-sibling.md)\n")
	write(t, filepath.Join(dir, "docs", "specs", "x.md"), "[deleted](../../investment_assistant/gone.py)\n")
	write(t, filepath.Join(dir, "docs", "archive", "y.md"), "[deleted](nothing.md)\n")
	write(t, filepath.Join(dir, "frontend", "node_modules", "pkg", "README.md"), "[deleted](nothing.md)\n")
	write(t, filepath.Join(dir, "frontend", "README.md"), "[ok](../README.md)\n")

	documents, err := liveDocuments(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, document := range documents {
		rel, _ := filepath.Rel(dir, document)
		names = append(names, filepath.ToSlash(rel))
	}
	slices.Sort(names)
	if want := []string{"README.md", "docs/there.md", "frontend/README.md"}; !slices.Equal(names, want) {
		t.Fatalf("live documents %v, want %v", names, want)
	}
	got := brokenLinks(dir, documents)
	want := []string{"README.md → docs/missing.md", "README.md → docs/gone.md", "docs/there.md → missing-sibling.md"}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("broken links %v, want %v", got, want)
	}
}
