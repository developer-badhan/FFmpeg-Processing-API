package domain

import (
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
)

// OutputMode describes how a profile's result is delivered to the client.
type OutputMode string

const (
	OutputSingle OutputMode = "single"
	OutputZip    OutputMode = "multiple_zip"
)

// JobTimeouts holds per-profile timeouts derived from configuration.
type JobTimeouts struct {
	Video     time.Duration
	Audio     time.Duration
	Thumbnail time.Duration
}

// ValidatedOptions is the canonical, typed result of option validation. Raw
// client strings never reach FFmpeg argv; only values held here do.
type ValidatedOptions struct {
	Data    any
	RawJSON string
	Derived map[string]any
}

// Get returns a derived value set by the profile during validation.
func (v ValidatedOptions) Get(key string) (any, bool) {
	if v.Derived == nil {
		return nil, false
	}
	val, ok := v.Derived[key]
	return val, ok
}

// Profile is a named, fixed processing pipeline. Clients choose a profile and
// a small typed option set; they can never supply arbitrary FFmpeg flags.
type Profile interface {
	Name() string
	RequiresVideo() bool
	RequiresAudio() bool
	Validate(raw []byte, probe *ProbeResult, cfg *config.Config) (ValidatedOptions, error)
	Args(inputPath, outputPath string, opts ValidatedOptions) ([]string, error)
	OutputExtension(opts ValidatedOptions) string
	OutputMIME(opts ValidatedOptions) string
	OutputMode(opts ValidatedOptions) OutputMode
	Timeout(t JobTimeouts) time.Duration
}

// MultiStepProfile is implemented by profiles that run several FFmpeg commands
// (for example one per thumbnail timestamp). The worker uses Steps to drive
// progress and ArgsAt to build each invocation.
type MultiStepProfile interface {
	Profile
	Steps(opts ValidatedOptions) int
	ArgsAt(inputPath, outputPath string, index int, opts ValidatedOptions) ([]string, error)
}
