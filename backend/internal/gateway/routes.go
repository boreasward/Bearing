package gateway

import "strings"

// Target is a destination of the route table.
type Target string

// TargetPython is the Python service that still answers every interface that has not been migrated. Later phases add
// research, portfolio and the other services.
const TargetPython Target = "python"

// Route sends requests under Prefix to Target. An empty Method matches every method.
type Route struct {
	Prefix string
	Method string
	Target Target
}

// Routes is the one table that decides where an /api/ request goes. When an interface has been migrated, add its
// longer prefix here with the owning service as the target.
var Routes = []Route{{Prefix: "/api/", Target: TargetPython}}

// Resolve returns the target of the longest matching prefix.
func Resolve(method, path string) (Target, bool) { return resolve(Routes, method, path) }

func resolve(table []Route, method, path string) (Target, bool) {
	var best *Route
	for i := range table {
		route := &table[i]
		if (route.Method == "" || route.Method == method) && strings.HasPrefix(path, route.Prefix) &&
			(best == nil || len(route.Prefix) > len(best.Prefix)) {
			best = route
		}
	}
	if best == nil {
		return "", false
	}
	return best.Target, true
}
