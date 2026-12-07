package profiles

import (
	"fmt"
	"strconv"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

type thumbnailOptions struct {
	Timestamps []float64 `json:"timestamps"`
	Width      int       `json:"width"`
	Format     string    `json:"format"`
	Quality    int       `json:"quality"`
}

// Thumbnail extracts one to five frames from a video.
type Thumbnail struct{}

func (Thumbnail) Name() string        { return "thumbnail" }
func (Thumbnail) RequiresVideo() bool { return true }
func (Thumbnail) RequiresAudio() bool { return false }

var thumbnailWidths = []int{320, 640, 1280}
var thumbnailFormats = []string{"jpg", "png", "webp"}

var thumbnailInfo = map[string]struct{ ext, mime string }{
	"jpg":  {".jpg", "image/jpeg"},
	"png":  {".png", "image/png"},
	"webp": {".webp", "image/webp"},
}

func (Thumbnail) Validate(raw []byte, probe *domain.ProbeResult, cfg *config.Config) (domain.ValidatedOptions, error) {
	opts := &thumbnailOptions{Width: 640, Format: "jpg", Quality: 3}
	if derr := domain.DecodeOptions(raw, opts); derr != nil {
		return domain.ValidatedOptions{}, derr
	}

	details := map[string]string{}
	if len(opts.Timestamps) == 0 {
		if probe != nil && probe.DurationSeconds > 1 {
			opts.Timestamps = []float64{1}
		} else {
			opts.Timestamps = []float64{0}
		}
	}
	if len(opts.Timestamps) > 5 {
		details["timestamps"] = "at most 5 timestamps are allowed"
	}
	for i, ts := range opts.Timestamps {
		if ts < 0 || (probe != nil && ts >= probe.DurationSeconds) {
			details[fmt.Sprintf("timestamps[%d]", i)] = "must be >= 0 and less than the source duration"
		}
	}
	if !oneOf(strconv.Itoa(opts.Width), "320", "640", "1280") {
		details["width"] = enumDetail("width", strconv.Itoa(opts.Width), "320", "640", "1280")
	}
	if !oneOf(opts.Format, thumbnailFormats...) {
		details["format"] = enumDetail("format", opts.Format, thumbnailFormats...)
	}
	if opts.Format == "jpg" && (opts.Quality < 2 || opts.Quality > 31) {
		details["quality"] = "must be between 2 and 31"
	}
	if probe == nil || !probe.HasVideo() {
		details["file"] = "requires a video stream"
	} else if probe.DurationSeconds > cfg.MaxVideoDurationSeconds {
		details["file"] = "video duration exceeds the configured maximum"
	}
	if len(details) > 0 {
		return domain.ValidatedOptions{}, domain.NewOptionsError(details)
	}

	info := thumbnailInfo[opts.Format]
	mode := domain.OutputZip
	if len(opts.Timestamps) == 1 {
		mode = domain.OutputSingle
	}
	derived := map[string]any{
		"timestamps": opts.Timestamps,
		"extension":  info.ext,
		"mime":       info.mime,
		"mode":       mode,
	}
	return domain.ValidatedOptions{
		Data: opts, RawJSON: domain.CanonicalJSON(opts), Derived: derived,
	}, nil
}

// Steps returns the number of frames that will be extracted.
func (Thumbnail) Steps(opts domain.ValidatedOptions) int {
	v, _ := opts.Get("timestamps")
	ts, _ := v.([]float64)
	return len(ts)
}

func (Thumbnail) Args(inputPath, outputPath string, opts domain.ValidatedOptions) ([]string, error) {
	return Thumbnail{}.ArgsAt(inputPath, outputPath, 0, opts)
}

// ArgsAt builds the argv for one thumbnail timestamp.
func (Thumbnail) ArgsAt(inputPath, outputPath string, index int, opts domain.ValidatedOptions) ([]string, error) {
	o, ok := opts.Data.(*thumbnailOptions)
	if !ok {
		return nil, fmt.Errorf("invalid validated options for %s", Thumbnail{}.Name())
	}
	if index < 0 || index >= len(o.Timestamps) {
		return nil, fmt.Errorf("thumbnail index out of range")
	}
	args := []string{
		"-nostdin", "-hide_banner", "-y",
		"-protocol_whitelist", "file",
		"-ss", strconv.FormatFloat(o.Timestamps[index], 'f', -1, 64),
		"-i", inputPath,
		"-frames:v", "1",
		"-vf", fmt.Sprintf("scale=%d:-2", o.Width),
	}
	switch o.Format {
	case "jpg":
		args = append(args, "-q:v", strconv.Itoa(o.Quality))
	case "webp":
		args = append(args, "-c:v", "libwebp", "-quality", "80")
	}
	args = append(args, "-map_metadata", "-1")
	return append(args, outputPath), nil // png needs no extra codec flags
}

func (Thumbnail) OutputExtension(opts domain.ValidatedOptions) string {
	if v, ok := opts.Get("extension"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ".jpg"
}

func (Thumbnail) OutputMIME(opts domain.ValidatedOptions) string {
	if v, ok := opts.Get("mime"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return "image/jpeg"
}

func (Thumbnail) OutputMode(opts domain.ValidatedOptions) domain.OutputMode {
	if v, ok := opts.Get("mode"); ok {
		if m, ok := v.(domain.OutputMode); ok {
			return m
		}
	}
	return domain.OutputSingle
}
func (Thumbnail) Timeout(t domain.JobTimeouts) time.Duration { return t.Thumbnail }
