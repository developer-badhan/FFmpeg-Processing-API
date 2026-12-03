// Package domain contains types shared by the API, media and job layers.
package domain

// ProbeResult is the normalised metadata returned by ffprobe.
type ProbeResult struct {
	Format          string  `json:"format"`
	Container       string  `json:"container"`
	DurationSeconds float64 `json:"duration_seconds"`
	SizeBytes       int64   `json:"size_bytes"`
	BitRate         int64   `json:"bit_rate"`

	Video *VideoStream `json:"video,omitempty"`
	Audio *AudioStream `json:"audio,omitempty"`

	Streams StreamCounts `json:"streams"`
}

// StreamCounts records how many streams of each type the file contains.
type StreamCounts struct {
	Video    int `json:"video"`
	Audio    int `json:"audio"`
	Subtitle int `json:"subtitle"`
}

// VideoStream describes the first video stream of a file.
type VideoStream struct {
	Codec  string  `json:"codec"`
	Width  int     `json:"width"`
	Height int     `json:"height"`
	FPS    float64 `json:"fps"`
	PixFmt string  `json:"pix_fmt"`
}

// AudioStream describes the first audio stream of a file.
type AudioStream struct {
	Codec      string `json:"codec"`
	SampleRate int    `json:"sample_rate"`
	Channels   int    `json:"channels"`
	BitRate    int64  `json:"bit_rate"`
}

// HasVideo reports whether the file contains a usable video stream.
func (p *ProbeResult) HasVideo() bool { return p != nil && p.Video != nil }

// HasAudio reports whether the file contains a usable audio stream.
func (p *ProbeResult) HasAudio() bool { return p != nil && p.Audio != nil }

// DurationMillis returns the duration rounded to milliseconds.
func (p *ProbeResult) DurationMillis() int64 {
	if p == nil {
		return 0
	}
	return int64(p.DurationSeconds * 1000)
}
