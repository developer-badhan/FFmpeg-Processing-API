package profiles

import (
	"fmt"
	"strconv"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
)

type videoTrimOptions struct {
	Start    float64  `json:"start"`
	Duration *float64 `json:"duration"`
	Mode     string   `json:"mode"`
	Format   string   `json:"format"`
}

// VideoTrim cuts a clip from an existing video, either re-encoding or copying.
type VideoTrim struct{}

func (VideoTrim) Name() string        { return "video.trim" }
func (VideoTrim) RequiresVideo() bool { return false }
func (VideoTrim) RequiresAudio() bool { return false }

func (VideoTrim) Validate(raw []byte, probe *domain.ProbeResult, cfg *config.Config) (domain.ValidatedOptions, error) {
	opts := &videoTrimOptions{Mode: "reencode", Format: "mp4"}
	if derr := domain.DecodeOptions(raw, opts); derr != nil {
		return domain.ValidatedOptions{}, derr
	}

	details := map[string]string{}
	if opts.Duration == nil {
		details["duration"] = "is required"
	} else {
		if *opts.Duration < 0.1 || *opts.Duration > 3600 {
			details["duration"] = "must be between 0.1 and 3600 seconds"
		}
		if *opts.Duration > cfg.MaxVideoDurationSeconds {
			details["duration"] = "exceeds the configured maximum"
		}
	}
	if opts.Start < 0 {
		details["start"] = "must be >= 0"
	}
	if probe == nil || (!probe.HasVideo() && !probe.HasAudio()) {
		details["file"] = "requires at least one stream"
	} else {
		if opts.Start >= probe.DurationSeconds {
			details["start"] = "must be less than the source duration"
		}
		if opts.Duration != nil && opts.Start+*opts.Duration > probe.DurationSeconds+0.5 {
			details["duration"] = "start + duration exceeds the source duration"
		}
	}
	if !oneOf(opts.Mode, "reencode", "copy") {
		details["mode"] = enumDetail("mode", opts.Mode, "reencode", "copy")
	}
	if opts.Format != "mp4" {
		details["format"] = "must be mp4"
	}
	if len(details) > 0 {
		return domain.ValidatedOptions{}, domain.NewOptionsError(details)
	}

	derived := map[string]any{"video_enabled": probe.HasVideo(), "audio_enabled": probe.HasAudio()}
	return domain.ValidatedOptions{
		Data: opts, RawJSON: domain.CanonicalJSON(opts), Derived: derived,
	}, nil
}

func (VideoTrim) Args(inputPath, outputPath string, opts domain.ValidatedOptions) ([]string, error) {
	o, ok := opts.Data.(*videoTrimOptions)
	if !ok || o.Duration == nil {
		return nil, fmt.Errorf("invalid validated options for %s", VideoTrim{}.Name())
	}
	args := []string{
		"-nostdin", "-hide_banner", "-y",
		"-protocol_whitelist", "file",
		"-ss", strconv.FormatFloat(o.Start, 'f', -1, 64),
		"-i", inputPath,
		"-t", strconv.FormatFloat(*o.Duration, 'f', -1, 64),
	}

	videoEnabled, _ := opts.Get("video_enabled")
	if enabled, _ := videoEnabled.(bool); enabled {
		args = append(args, "-map", "0:v:0")
	}
	audioEnabled, _ := opts.Get("audio_enabled")
	if enabled, _ := audioEnabled.(bool); enabled {
		args = append(args, "-map", "0:a:0?")
	}

	if o.Mode == "copy" {
		args = append(args, "-c", "copy", "-avoid_negative_ts", "make_zero",
			"-movflags", "+faststart", "-map_metadata", "-1")
	} else {
		if enabled, _ := videoEnabled.(bool); enabled {
			args = append(args, "-c:v", "libx264", "-preset", "medium",
				"-crf", "23", "-pix_fmt", "yuv420p")
		}
		if enabled, _ := audioEnabled.(bool); enabled {
			args = append(args, "-c:a", "aac", "-b:a", "128k", "-ac", "2")
		} else {
			args = append(args, "-an")
		}
		args = append(args, "-movflags", "+faststart")
		args = append(args, media.StripMetadataAndQueue()...)
	}
	args = append(args, media.ProgressFlags()...)
	return append(args, outputPath), nil
}

func (VideoTrim) OutputExtension(domain.ValidatedOptions) string { return ".mp4" }
func (VideoTrim) OutputMIME(domain.ValidatedOptions) string      { return "video/mp4" }
func (VideoTrim) OutputMode(domain.ValidatedOptions) domain.OutputMode {
	return domain.OutputSingle
}
func (VideoTrim) Timeout(t domain.JobTimeouts) time.Duration { return t.Video }
