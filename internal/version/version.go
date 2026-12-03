// Package version reports the build version of the service.
package version

import "runtime/debug"

// Version is overridden at build time with -ldflags "-X main.version=..." when
// desired. At runtime the Go module version is used as a fallback.
var Version = "0.1.0"

func init() {
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			Version = v
		}
	}
}

// String returns the effective version string.
func String() string { return Version }
