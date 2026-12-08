package profiles

import (
	"encoding/json"
	"sort"

	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

// Registry is the complete list of profiles clients may choose from. There is
// deliberately no arbitrary-command profile.
var Registry = map[string]domain.Profile{
	VideoCompress{}.Name(): VideoCompress{},
	AudioConvert{}.Name():  AudioConvert{},
	Thumbnail{}.Name():     Thumbnail{},
	VideoTrim{}.Name():     VideoTrim{},
	AudioHLS{}.Name():      AudioHLS{},
}

// Get returns a profile by its stable name.
func Get(name string) (domain.Profile, bool) {
	p, ok := Registry[name]
	return p, ok
}

// Names returns the sorted list of registered profile names.
func Names() []string {
	names := make([]string, 0, len(Registry))
	for name := range Registry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// RequiredEncoders reports the FFmpeg encoders a profile invocation needs.
// It is used by doctor/startup checks to return encoder_unavailable errors.
func RequiredEncoders(profile, optionsJSON string) []string {
	var opts map[string]any
	_ = json.Unmarshal([]byte(optionsJSON), &opts)
	str := func(key string) string {
		if v, ok := opts[key].(string); ok {
			return v
		}
		return ""
	}

	switch profile {
	case "video.compress":
		if str("codec") == "h265" {
			return []string{"libx265"}
		}
		return []string{"libx264", "aac"}
	case "audio.convert":
		switch str("format") {
		case "", "mp3":
			return []string{"libmp3lame"}
		case "m4a":
			return []string{"aac"}
		case "wav":
			return []string{"pcm_s16le"}
		case "flac":
			return []string{"flac"}
		case "ogg":
			return []string{"libvorbis"}
		}
	case "thumbnail":
		if str("format") == "webp" {
			return []string{"libwebp"}
		}
		return []string{"mjpeg"}
	case "audio.hls":
		return []string{"aac"}
	case "video.trim":
		if str("mode") == "copy" {
			return nil
		}
		return []string{"libx264", "aac"}
	}
	return nil
}
