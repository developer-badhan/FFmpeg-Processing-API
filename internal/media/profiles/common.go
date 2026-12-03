// Package profiles implements the fixed, allowlisted processing pipelines.
// Clients choose a profile name and a typed option set; they never supply
// FFmpeg flags, filter graphs, paths or URLs.
package profiles

import "fmt"

func oneOf(value string, allowed ...string) bool {
	for _, a := range allowed {
		if value == a {
			return true
		}
	}
	return false
}

func enumDetail(field, value string, allowed ...string) string {
	return fmt.Sprintf("must be one of %v (got %q)", allowed, value)
}
