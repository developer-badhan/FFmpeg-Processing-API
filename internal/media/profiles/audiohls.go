package profiles

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
)

type audioHLSOptions struct {
	Qualities       []string `json:"qualities"`
	SegmentSeconds  *int     `json:"segment_seconds"`
	IncludeWaveform *bool    `json:"include_waveform"`
	IncludeLoudness *bool    `json:"include_loudness"`
}

// AudioHLS transcodes audio into an adaptive HLS tree: a master playlist,
// one playlist + segment_%03d.ts set per quality, and optionally
// waveform.json and a loudness (LUFS) measurement. It mirrors the Musix
// streaming pipeline (64k/128k/256k AAC, 6s segments, 44.1kHz stereo).
type AudioHLS struct{}

func (AudioHLS) Name() string        { return "audio.hls" }
func (AudioHLS) RequiresVideo() bool { return false }
func (AudioHLS) RequiresAudio() bool { return true }

// DefaultHLSQualities is the Musix ladder (low/normal/high) used when the
// caller does not specify qualities.
var DefaultHLSQualities = []string{"64k", "128k", "256k"}

// hlsBandwidths maps an allowed quality token to its master-playlist
// BANDWIDTH value (bits per second).
var hlsBandwidths = map[string]int{
	"32k": 32000, "64k": 64000, "96k": 96000, "128k": 128000,
	"192k": 192000, "256k": 256000, "320k": 320000,
}

var hlsAllowedQualities = []string{"32k", "64k", "96k", "128k", "192k", "256k", "320k"}

// BandwidthFor returns the BANDWIDTH value for a quality token such as
// "128k", or 0 when the token is not allowed.
func BandwidthFor(quality string) int {
	return hlsBandwidths[strings.ToLower(strings.TrimSpace(quality))]
}

func (AudioHLS) Validate(raw []byte, probe *domain.ProbeResult, cfg *config.Config) (domain.ValidatedOptions, error) {
	opts := &audioHLSOptions{}
	if derr := domain.DecodeOptions(raw, opts); derr != nil {
		return domain.ValidatedOptions{}, derr
	}

	details := map[string]string{}

	// Qualities: default to the Musix ladder, then normalise.
	qualities := opts.Qualities
	if len(qualities) == 0 {
		qualities = append([]string(nil), DefaultHLSQualities...)
	}
	if len(qualities) > 4 {
		details["qualities"] = "at most 4 qualities are allowed"
	}
	seen := map[string]bool{}
	normalised := make([]string, 0, len(qualities))
	for i, q := range qualities {
		q = strings.ToLower(strings.TrimSpace(q))
		if _, ok := hlsBandwidths[q]; !ok {
			details[fmt.Sprintf("qualities[%d]", i)] = enumDetail("quality", q, hlsAllowedQualities...)
			continue
		}
		if seen[q] {
			details[fmt.Sprintf("qualities[%d]", i)] = "duplicate quality"
			continue
		}
		seen[q] = true
		normalised = append(normalised, q)
	}
	sort.Slice(normalised, func(a, b int) bool {
		return hlsBandwidths[normalised[a]] < hlsBandwidths[normalised[b]]
	})

	segmentSeconds := 6
	if cfg != nil && cfg.HLSSegmentSeconds >= 2 && cfg.HLSSegmentSeconds <= 10 {
		segmentSeconds = cfg.HLSSegmentSeconds
	}
	if opts.SegmentSeconds != nil {
		segmentSeconds = *opts.SegmentSeconds
	}
	if segmentSeconds < 2 || segmentSeconds > 10 {
		details["segment_seconds"] = "must be between 2 and 10"
	}

	includeWaveform := true
	if opts.IncludeWaveform != nil {
		includeWaveform = *opts.IncludeWaveform
	}
	includeLoudness := false
	if opts.IncludeLoudness != nil {
		includeLoudness = *opts.IncludeLoudness
	}

	if probe == nil || !probe.HasAudio() {
		details["file"] = "requires an audio stream"
	} else if cfg != nil && probe.DurationSeconds > cfg.MaxAudioDurationSeconds {
		details["file"] = "audio duration exceeds the configured maximum"
	}
	if len(details) > 0 {
		return domain.ValidatedOptions{}, domain.NewOptionsError(details)
	}

	derived := map[string]any{
		"qualities":        normalised,
		"segment_seconds":  segmentSeconds,
		"include_waveform": includeWaveform,
		"include_loudness": includeLoudness,
	}
	return domain.ValidatedOptions{
		Data: opts, RawJSON: domain.CanonicalJSON(opts), Derived: derived,
	}, nil
}

