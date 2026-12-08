package media

import (
	"regexp"
	"strconv"
)

// loudnessRe matches the integrated loudness line of FFmpeg's ebur128
// summary on stderr, e.g. "    I:         -14.2 LUFS".
var loudnessRe = regexp.MustCompile(`I:\s*(-?\d+(?:\.\d+)?)\s*LUFS`)

// ParseLoudnessLUFS extracts the integrated loudness (LUFS) from FFmpeg
// ebur128 output. Returns nil when no summary line is present.
func ParseLoudnessLUFS(stderr string) *float64 {
	m := loudnessRe.FindStringSubmatch(stderr)
	if m == nil {
		return nil
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return nil
	}
	return &v
}
