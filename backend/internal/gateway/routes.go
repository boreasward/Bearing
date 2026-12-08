package gateway

import "strings"

// Target is a destination of the route table.
type Target string

const (
	// TargetPython is the Python service: what it answers now is only what no rule names.
	TargetPython Target = "python"
	// TargetPortfolio is the portfolio service: plans, account, ledger, retrospect, today and the write interfaces.
	TargetPortfolio Target = "portfolio"
	// TargetResearch is the research service: watchlist, signal statistics, market, backtest and run records.
	TargetResearch Target = "research"
	// TargetAgent is the agent service: briefs, chats and the runtime settings.
	TargetAgent Target = "agent"
)

// Route sends a request to Target. A route is either an exact pattern or a prefix, never both.
//
//   - Pattern matches the path segment by segment ("/"-separated); "{}" matches any one non-empty segment. A pattern
//     route must name its Method, so a path that is migrated for GET only keeps going to Python for every other method.
//   - Prefix matches the start of the path (the Phase 0 form). An empty Method matches every method.
type Route struct {
	Method  string
	Pattern string
	Prefix  string
	Target  Target
}

// Routes is the one table that decides where an /api/ request goes. Exact rules win over prefixes, so anything a rule
// does not name exactly (a trailing slash, HEAD, an unlisted method) keeps the behaviour it has on Python today.
var Routes = []Route{
	// portfolio: reads
	{Method: "GET", Pattern: "/api/today", Target: TargetPortfolio},
	{Method: "GET", Pattern: "/api/plans", Target: TargetPortfolio},
	{Method: "GET", Pattern: "/api/plans/{}", Target: TargetPortfolio},
	{Method: "GET", Pattern: "/api/account", Target: TargetPortfolio},
	{Method: "GET", Pattern: "/api/ledger", Target: TargetPortfolio},
	{Method: "GET", Pattern: "/api/retrospect", Target: TargetPortfolio},
	// portfolio: writes
	{Method: "POST", Pattern: "/api/trades", Target: TargetPortfolio},
	{Method: "POST", Pattern: "/api/cash-flows", Target: TargetPortfolio},
	{Method: "POST", Pattern: "/api/reconcile", Target: TargetPortfolio},
	{Method: "POST", Pattern: "/api/voids", Target: TargetPortfolio},
	{Method: "POST", Pattern: "/api/plans/{}/stop-order", Target: TargetPortfolio},
	{Method: "POST", Pattern: "/api/plans/{}/raise-stop", Target: TargetPortfolio},
	{Method: "POST", Pattern: "/api/plans/{}/cancel", Target: TargetPortfolio},
	// research: reads
	{Method: "GET", Pattern: "/api/watchlist", Target: TargetResearch},
	{Method: "GET", Pattern: "/api/watchlist/{}", Target: TargetResearch},
	{Method: "GET", Pattern: "/api/signals/stats", Target: TargetResearch},
	{Method: "GET", Pattern: "/api/market", Target: TargetResearch},
	{Method: "GET", Pattern: "/api/backtest", Target: TargetResearch},
	{Method: "GET", Pattern: "/api/backtest/reference", Target: TargetResearch},
	{Method: "GET", Pattern: "/api/backtest/history", Target: TargetResearch},
	{Method: "GET", Pattern: "/api/runs", Target: TargetResearch},
	// agent
	{Method: "GET", Pattern: "/api/briefs", Target: TargetAgent},
	{Method: "GET", Pattern: "/api/briefs/latest", Target: TargetAgent},
	{Method: "GET", Pattern: "/api/briefs/{}", Target: TargetAgent},
	{Method: "GET", Pattern: "/api/chats", Target: TargetAgent},
	{Method: "GET", Pattern: "/api/chats/{}", Target: TargetAgent},
	{Method: "GET", Pattern: "/api/chats/{}/calls", Target: TargetAgent},
	{Method: "GET", Pattern: "/api/settings", Target: TargetAgent},
	{Method: "GET", Pattern: "/api/settings/options", Target: TargetAgent},
	{Method: "POST", Pattern: "/api/chats", Target: TargetAgent},
	{Method: "POST", Pattern: "/api/chats/{}/messages", Target: TargetAgent},
	{Method: "POST", Pattern: "/api/chats/{}/cancel", Target: TargetAgent},
	{Method: "PUT", Pattern: "/api/settings", Target: TargetAgent},
	// whatever no rule names exactly (a trailing slash, HEAD, an unlisted method or path) stays on Python
	{Prefix: "/api/", Target: TargetPython},
}

// Resolve returns the target of the matching exact rule, else of the longest matching prefix.
func Resolve(method, path string) (Target, bool) { return resolve(Routes, method, path) }

func resolve(table []Route, method, path string) (Target, bool) {
	for i := range table {
		route := &table[i]
		if route.Pattern != "" && route.Method == method && matchPattern(route.Pattern, path) {
			return route.Target, true
		}
	}
	var best *Route
	for i := range table {
		route := &table[i]
		if route.Prefix != "" && (route.Method == "" || route.Method == method) && strings.HasPrefix(path, route.Prefix) &&
			(best == nil || len(route.Prefix) > len(best.Prefix)) {
			best = route
		}
	}
	if best == nil {
		return "", false
	}
	return best.Target, true
}

// matchPattern compares path with pattern one "/"-separated segment at a time; "{}" matches a non-empty segment.
func matchPattern(pattern, path string) bool {
	want := strings.Split(pattern, "/")
	got := strings.Split(path, "/")
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if want[i] == "{}" {
			if got[i] == "" {
				return false
			}
		} else if want[i] != got[i] {
			return false
		}
	}
	return true
}