func (AudioHLS) Qualities(opts domain.ValidatedOptions) []string {
	if v, ok := opts.Get("qualities"); ok {
		if qs, ok := v.([]string); ok {
			return qs
		}
	}
	return append([]string(nil), DefaultHLSQualities...)
}

func (AudioHLS) IncludeWaveform(opts domain.ValidatedOptions) bool {
	if v, ok := opts.Get("include_waveform"); ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return true
}

func (AudioHLS) IncludeLoudness(opts domain.ValidatedOptions) bool {
	if v, ok := opts.Get("include_loudness"); ok {
		if b, ok := v.(bool); ok {
			return b
		}
	}
	return false
}

func (p AudioHLS) segmentSeconds(opts domain.ValidatedOptions) int {
	if v, ok := opts.Get("segment_seconds"); ok {
		if n, ok := v.(int); ok && n >= 2 && n <= 10 {
			return n
		}
	}
	return 6
}

// Args builds the argv for the first quality rendition (single-step
// compatibility); the worker uses ArgsAt via DirectoryProfile.
func (p AudioHLS) Args(inputPath, outputPath string, opts domain.ValidatedOptions) ([]string, error) {
	qs := p.Qualities(opts)
	if len(qs) == 0 {
		return nil, fmt.Errorf("no qualities configured for %s", p.Name())
	}
	pattern := filepath.Join(filepath.Dir(outputPath), "segment_%03d.ts")
	return p.ArgsAt(inputPath, outputPath, pattern, qs[0], opts)
}

func (p AudioHLS) ArgsAt(inputPath, playlistPath, segmentPattern, quality string, opts domain.ValidatedOptions) ([]string, error) {
	args := media.SafePrefix(inputPath)
	args = append(args,
		"-map", "0:a:0", "-vn",
		"-c:a", "aac", "-b:a", quality,
		"-ac", "2", "-ar", "44100",
		"-f", "hls",
		"-hls_time", strconv.Itoa(p.segmentSeconds(opts)),
		"-hls_playlist_type", "vod",
		"-hls_segment_filename", segmentPattern,
	)
	args = append(args, media.StripMetadataAndQueue()...)
	args = append(args, media.ProgressFlags()...)
	return append(args, playlistPath), nil
}

// WaveformArgs builds the raw-float decode used for waveform peaks.
func (AudioHLS) WaveformArgs(inputPath, rawPath string, opts domain.ValidatedOptions) ([]string, error) {
	args := media.SafePrefix(inputPath)
	args = append(args, "-vn", "-ac", "1", "-ar", "800", "-f", "f32le")
	return append(args, rawPath), nil
}

// LoudnessArgs builds the ebur128 integrated-loudness measurement pass.
func (AudioHLS) LoudnessArgs(inputPath string, opts domain.ValidatedOptions) ([]string, error) {
	args := media.SafePrefix(inputPath)
	args = append(args, "-filter_complex", "ebur128=peak=true", "-f", "null", "-")
	return args, nil
}

// MasterPlaylist renders the adaptive master playlist (ascending bandwidth),
// byte-compatible with Musix's master.m3u8 format.
func (p AudioHLS) MasterPlaylist(opts domain.ValidatedOptions) string {
	var b strings.Builder
	b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n")
	for _, q := range p.Qualities(opts) {
		fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d,CODECS=\"mp4a.40.2\"\n", BandwidthFor(q))
		fmt.Fprintf(&b, "%s/playlist.m3u8\n", q)
	}
	return b.String()
}

func (AudioHLS) OutputExtension(opts domain.ValidatedOptions) string { return ".m3u8" }
func (AudioHLS) OutputMIME(opts domain.ValidatedOptions) string {
	return "application/vnd.apple.mpegurl"
}
func (AudioHLS) OutputMode(domain.ValidatedOptions) domain.OutputMode {
	return domain.OutputDirectory
}
func (AudioHLS) Timeout(t domain.JobTimeouts) time.Duration {
	if t.HLS > 0 {
		return t.HLS
	}
	return t.Audio
}
