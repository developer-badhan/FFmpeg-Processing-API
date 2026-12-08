package media

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"sync"
	"time"
)

// ringBuffer keeps only the last max bytes written to it. FFmpeg stderr can be
// very large; only a bounded tail is ever logged or stored.
type ringBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(p) > r.max {
		p = p[len(p)-r.max:]
	}
	if r.buf.Len()+len(p) > r.max {
		excess := r.buf.Len() + len(p) - r.max
		rest := make([]byte, r.buf.Len()-excess)
		copy(rest, r.buf.Bytes()[excess:])
		r.buf.Reset()
		_, _ = r.buf.Write(rest)
	}
	return r.buf.Write(p)
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

// RunResult carries the bounded stderr tail and the process exit code.
type RunResult struct {
	StderrTail string
	ExitCode   int
}

// Runner executes FFmpeg with a hard timeout, process-group cleanup and
// line-by-line progress parsing. No shell is involved at any point.
type Runner struct {
	Binary string
	Logger *slog.Logger
	// StderrMax bounds the retained stderr tail in bytes. Zero uses 8 KiB.
	StderrMax int
}

// Run executes one argv slice in workDir. onLine, when non-nil, receives each
// stdout line as it arrives.
func (r *Runner) Run(ctx context.Context, args []string, workDir string, onLine func(string)) (*RunResult, error) {
	cmd := exec.CommandContext(ctx, r.Binary, args...)
	if workDir != "" {
		cmd.Dir = workDir
	}
	setProcessGroup(cmd)
	cmd.Cancel = func() error { return cancelGroup(cmd) }
	cmd.WaitDelay = 10 * time.Second

	stderrMax := r.StderrMax
	if stderrMax <= 0 {
		stderrMax = 8 << 10
	}
	stderr := &ringBuffer{max: stderrMax}
	cmd.Stderr = stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("ffmpeg stdout pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("ffmpeg start: %w", err)
	}
	defer killGroup(cmd) // final safeguard against orphaned processes

	if onLine != nil {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for scanner.Scan() {
			onLine(scanner.Text())
		}
	}

	waitErr := cmd.Wait()
	result := &RunResult{StderrTail: stderr.String()}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, fmt.Errorf("ffmpeg exited with code %d: %w", result.ExitCode, waitErr)
	}
	if waitErr != nil {
		result.ExitCode = -1
		return result, fmt.Errorf("ffmpeg wait: %w", waitErr)
	}
	return result, nil
}
