package media

import (
	"fmt"
	"math"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

// ValidationError is a media-level failure carrying a client-safe error code.
type ValidationError struct {
	Code    string
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// Validate checks that a probed file is usable and within configured limits.
func Validate(p *domain.ProbeResult, cfg *config.Config) *ValidationError {
	if p == nil || math.IsNaN(p.DurationSeconds) || math.IsInf(p.DurationSeconds, 0) || p.DurationSeconds <= 0 {
		return &ValidationError{"invalid_media", "Media has no readable duration"}
	}
	if !p.HasVideo() && !p.HasAudio() {
		return &ValidationError{"invalid_media", "Media has no usable audio or video stream"}
	}
	if p.Video != nil {
		if p.Video.Width > cfg.MaxVideoWidth || p.Video.Height > cfg.MaxVideoHeight {
			return &ValidationError{"invalid_media", "Video dimensions exceed the configured maximum"}
		}
		if p.DurationSeconds > cfg.MaxVideoDurationSeconds {
			return &ValidationError{"invalid_media", "Video duration exceeds the configured maximum"}
		}
	}
	if p.Audio != nil && p.Video == nil && p.DurationSeconds > cfg.MaxAudioDurationSeconds {
		return &ValidationError{"invalid_media", "Audio duration exceeds the configured maximum"}
	}
	return nil
}

// RequireVideo returns a validation error when the file has no video stream.
func RequireVideo(p *domain.ProbeResult) *ValidationError {
	if !p.HasVideo() {
		return &ValidationError{"invalid_media", "This profile requires a video stream"}
	}
	return nil
}

// RequireAudio returns a validation error when the file has no audio stream.
func RequireAudio(p *domain.ProbeResult) *ValidationError {
	if !p.HasAudio() {
		return &ValidationError{"invalid_media", "This profile requires an audio stream"}
	}
	return nil
}

// Unsupported returns a 415-style error for an unacceptable container/codec.
func Unsupported(format string) *ValidationError {
	return &ValidationError{"unsupported_media", fmt.Sprintf("Unsupported container: %s", format)}
}
