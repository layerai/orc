// Package routes picks the plugin that handles a piece of work.
//
// A route table maps patterns to plugin names. A pattern is an exact key
// (video.lip_sync), a prefix ending in .* (video.*), or * for everything. The
// most specific pattern wins: an exact key, then the longest prefix, then *.
package routes

import "strings"

// ValidPattern reports whether a pattern has one of the three accepted shapes.
func ValidPattern(pattern string) bool {
	if pattern == "*" {
		return true
	}

	body := strings.TrimSuffix(pattern, ".*")

	return body != "" && !strings.Contains(body, "*")
}

// Match returns the route for key and the pattern that matched. A route is
// a plugin name, or a richer value such as a generate route's plugin and model.
func Match[V any](table map[string]V, key string) (route V, pattern string, ok bool) {
	if route, ok := table[key]; ok {
		return route, key, true
	}

	best := ""
	for candidate := range table {
		prefix, isPrefix := strings.CutSuffix(candidate, ".*")
		if !isPrefix || !strings.HasPrefix(key, prefix+".") {
			continue
		}

		if len(candidate) > len(best) {
			best = candidate
		}
	}

	if best != "" {
		return table[best], best, true
	}

	if route, ok := table["*"]; ok {
		return route, "*", true
	}

	return route, "", false
}
