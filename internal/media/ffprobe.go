package media

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

type ffprobeFormat struct {
	FormatName string `json:"format_name"`
	Duration   string `json:"duration"`
	Size       string `json:"size"`
	BitRate    string `json:"bit_rate"`
}

type ffprobeStream struct {
	CodecType    string `json:"codec_type"`
	CodecName    string `json:"codec_name"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	AvgFrameRate string `json:"avg_frame_rate"`
	RFrameRate   string `json:"r_frame_rate"`
	PixFmt       string `json:"pix_fmt"`
	SampleRate   string `json:"sample_rate"`
	Channels     int    `json:"channels"`
	BitRate      string `json:"bit_rate"`
}

type ffprobeOutput struct {
	Format  ffprobeFormat   `json:"format"`
	Streams []ffprobeStream `json:"streams"`
}

// Probe runs ffprobe against path and returns normalised metadata. It is always
// called with a timeout so a malformed file cannot hang the service.
func Probe(ctx context.Context, binary, path string, timeout time.Duration) (*domain.ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	out, err := exec.CommandContext(ctx, binary,
		"-v", "error",
		"-protocol_whitelist", "file",
		"-show_entries", "format=format_name,duration,size,bit_rate:"+
			"stream=index,codec_type,codec_name,width,height,avg_frame_rate,r_frame_rate,pix_fmt,sample_rate,channels,bit_rate",
		"-of", "json", path,
	).Output()
	if err != nil {
		return nil, fmt.Errorf("ffprobe: %w", err)
	}

	var raw ffprobeOutput
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("parse ffprobe output: %w", err)
	}

	result := &domain.ProbeResult{
		Format:          raw.Format.FormatName,
		DurationSeconds: parseFloat(raw.Format.Duration),
		SizeBytes:       parseInt64(raw.Format.Size),
		BitRate:         parseInt64(raw.Format.BitRate),
	}
	if idx := strings.Index(result.Format, ","); idx > 0 {
		result.Container = result.Format[:idx]
	} else {
		result.Container = result.Format
	}

	for _, s := range raw.Streams {
		switch s.CodecType {
		case "video":
			result.Streams.Video++
			if result.Video == nil {
				result.Video = &domain.VideoStream{
					Codec:  s.CodecName,
					Width:  s.Width,
					Height: s.Height,
					FPS:    parseRate(s.AvgFrameRate, s.RFrameRate),
					PixFmt: s.PixFmt,
				}
			}
		case "audio":
			result.Streams.Audio++
			if result.Audio == nil {
				result.Audio = &domain.AudioStream{
					Codec:      s.CodecName,
					SampleRate: parseInt(s.SampleRate),
					Channels:   s.Channels,
					BitRate:    parseInt64(s.BitRate),
				}
			}
		case "subtitle":
			result.Streams.Subtitle++
		}
	}
	return result, nil
}

func parseRate(avg, r string) float64 {
	for _, candidate := range []string{avg, r} {
		if candidate == "" || candidate == "0/0" || candidate == "N/A" {
			continue
		}
		parts := strings.Split(candidate, "/")
		if len(parts) != 2 {
			continue
		}
		num, err1 := strconv.ParseFloat(parts[0], 64)
		den, err2 := strconv.ParseFloat(parts[1], 64)
		if err1 == nil && err2 == nil && den > 0 {
			return num / den
		}
	}
	return 0
}

func parseFloat(s string) float64 {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func parseInt(s string) int {
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return v
}

func parseInt64(s string) int64 {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0
	}
	return v
}
