// Package media wraps FFmpeg and FFprobe invocations. All calls use argv
// slices via exec.CommandContext — no shell is ever involved.
package media

import (
	"context"
	"fmt"
	"os/exec"
	"time"
)

// CheckBinary verifies that a binary exists and runs -version successfully.
func CheckBinary(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "-version").CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s -version: %w: %s", path, err, string(out))
	}
	return nil
}

// EncoderAvailable reports whether FFmpeg lists the named encoder.
func EncoderAvailable(ctx context.Context, ffmpegBinary, encoder string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffmpegBinary, "-hide_banner", "-encoders").Output()
	if err != nil {
		return false, err
	}
	return contains(string(out), encoder), nil
}

func contains(haystack, needle string) bool {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return true
		}
	}
	return false
}
