package profiles

import (
	"reflect"
	"testing"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

func testConfig() *config.Config {
	return &config.Config{
		MaxVideoDurationSeconds: 7200,
		MaxAudioDurationSeconds: 3600,
		MaxVideoWidth:           3840,
		MaxVideoHeight:          2160,
	}
}

func testProbe() *domain.ProbeResult {
	return &domain.ProbeResult{
		DurationSeconds: 120,
		Video:           &domain.VideoStream{Codec: "h264", Width: 1920, Height: 1080, FPS: 30},
		Audio:           &domain.AudioStream{Codec: "aac", SampleRate: 44100, Channels: 2},
		Streams:         domain.StreamCounts{Video: 1, Audio: 1},
	}
}

func validate(t *testing.T, p domain.Profile, raw string) domain.ValidatedOptions {
	t.Helper()
	opts, err := p.Validate([]byte(raw), testProbe(), testConfig())
	if err != nil {
		t.Fatalf("validate %s: %v", p.Name(), err)
	}
	return opts
}

func TestVideoCompressArgv(t *testing.T) {
	p := VideoCompress{}
	opts := validate(t, p, `{"codec":"h264","crf":23,"preset":"medium","resolution":"720p","audio":"keep"}`)
	got, err := p.Args("in.mp4", "out.mp4", opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-nostdin", "-hide_banner", "-y", "-protocol_whitelist", "file", "-i", "in.mp4",
		"-map", "0:v:0", "-map", "0:a:0?",
		"-c:v", "libx264", "-preset", "medium", "-crf", "23", "-pix_fmt", "yuv420p",
		"-vf", "scale=-2:720",
		"-c:a", "aac", "-b:a", "128k", "-ac", "2",
		"-movflags", "+faststart", "-map_metadata", "-1", "-max_muxing_queue_size", "1024",
		"-progress", "pipe:1", "-nostats", "out.mp4",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("argv mismatch\n got: %v\nwant: %v", got, want)
	}
}

func TestVideoCompressH265DropsAudio(t *testing.T) {
	p := VideoCompress{}
	opts := validate(t, p, `{"codec":"h265","resolution":"480p","audio":"drop"}`)
	got, err := p.Args("in.mp4", "out.mp4", opts)
	if err != nil {
		t.Fatal(err)
	}
	joined := join(got)
	for _, want := range []string{"libx265", "hvc1", "crf", "28", "scale=-2:480", "-an"} {
		if !containsStr(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	if containsStr(joined, "libx264") {
		t.Fatalf("h265 options must not use libx264: %v", got)
	}
}

func TestAudioConvertArgv(t *testing.T) {
	p := AudioConvert{}
	opts := validate(t, p, `{}`)
	got, err := p.Args("in.flac", "out.mp3", opts)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-nostdin", "-hide_banner", "-y", "-protocol_whitelist", "file", "-i", "in.flac",
		"-map", "0:a:0", "-vn",
		"-c:a", "libmp3lame", "-b:a", "192k",
		"-map_metadata", "-1",
		"-progress", "pipe:1", "-nostats", "out.mp3",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("argv mismatch\n got: %v\nwant: %v", got, want)
	}
}

func TestAudioConvertRejectsBitrateForWav(t *testing.T) {
	p := AudioConvert{}
	_, err := p.Validate([]byte(`{"format":"wav","bitrate":"192k"}`), testProbe(), testConfig())
	if err == nil {
		t.Fatal("explicit bitrate must be rejected for wav")
	}
}

func TestThumbnailMultipleSteps(t *testing.T) {
	p := Thumbnail{}
	opts := validate(t, p, `{"timestamps":[1,3.5],"width":640,"format":"jpg","quality":3}`)
	if p.Steps(opts) != 2 {
		t.Fatalf("want 2 steps, got %d", p.Steps(opts))
	}
	if p.OutputMode(opts) != domain.OutputZip {
		t.Fatal("two thumbnails must produce a ZIP")
	}
	got, err := p.ArgsAt("in.mp4", "thumb_002.jpg", 1, opts)
	if err != nil {
		t.Fatal(err)
	}
	joined := join(got)
	for _, want := range []string{"-ss", "3.5", "-i", "in.mp4", "-frames:v", "1", "scale=640:-2", "-q:v", "3", "thumb_002.jpg"} {
		if !containsStr(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
}

func TestVideoTrimArgv(t *testing.T) {
	p := VideoTrim{}
	opts := validate(t, p, `{"start":30,"duration":15,"mode":"reencode"}`)
	got, err := p.Args("in.mp4", "out.mp4", opts)
	if err != nil {
		t.Fatal(err)
	}
	joined := join(got)
	for _, want := range []string{"-ss", "30", "-i", "in.mp4", "-t", "15", "libx264", "aac", "out.mp4"} {
		if !containsStr(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}

	opts = validate(t, p, `{"start":30,"duration":15,"mode":"copy"}`)
	got, err = p.Args("in.mp4", "out.mp4", opts)
	if err != nil {
		t.Fatal(err)
	}
	joined = join(got)
	for _, want := range []string{"-c", "copy", "-avoid_negative_ts", "make_zero"} {
		if !containsStr(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
}

func TestUnknownOptionsRejected(t *testing.T) {
	for _, p := range []domain.Profile{VideoCompress{}, AudioConvert{}, Thumbnail{}, VideoTrim{}} {
		_, err := p.Validate([]byte(`{"bogus":1}`), testProbe(), testConfig())
		if err == nil {
			t.Fatalf("%s accepted an unknown option", p.Name())
		}
	}
}

func join(parts []string) string {
	out := ""
	for _, p := range parts {
		out += " " + p
	}
	return out
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
