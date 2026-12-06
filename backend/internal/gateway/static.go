package gateway

import (
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// serveStatic mirrors investment_assistant/api/static_files.py: only GET (and HEAD) of / and /assets/ are static. It
// reports whether it answered the request.
func serveStatic(c *gin.Context, dir string) bool {
	if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
		return false
	}
	path := c.Request.URL.Path // already percent-decoded
	isIndex := path == "/"
	if !isIndex && !strings.HasPrefix(path, "/assets/") {
		return false
	}
	name := strings.TrimPrefix(path, "/")
	if isIndex {
		name = "index.html"
	}
	target := filepath.Join(dir, filepath.FromSlash(name)) // Join resolves any ".."
	if !within(dir, target) || escapesThroughLink(dir, target) {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden"})
		return true
	}
	info, err := os.Stat(target)
	if err != nil || !info.Mode().IsRegular() {
		if !isIndex {
			return false
		}
		c.JSON(http.StatusServiceUnavailable,
			gin.H{"error": "frontend_not_built", "expected": filepath.Join(dir, "index.html")})
		return true
	}
	content, err := os.ReadFile(target)
	if err != nil {
		return false
	}
	kind := mime.TypeByExtension(filepath.Ext(target))
	if kind == "" {
		kind = "application/octet-stream"
	}
	if strings.HasPrefix(kind, "text/") && !strings.Contains(kind, "charset") {
		kind += "; charset=utf-8"
	}
	c.Data(http.StatusOK, kind, content)
	return true
}

func within(dir, target string) bool {
	relative, err := filepath.Rel(dir, target)
	return err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// escapesThroughLink reports whether an existing target resolves, following symlinks, to somewhere outside dir.
func escapesThroughLink(dir, target string) bool {
	resolved, err := filepath.EvalSymlinks(target)
	if err != nil {
		return false // it does not exist; the caller answers 404 or 503
	}
	root, err := filepath.EvalSymlinks(dir)
	return err != nil || !within(root, resolved)
}
