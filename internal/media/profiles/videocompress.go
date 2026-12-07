package profiles

import (
	"fmt"
	"strconv"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
)

type videoCompressOptions struct {
	Codec        string `json:"codec"`
	CRF          *int   `json:"crf"`
	Preset       string `json:"preset"`
	Resolution   string `json:"resolution"`
	Audio        string `json:"audio"`
	AudioBitrate string `json:"audio_bitrate"`
	Format       string `json:"format"`
}

// VideoCompress produces a playable, web-friendly MP4.
type VideoCompress struct{}

func (VideoCompress) Name() string        { return "video.compress" }
func (VideoCompress) RequiresVideo() bool { return true }
func (VideoCompress) RequiresAudio() bool { return false }

var videoPresets = []string{
	"ultrafast", "superfast", "veryfast", "faster", "fast",
	"medium", "slow", "slower",
}
var audioBitrates = []string{"64k", "96k", "128k", "192k", "256k"}
var resolutionHeights = map[string]int{
	"1080p": 1080, "720p": 720, "480p": 480, "360p": 360,
}

func (VideoCompress) Validate(raw []byte, probe *domain.ProbeResult, cfg *config.Config) (domain.ValidatedOptions, error) {
	opts := &videoCompressOptions{
		Codec: "h264", Preset: "medium", Resolution: "source",
		Audio: "keep", AudioBitrate: "128k", Format: "mp4",
	}
	if derr := domain.DecodeOptions(raw, opts); derr != nil {
		return domain.ValidatedOptions{}, derr
	}

	details := map[string]string{}
	if !oneOf(opts.Codec, "h264", "h265") {
		details["codec"] = enumDetail("codec", opts.Codec, "h264", "h265")
	}
	if !oneOf(opts.Preset, videoPresets...) {
		details["preset"] = enumDetail("preset", opts.Preset, videoPresets...)
	}
	if !oneOf(opts.Resolution, "source", "1080p", "720p", "480p", "360p") {
		details["resolution"] = enumDetail("resolution", opts.Resolution,
			"source", "1080p", "720p", "480p", "360p")
	}
	if !oneOf(opts.Audio, "keep", "drop") {
		details["audio"] = enumDetail("audio", opts.Audio, "keep", "drop")
	}
	if !oneOf(opts.AudioBitrate, audioBitrates...) {
		details["audio_bitrate"] = enumDetail("audio_bitrate", opts.AudioBitrate, audioBitrates...)
	}
	if opts.Format != "mp4" {
		details["format"] = "must be mp4"
	}
	if opts.CRF == nil {
		defaultCRF := 23
		if opts.Codec == "h265" {
			defaultCRF = 28
		}
		opts.CRF = &defaultCRF
	}
	if *opts.CRF < 18 || *opts.CRF > 32 {
		details["crf"] = "must be between 18 and 32"
	}
	if probe == nil || !probe.HasVideo() {
		details["file"] = "requires a video stream"
	} else {
		if probe.DurationSeconds > cfg.MaxVideoDurationSeconds {
			details["file"] = "video duration exceeds the configured maximum"
		}
		if probe.Video.Width > cfg.MaxVideoWidth || probe.Video.Height > cfg.MaxVideoHeight {
			details["file"] = "video dimensions exceed the configured maximum"
		}
	}
	if len(details) > 0 {
		return domain.ValidatedOptions{}, domain.NewOptionsError(details)
	}

	scale := ""
	if height, ok := resolutionHeights[opts.Resolution]; ok && probe.Video.Height > height {
		scale = fmt.Sprintf("scale=-2:%d", height) // never upscale
	}
	derived := map[string]any{
		"scale":         scale,
		"audio_enabled": opts.Audio == "keep" && probe.HasAudio(),
	}
	return domain.ValidatedOptions{
		Data: opts, RawJSON: domain.CanonicalJSON(opts), Derived: derived,
	}, nil
}

func (VideoCompress) Args(inputPath, outputPath string, opts domain.ValidatedOptions) ([]string, error) {
	o, ok := opts.Data.(*videoCompressOptions)
	if !ok {
		return nil, fmt.Errorf("invalid validated options for %s", VideoCompress{}.Name())
	}
	args := media.SafePrefix(inputPath)
	args = append(args, "-map", "0:v:0")

	audioEnabled, _ := opts.Get("audio_enabled")
	if enabled, _ := audioEnabled.(bool); enabled {
		args = append(args, "-map", "0:a:0?")
	}

	if o.Codec == "h265" {
		args = append(args, "-c:v", "libx265", "-preset", o.Preset,
			"-crf", strconv.Itoa(*o.CRF), "-tag:v", "hvc1", "-pix_fmt", "yuv420p")
	} else {
		args = append(args, "-c:v", "libx264", "-preset", o.Preset,
			"-crf", strconv.Itoa(*o.CRF), "-pix_fmt", "yuv420p")
	}
	if scale, ok := opts.Get("scale"); ok {
		if s, _ := scale.(string); s != "" {
			args = append(args, "-vf", s)
		}
	}
	if enabled, _ := audioEnabled.(bool); enabled {
		args = append(args, "-c:a", "aac", "-b:a", o.AudioBitrate, "-ac", "2")
	} else {
		args = append(args, "-an")
	}
	args = append(args, "-movflags", "+faststart")
	args = append(args, media.StripMetadataAndQueue()...)
	args = append(args, media.ProgressFlags()...)
	return append(args, outputPath), nil
}

func (VideoCompress) OutputExtension(domain.ValidatedOptions) string { return ".mp4" }
func (VideoCompress) OutputMIME(domain.ValidatedOptions) string      { return "video/mp4" }
func (VideoCompress) OutputMode(domain.ValidatedOptions) domain.OutputMode {
	return domain.OutputSingle
}
func (VideoCompress) Timeout(t domain.JobTimeouts) time.Duration { return t.Video }
