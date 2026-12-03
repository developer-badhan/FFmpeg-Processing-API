package media

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunnerExecutesAndReportsProgress(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out.mp4")
	input := filepath.Join(dir, "in.mp4")
	// Generate a tiny source using a direct command (still argv-only).
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "testsrc2=size=160x90:rate=10", "-t", "1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", input).CombinedOutput(); err != nil {
		t.Fatalf("generate source: %v: %s", err, out)
	}

	runner := &Runner{Binary: "ffmpeg", Logger: slog.Default()}
	cmdArgs := append(SafePrefix(input), "-c:v", "libx264", "-pix_fmt", "yuv420p")
	cmdArgs = append(cmdArgs, ProgressFlags()...)
	cmdArgs = append(cmdArgs, out)

	var lines []string
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := runner.Run(ctx, cmdArgs, dir, func(line string) { lines = append(lines, line) })
	if err != nil {
		t.Fatalf("runner failed: %v (stderr tail: %s)", err, res.StderrTail)
	}
	if res.ExitCode != 0 {
		t.Fatalf("bad exit code %d", res.ExitCode)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("output missing: %v", err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "progress=end") {
		t.Fatalf("expected progress=end, got %q", joined)
	}
}

func TestRunnerCancelKillsProcessGroup(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	runner := &Runner{Binary: "ffmpeg", Logger: slog.Default()}
	ctx, cancel := context.WithCancel(context.Background())
	args := []string{"-nostdin", "-hide_banner", "-y", "-f", "lavfi",
		"-i", "testsrc2=size=320x180:rate=30", "-t", "600",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", filepath.Join(t.TempDir(), "long.mp4")}
	done := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx, args, "", nil)
		done <- err
	}()
	time.Sleep(500 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("canceled run should return an error")
		}
	case <-time.After(8 * time.Second):
		t.Fatal("FFmpeg did not stop after cancellation")
	}
}
