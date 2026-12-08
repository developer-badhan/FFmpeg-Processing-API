package domain

import (
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
)

// OutputMode describes how a profile's result is delivered to the client.
type OutputMode string

const (
	OutputSingle    OutputMode = "single"
	OutputZip       OutputMode = "multiple_zip"
	OutputDirectory OutputMode = "directory"
)

// JobTimeouts holds per-profile timeouts derived from configuration.
type JobTimeouts struct {
	Video     time.Duration
	Audio     time.Duration
	Thumbnail time.Duration
	HLS       time.Duration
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

// DirectoryProfile is implemented by profiles that publish a whole directory
// tree (for example the audio.hls master playlist, per-quality playlists and
// segment files). The worker runs one FFmpeg invocation per quality, then
// optional waveform/loudness auxiliary passes, generates the master playlist,
// validates the tree, and publishes every file as an individual output.
type DirectoryProfile interface {
	Profile
	Qualities(opts ValidatedOptions) []string
	IncludeWaveform(opts ValidatedOptions) bool
	IncludeLoudness(opts ValidatedOptions) bool
	// ArgsAt builds the argv for one quality rendition. playlistPath is the
	// .m3u8 destination and segmentPattern the segment_%03d.ts pattern.
	ArgsAt(inputPath, playlistPath, segmentPattern, quality string, opts ValidatedOptions) ([]string, error)
	WaveformArgs(inputPath, rawPath string, opts ValidatedOptions) ([]string, error)
	LoudnessArgs(inputPath string, opts ValidatedOptions) ([]string, error)
	MasterPlaylist(opts ValidatedOptions) string
}
