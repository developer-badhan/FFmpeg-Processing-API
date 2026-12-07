package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
	"github.com/developer-badhan/ffmpeg-api/internal/media/profiles"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

type outcome int

const (
	outcomeCompleted outcome = iota
	outcomeFailed
	outcomeCanceled
	outcomeInterrupted
)

// runner executes a single claimed job from input to final output.
type runner struct {
	cfg      *config.Config
	logger   *slog.Logger
	repo     *db.Jobs
	registry *registry
	store    storage.ObjectStore
}

func (r *runner) run(ctx context.Context, job *domain.Job) outcome {
	started := parseStartedAt(job)
	profile, ok := profiles.Get(job.Profile)
	if !ok {
		r.fail(job, "invalid_profile", "Unknown processing profile", 0, "")
		return outcomeFailed
	}

	// FFmpeg runs with cmd.Dir set to tempDir, so every argv path must be
	// absolute. Only relative paths are persisted in the database.
	uploadRoot, err := filepath.Abs(r.cfg.UploadDir)
	if err != nil {
		r.fail(job, "internal_error", "Could not resolve upload root", 0, "")
		return outcomeFailed
	}
	tempRoot, err := filepath.Abs(r.cfg.TempDir)
	if err != nil {
		r.fail(job, "internal_error", "Could not resolve temp root", 0, "")
		return outcomeFailed
	}
	outputRoot, err := filepath.Abs(r.cfg.OutputDir)
	if err != nil {
		r.fail(job, "internal_error", "Could not resolve output root", 0, "")
		return outcomeFailed
	}

	tempDir := filepath.Join(tempRoot, job.ID)
	if err := os.MkdirAll(tempDir, 0o750); err != nil {
		r.fail(job, "internal_error", "Could not create working directory", 0, "")
		return outcomeFailed
	}
	defer os.RemoveAll(tempDir)

	jobCtx, jobCancel := context.WithCancel(ctx)
	defer jobCancel()
	r.registry.add(job.ID, jobCancel)
	defer r.registry.remove(job.ID)

	inputPath := filepath.Join(uploadRoot, job.InputPath)
	if job.InputKey != "" {
		// Object-storage input (signed/cloud job): stream the object into temp.
		if r.store == nil {
			r.fail(job, "internal_error", "Object storage is not configured", 0, "")
			return outcomeFailed
		}
		ext := filepath.Ext(job.InputKey)
		inputPath = filepath.Join(tempDir, "input"+ext)
		f, err := os.OpenFile(inputPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
		if err != nil {
			r.fail(job, "internal_error", "Could not create input file", 0, err.Error())
			return outcomeFailed
		}
		n, derr := r.store.Download(jobCtx, job.InputKey, f)
		_ = f.Close()
		if derr != nil {
			if jobCtx.Err() != nil && ctx.Err() == nil {
				r.cancel(job)
				return outcomeCanceled
			}
			r.fail(job, "download_failed", "Could not fetch input from storage", 0, derr.Error())
			return outcomeFailed
		}
		r.logger.Info("input_downloaded", "job_id", job.ID, "key", job.InputKey, "bytes", n)
	}

	// Re-probe the stored input so validation uses real media facts, not client
	// claims and not a stale in-memory value.
	probeCtx, probeCancel := context.WithTimeout(jobCtx, 15*time.Second)
	probe, err := media.Probe(probeCtx, r.cfg.FFPROBEBinary, inputPath, 15*time.Second)
	probeCancel()
	if err != nil {
		r.fail(job, "invalid_media", "Stored input could not be read", 0, err.Error())
		return outcomeFailed
	}
	if verr := media.Validate(probe, r.cfg); verr != nil {
		r.fail(job, verr.Code, verr.Message, 0, "")
		return outcomeFailed
	}
	opts, err := profile.Validate([]byte(job.OptionsJSON), probe, r.cfg)
	if err != nil {
		details := ""
		var oe *domain.OptionsError
		if errors.As(err, &oe) {
			details = fmt.Sprint(oe.Details)
		}
		r.fail(job, "invalid_options", "Stored options are invalid", 0, details)
		return outcomeFailed
	}

	current, err := r.repo.Get(ctx, job.ID)
	if err == nil && current.CancelRequested {
		r.cancel(job)
		return outcomeCanceled
	}

	for _, encoder := range profiles.RequiredEncoders(job.Profile, job.OptionsJSON) {
		available, err := media.EncoderAvailable(ctx, r.cfg.FFMPEGBinary, encoder)
		if err != nil || !available {
			r.fail(job, "encoder_unavailable", "Required encoder is not installed", 0, encoder)
			return outcomeFailed
		}
	}

	timeouts := domain.JobTimeouts{
		Video:     r.cfg.Timeout("video"),
		Audio:     r.cfg.Timeout("audio"),
		Thumbnail: r.cfg.Timeout("thumbnail"),
	}
	runCtx, cancel := context.WithTimeout(jobCtx, profile.Timeout(timeouts))
	defer cancel()
	defer r.registry.remove(job.ID)

	watchCtx, watchCancel := context.WithCancel(runCtx)
	defer watchCancel()

	// Cross-process cancellation polling; in-process DELETE uses the registry.
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				j, err := r.repo.Get(watchCtx, job.ID)
				if err == nil && j.CancelRequested {
					r.registry.cancel(job.ID)
					return
				}
			}
		}
	}()

	// Heartbeat every 5 seconds for stale-job recovery.
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				_ = r.repo.Heartbeat(watchCtx, job.ID, job.WorkerID)
			}
		}
	}()

	lastProgress := time.Time{}
	report := func(pct int) {
		if time.Since(lastProgress) < time.Second {
			return
		}
		lastProgress = time.Now()
		_ = r.repo.UpdateProgress(watchCtx, job.ID, job.WorkerID, pct)
	}

	ext := profile.OutputExtension(opts)
	ffmpeg := &media.Runner{Binary: r.cfg.FFMPEGBinary, Logger: r.logger}
	outputName := "output" + ext

	if multi, ok := profile.(domain.MultiStepProfile); ok {
		steps := multi.Steps(opts)
		var entries []storage.ZipEntry
		for i := 0; i < steps; i++ {
			name := fmt.Sprintf("thumb_%03d%s", i+1, ext)
			path := filepath.Join(tempDir, name)
			args, err := multi.ArgsAt(inputPath, path, i, opts)
			if err != nil {
				r.fail(job, "processing_failed", "FFmpeg could not process the file", 0, err.Error())
				return outcomeFailed
			}
			res, err := ffmpeg.Run(runCtx, args, tempDir, nil)
			if err != nil {
				return r.handleRunError(ctx, runCtx, job, res, err)
			}
			entries = append(entries, storage.ZipEntry{Name: name, Path: path})
			report(int(float64(i+1) / float64(steps) * 99))
		}
		if profile.OutputMode(opts) == domain.OutputZip {
			outputName = "thumbnails.zip"
			if err := storage.CreateZip(filepath.Join(tempDir, outputName), entries); err != nil {
				r.fail(job, "processing_failed", "Could not build output archive", 0, err.Error())
				return outcomeFailed
			}
		} else if len(entries) > 0 {
			outputName = entries[0].Name
		}
	} else {
		args, err := profile.Args(inputPath, filepath.Join(tempDir, outputName), opts)
		if err != nil {
			r.fail(job, "processing_failed", "FFmpeg could not process the file", 0, err.Error())
			return outcomeFailed
		}
		res, err := ffmpeg.Run(runCtx, args, tempDir, func(line string) {
			us, _, ok := ParseProgressLine(line)
			if ok && us > 0 {
				report(Percent(us, probe.DurationSeconds))
			}
		})
		if err != nil {
			return r.handleRunError(ctx, runCtx, job, res, err)
		}
	}

	src := filepath.Join(tempDir, outputName)
	info, err := os.Stat(src)
	if err != nil || info.Size() == 0 {
		r.fail(job, "processing_failed", "FFmpeg produced no output", 0, "")
		return outcomeFailed
	}
	size := info.Size()

	mime := profile.OutputMIME(opts)
	if profile.OutputMode(opts) == domain.OutputZip {
		mime = "application/zip"
	}

	sha, _, err := storage.FileSHA256(src)
	if err != nil {
		r.fail(job, "internal_error", "Could not verify output", 0, err.Error())
		return outcomeFailed
	}

	cloud := r.store != nil && r.store.String() == "s3"
	var outputKey string
	if cloud {
		// Object-storage output (cloud job): upload to <output_prefix>/<job_id>/<name>.
		outputKey = path.Join(r.cfg.OutputPrefix, job.ID, outputName)
		f, err := os.Open(src)
		if err != nil {
			r.fail(job, "internal_error", "Could not open output", 0, err.Error())
			return outcomeFailed
		}
		uerr := r.store.Upload(runCtx, outputKey, f, size, mime)
		_ = f.Close()
		if uerr != nil {
			if runCtx.Err() != nil && ctx.Err() == nil {
				r.cancel(job)
				return outcomeCanceled
			}
			r.fail(job, "internal_error", "Could not store output", 0, uerr.Error())
			return outcomeFailed
		}
		r.logger.Info("output_uploaded", "job_id", job.ID, "key", outputKey, "bytes", size)
	} else {
		destDir := filepath.Join(outputRoot, job.ID)
		if _, err := storage.MoveOutput(src, destDir, outputName); err != nil {
			r.fail(job, "internal_error", "Could not store output", 0, err.Error())
			return outcomeFailed
		}
		outputKey = filepath.Join(job.ID, outputName)
	}

	retention := time.Duration(r.cfg.JobOutputRetentionHours) * time.Hour
	outputs := []domain.Output{{Key: outputKey, SizeBytes: size, ContentType: mime, ChecksumSHA256: sha}}
	if err := r.repo.MarkCompleted(context.Background(), job.ID, job.WorkerID, outputs, probe, retention); err != nil {
		r.logger.Error("mark_completed_failed", "job_id", job.ID, "error", err)
	}
	if !cloud && job.InputPath != "" {
		// Local inputs are removed to reclaim disk; cloud inputs stay in the bucket.
		_ = os.Remove(inputPath)
	}
	r.notifyCallback(job, string(domain.StatusCompleted), outputs, "", "")

	r.logger.Info("job_completed",
		"job_id", job.ID, "profile", job.Profile,
		"input_bytes", job.InputSize, "output_bytes", size,
		"duration_ms", time.Since(started).Milliseconds())
	return outcomeCompleted
}

