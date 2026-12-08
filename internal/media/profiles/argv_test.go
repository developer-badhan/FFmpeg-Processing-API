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

func TestAudioHLSDefaultsAndMaster(t *testing.T) {
	p := AudioHLS{}
	opts := validate(t, p, `{}`)
	if got := p.Qualities(opts); len(got) != 3 || got[0] != "64k" || got[1] != "128k" || got[2] != "256k" {
		t.Fatalf("default qualities = %v, want Musix ladder [64k 128k 256k]", got)
	}
	if !p.IncludeWaveform(opts) {
		t.Fatal("waveform must default to enabled")
	}
	if p.IncludeLoudness(opts) {
		t.Fatal("loudness must default to disabled")
	}
	want := "#EXTM3U\n#EXT-X-VERSION:3\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=64000,CODECS=\"mp4a.40.2\"\n64k/playlist.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=128000,CODECS=\"mp4a.40.2\"\n128k/playlist.m3u8\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=256000,CODECS=\"mp4a.40.2\"\n256k/playlist.m3u8\n"
	if got := p.MasterPlaylist(opts); got != want {
		t.Fatalf("master playlist mismatch\n got: %q\nwant: %q", got, want)
	}
	if p.OutputMode(opts) != domain.OutputDirectory {
		t.Fatalf("output mode = %v, want directory", p.OutputMode(opts))
	}
}

func TestAudioHLSArgsAtAndSortsQualities(t *testing.T) {
	p := AudioHLS{}
	opts := validate(t, p, `{"qualities":["256k","64k"],"segment_seconds":6,"include_loudness":true}`)
	if got := p.Qualities(opts); len(got) != 2 || got[0] != "64k" || got[1] != "256k" {
		t.Fatalf("qualities = %v, want ascending [64k 256k]", got)
	}
	got, err := p.ArgsAt("in.mp3", "out/64k/playlist.m3u8", "out/64k/segment_%03d.ts", "64k", opts)
	if err != nil {
		t.Fatal(err)
	}
	joined := join(got)
	for _, want := range []string{"-protocol_whitelist", "file", "-i", "in.mp3", "-map", "0:a:0", "-vn", "-c:a", "aac", "-b:a", "64k", "-ac", "2", "-ar", "44100", "-f", "hls", "-hls_time", "6", "-hls_playlist_type", "vod", "-hls_segment_filename", "out/64k/segment_%03d.ts", "out/64k/playlist.m3u8"} {
		if !containsStr(joined, want) {
			t.Fatalf("missing %q in %v", want, got)
		}
	}
	if !p.IncludeLoudness(opts) {
		t.Fatal("loudness must be enabled when requested")
	}
}

func TestAudioHLSRejectsBadOptions(t *testing.T) {
	p := AudioHLS{}
	for _, raw := range []string{
		`{"qualities":["10k"]}`,
		`{"qualities":["64k","64k"]}`,
		`{"qualities":["32k","64k","96k","128k","256k"]}`,
		`{"segment_seconds":1}`,
		`{"segment_seconds":11}`,
	} {
		if _, err := p.Validate([]byte(raw), testProbe(), testConfig()); err == nil {
			t.Fatalf("validate %s: must reject", raw)
		}
	}
}

func TestUnknownOptionsRejected(t *testing.T) {
	for _, p := range []domain.Profile{VideoCompress{}, AudioConvert{}, Thumbnail{}, VideoTrim{}, AudioHLS{}} {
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
