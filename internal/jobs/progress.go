// Package jobs implements the SQLite-backed queue, worker pool and progress
// tracking. Package jobs also contains the FFmpeg progress parser.
package jobs

import (
	"math"
	"strconv"
	"strings"
)

// ParseProgressLine extracts timing information from one FFmpeg -progress
// line. Some builds report microseconds under the misleading out_time_ms key.
func ParseProgressLine(line string) (outTimeUS int64, end bool, ok bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return 0, false, false
	}
	key, value, found := strings.Cut(line, "=")
	if !found {
		return 0, false, false
	}
	key = strings.TrimSpace(key)
	value = strings.TrimSpace(value)

	switch key {
	case "out_time_us", "out_time_ms":
		if value == "N/A" || value == "" {
			return 0, false, false
		}
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 0 {
			return 0, false, false
		}
		return n, false, true
	case "progress":
		return 0, value == "end", true
	default:
		return 0, false, false
	}
}

// Percent converts a microsecond timestamp into a clamped 0..99 percentage.
func Percent(outTimeUS int64, durationSeconds float64) int {
	if durationSeconds <= 0 || outTimeUS <= 0 {
		return 0
	}
	seconds := float64(outTimeUS) / 1e6
	pct := int(math.Floor(seconds / durationSeconds * 100))
	if pct < 0 {
		return 0
	}
	if pct > 99 {
		return 99
	}
	return pct
}
