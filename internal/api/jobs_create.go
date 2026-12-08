package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/api/middleware"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
	"github.com/developer-badhan/ffmpeg-api/internal/media/profiles"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

// handleCreateJob uploads, validates and enqueues a job. It returns 202 as soon
// as the job row is committed — never while media is processing.
func (a *App) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	key := middleware.KeyFrom(r.Context())
	if key == nil {
		httpx.Fail(w, r, http.StatusUnauthorized, "unauthorized", "Missing API key", nil)
		return
	}

	// Upload concurrency is separate from processing concurrency.
	select {
	case a.UploadSem <- struct{}{}:
		defer func() { <-a.UploadSem }()
	default:
		httpx.Fail(w, r, http.StatusTooManyRequests, "rate_limited",
			"Too many concurrent uploads", nil)
		return
	}

	if uerr := a.Storage.CheckDisk(a.Config.MaxUploadBytes); uerr != nil {
		httpx.Fail(w, r, statusForError(uerr.Code), uerr.Code, uerr.Message, uerr.Details)
		return
	}
	if n, err := a.Jobs.CountForKey(r.Context(), key.ID); err != nil || n >= a.Config.MaxQueuedPerKey {
		httpx.Fail(w, r, http.StatusTooManyRequests, "queue_full",
			"Per-key queue limit reached", nil)
		return
	}
	if n, err := a.Jobs.CountGlobal(r.Context()); err != nil || n >= a.Config.MaxQueuedGlobal {
		httpx.Fail(w, r, http.StatusServiceUnavailable, "queue_full",
			"Service queue is full", nil)
		return
	}

	jobID := storage.NewJobID()
	received, uerr := storage.Receive(r, storage.UploadConfig{
		RootDir:         a.Config.UploadDir,
		JobID:           jobID,
		MaxBytes:        key.MaxUploadBytes,
		MaxOptionsBytes: a.Config.MaxOptionsBytes,
	})
	cleanupUpload := func() { _ = os.RemoveAll(storage.UploadDir(a.Config.UploadDir, jobID)) }
	if uerr != nil {
		httpx.Fail(w, r, statusForError(uerr.Code), uerr.Code, uerr.Message, uerr.Details)
		return
	}

	profile, ok := profiles.Get(received.Profile)
	if !ok {
		cleanupUpload()
		httpx.Fail(w, r, http.StatusUnprocessableEntity, "invalid_profile",
			"Unknown processing profile", map[string]any{"available": profiles.Names()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	probe, err := media.Probe(ctx, a.Config.FFPROBEBinary, received.FilePath, 15*time.Second)
	if err != nil {
		cleanupUpload()
		httpx.Fail(w, r, http.StatusUnprocessableEntity, "invalid_media",
			"Media could not be read", nil)
		return
	}
	if verr := media.Validate(probe, a.Config); verr != nil {
		cleanupUpload()
		httpx.Fail(w, r, http.StatusUnprocessableEntity, verr.Code, verr.Message, nil)
		return
	}
	opts, err := profile.Validate(received.OptionsRaw, probe, a.Config)
	if err != nil {
		cleanupUpload()
		details := map[string]any{}
		var oe *domain.OptionsError
		if ok := asOptionsError(err, &oe); ok {
			for k, v := range oe.Details {
				details[k] = v
			}
		}
		httpx.Fail(w, r, http.StatusUnprocessableEntity, "invalid_options",
			"One or more options are invalid", details)
		return
	}

	now := time.Now().UTC()
	retention := time.Duration(a.Config.JobOutputRetentionHours) * time.Hour
	job := &domain.Job{
		ID:              jobID,
		APIKeyID:        key.ID,
		Profile:         profile.Name(),
		Status:          domain.StatusQueued,
		OptionsJSON:     opts.RawJSON,
		InputPath:       filepath.Join(jobID, "source."+received.Extension),
		InputSize:       received.Size,
		InputSHA256:     received.SHA256,
		InputDurationMS: probe.DurationMillis(),
		CreatedAt:       db.FormatTime(now),
		ExpiresAt:       db.FormatTime(now.Add(retention)),
	}
	if err := a.Jobs.Insert(r.Context(), job); err != nil {
		cleanupUpload()
		a.Logger.Error("insert_job_failed", "job_id", jobID, "error", err)
		httpx.Fail(w, r, http.StatusInternalServerError, "internal_error",
			"Could not enqueue job", nil)
		return
	}

	a.Logger.Info("job_queued",
		"request_id", httpx.RequestIDFrom(r.Context()),
		"job_id", jobID, "profile", job.Profile,
		"key_prefix", key.KeyPrefix, "input_bytes", received.Size)

	statusURL := a.Config.PublicBaseURL + "/api/v1/jobs/" + jobID
	w.Header().Set("Location", "/api/v1/jobs/"+jobID)
	w.Header().Set("Retry-After", "3")
	httpx.Success(w, http.StatusAccepted, map[string]any{
		"job_id":     jobID,
		"status":     string(domain.StatusQueued),
		"profile":    job.Profile,
		"created_at": job.CreatedAt,
		"status_url": statusURL,
	})
}

func asOptionsError(err error, target **domain.OptionsError) bool {
	return errors.As(err, target)
}