// handleRunError classifies an FFmpeg failure into a terminal state.
func (r *runner) handleRunError(ctx, runCtx context.Context, job *domain.Job, res *media.RunResult, runErr error) outcome {
	tail := ""
	if res != nil {
		tail = res.StderrTail
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) || errors.Is(runErr, context.DeadlineExceeded) {
		r.fail(job, "timeout", "Processing timed out", 0, tail)
		return outcomeFailed
	}
	current, err := r.repo.Get(context.Background(), job.ID)
	if err == nil && current.CancelRequested {
		r.cancel(job)
		return outcomeCanceled
	}
	if ctx.Err() != nil {
		return outcomeInterrupted
	}
	exitCode := 0
	if res != nil {
		exitCode = res.ExitCode
	}
	r.fail(job, "processing_failed", "FFmpeg could not process the file", exitCode, tail)
	return outcomeFailed
}

func (r *runner) fail(job *domain.Job, code, message string, exitCode int, details string) {
	retention := time.Duration(r.cfg.JobOutputRetentionHours) * time.Hour
	if err := r.repo.MarkFailed(context.Background(), job.ID, job.WorkerID,
		code, message, exitCode, retention); err != nil {
		r.logger.Error("mark_failed_failed", "job_id", job.ID, "error", err)
	}
	r.logger.Warn("job_failed", "job_id", job.ID, "code", code, "details", details)
	if job.InputPath != "" {
		_ = os.Remove(filepath.Join(r.cfg.UploadDir, job.InputPath))
	}
	r.notifyCallback(job, string(domain.StatusFailed), nil, code, message)
}

func (r *runner) cancel(job *domain.Job) {
	retention := time.Duration(r.cfg.JobOutputRetentionHours) * time.Hour
	_ = r.repo.MarkCanceled(context.Background(), job.ID, job.WorkerID, retention)
	if job.InputPath != "" {
		_ = os.Remove(filepath.Join(r.cfg.UploadDir, job.InputPath))
	}
	r.notifyCallback(job, string(domain.StatusCanceled), nil, "", "")
	r.logger.Info("job_canceled", "job_id", job.ID)
}

func parseStartedAt(j *domain.Job) time.Time {
	if j.StartedAt == "" {
		return time.Now()
	}
	if t, err := time.Parse(time.RFC3339Nano, j.StartedAt); err == nil {
		return t
	}
	return time.Now()
}
