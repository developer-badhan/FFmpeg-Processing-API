package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func generateFixture(t *testing.T) string {
	t.Helper()
	for _, b := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("%s not installed", b)
		}
	}
	path := filepath.Join(t.TempDir(), "sample.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=640x360:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100",
		"-t", "2", "-c:v", "libx264", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-shortest", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v: %s", err, out)
	}
	return path
}

func TestProbeVideoFixture(t *testing.T) {
	path := generateFixture(t)
	result, err := Probe(context.Background(), "ffprobe", path, 15*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if result.DurationSeconds <= 0 || result.SizeBytes <= 0 {
		t.Fatalf("bad format metadata: %+v", result)
	}
	if !result.HasVideo() || !result.HasAudio() {
		t.Fatalf("expected video and audio streams: %+v", result)
	}
	if result.Video.Width != 640 || result.Video.Height != 360 {
		t.Fatalf("bad dimensions: %+v", result.Video)
	}
	if result.Streams.Video != 1 || result.Streams.Audio != 1 {
		t.Fatalf("bad stream counts: %+v", result.Streams)
	}
}

func TestProbeCorruptFile(t *testing.T) {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}
	path := filepath.Join(t.TempDir(), "corrupt.bin")
	if err := os.WriteFile(path, []byte("not media at all"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Probe(context.Background(), "ffprobe", path, 15*time.Second)
	if err == nil {
		t.Fatal("corrupt file should fail ffprobe")
	}
}
