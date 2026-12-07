package profiles

import (
	"fmt"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
)

type audioConvertOptions struct {
	Format     string  `json:"format"`
	Bitrate    *string `json:"bitrate"`
	SampleRate string  `json:"sample_rate"`
	Channels   string  `json:"channels"`
}

// AudioConvert transcodes audio into one of five fixed formats.
type AudioConvert struct{}

func (AudioConvert) Name() string        { return "audio.convert" }
func (AudioConvert) RequiresVideo() bool { return false }
func (AudioConvert) RequiresAudio() bool { return true }

var audioFormats = []string{"mp3", "m4a", "wav", "flac", "ogg"}
var audioBitrates2 = []string{"64k", "96k", "128k", "192k", "256k", "320k"}

var audioOutputInfo = map[string]struct{ ext, mime string }{
	"mp3":  {".mp3", "audio/mpeg"},
	"m4a":  {".m4a", "audio/mp4"},
	"wav":  {".wav", "audio/wav"},
	"flac": {".flac", "audio/flac"},
	"ogg":  {".ogg", "audio/ogg"},
}

func (AudioConvert) Validate(raw []byte, probe *domain.ProbeResult, cfg *config.Config) (domain.ValidatedOptions, error) {
	opts := &audioConvertOptions{Format: "mp3", SampleRate: "source", Channels: "source"}
	if derr := domain.DecodeOptions(raw, opts); derr != nil {
		return domain.ValidatedOptions{}, derr
	}
	explicitBitrate := opts.Bitrate != nil

	details := map[string]string{}
	if !oneOf(opts.Format, audioFormats...) {
		details["format"] = enumDetail("format", opts.Format, audioFormats...)
	}
	if !oneOf(opts.SampleRate, "source", "44100", "48000") {
		details["sample_rate"] = enumDetail("sample_rate", opts.SampleRate, "source", "44100", "48000")
	}
	if !oneOf(opts.Channels, "source", "1", "2") {
		details["channels"] = enumDetail("channels", opts.Channels, "source", "1", "2")
	}
	if opts.Bitrate == nil {
		bitrate := "192k"
		opts.Bitrate = &bitrate
	}
	if !oneOf(*opts.Bitrate, audioBitrates2...) {
		details["bitrate"] = enumDetail("bitrate", *opts.Bitrate, audioBitrates2...)
	}
	if explicitBitrate && (opts.Format == "wav" || opts.Format == "flac") {
		details["bitrate"] = "bitrate is not supported for wav or flac"
	}
	if probe == nil || !probe.HasAudio() {
		details["file"] = "requires an audio stream"
	} else if probe.DurationSeconds > cfg.MaxAudioDurationSeconds {
		details["file"] = "audio duration exceeds the configured maximum"
	}
	if len(details) > 0 {
		return domain.ValidatedOptions{}, domain.NewOptionsError(details)
	}

	info := audioOutputInfo[opts.Format]
	derived := map[string]any{"extension": info.ext, "mime": info.mime}
	return domain.ValidatedOptions{
		Data: opts, RawJSON: domain.CanonicalJSON(opts), Derived: derived,
	}, nil
}

func (AudioConvert) Args(inputPath, outputPath string, opts domain.ValidatedOptions) ([]string, error) {
	o, ok := opts.Data.(*audioConvertOptions)
	if !ok {
		return nil, fmt.Errorf("invalid validated options for %s", AudioConvert{}.Name())
	}
	args := media.SafePrefix(inputPath)
	args = append(args, "-map", "0:a:0", "-vn")

	switch o.Format {
	case "mp3":
		args = append(args, "-c:a", "libmp3lame", "-b:a", *o.Bitrate)
	case "m4a":
		args = append(args, "-c:a", "aac", "-b:a", *o.Bitrate, "-movflags", "+faststart", "-f", "mp4")
	case "wav":
		args = append(args, "-c:a", "pcm_s16le", "-f", "wav")
	case "flac":
		args = append(args, "-c:a", "flac", "-f", "flac")
	case "ogg":
		args = append(args, "-c:a", "libvorbis", "-b:a", *o.Bitrate, "-f", "ogg")
	}
	if o.SampleRate != "source" {
		args = append(args, "-ar", o.SampleRate)
	}
	if o.Channels != "source" {
		args = append(args, "-ac", o.Channels)
	}
	args = append(args, "-map_metadata", "-1")
	args = append(args, media.ProgressFlags()...)
	return append(args, outputPath), nil
}

func (AudioConvert) OutputExtension(opts domain.ValidatedOptions) string {
	if v, ok := opts.Get("extension"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ".mp3"
}

func (AudioConvert) OutputMIME(opts domain.ValidatedOptions) string {
	if v, ok := opts.Get("mime"); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return "audio/mpeg"
}

func (AudioConvert) OutputMode(domain.ValidatedOptions) domain.OutputMode { return domain.OutputSingle }
func (AudioConvert) Timeout(t domain.JobTimeouts) time.Duration           { return t.Audio }
