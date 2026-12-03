package auth

import "strings"

// Scope constants used by the API routes.
const (
	ScopeProbe     = "probe"
	ScopeJobsWrite = "jobs:write"
	ScopeJobsRead  = "jobs:read"
)

// DefaultScopes is granted to newly created keys.
var DefaultScopes = []string{ScopeProbe, ScopeJobsWrite, ScopeJobsRead}

// JoinScopes serializes scopes for storage.
func JoinScopes(scopes []string) string { return strings.Join(scopes, ",") }

// ParseScopes splits a stored scope list, trimming whitespace and dropping
// empty entries.
func ParseScopes(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// HasScope reports whether the scope set contains the required scope.
func HasScope(scopes []string, required string) bool {
	if required == "" {
		return true
	}
	for _, s := range scopes {
		if s == required {
			return true
		}
	}
	return false
}
