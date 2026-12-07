package api

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/api/middleware"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

// handleProbe streams an upload to a temporary file, probes it and deletes the
// file immediately. No job row is created.
func (a *App) handleProbe(w http.ResponseWriter, r *http.Request) {
	key := middleware.KeyFrom(r.Context())
	maxBytes := a.Config.MaxUploadBytes
	if key != nil && key.MaxUploadBytes > 0 && key.MaxUploadBytes < maxBytes {
		maxBytes = key.MaxUploadBytes
	}
	if a.UploadSem != nil {
		select {
		case a.UploadSem <- struct{}{}:
			defer func() { <-a.UploadSem }()
		default:
			httpx.Fail(w, r, http.StatusTooManyRequests, "rate_limited",
				"Too many concurrent uploads", nil)
			return
		}
	}
	if uerr := a.Storage.CheckDisk(maxBytes); uerr != nil {
		httpx.Fail(w, r, statusForError(uerr.Code), uerr.Code, uerr.Message, uerr.Details)
		return
	}

	jobID := storage.NewJobID()
	received, uerr := storage.Receive(r, storage.UploadConfig{
		RootDir:         a.Config.UploadDir,
		JobID:           jobID,
		MaxBytes:        maxBytes,
		MaxOptionsBytes: a.Config.MaxOptionsBytes,
	})
	if uerr != nil {
		a.Logger.Warn("probe_upload_rejected",
			"request_id", httpx.RequestIDFrom(r.Context()),
			"code", uerr.Code)
		httpx.Fail(w, r, statusForError(uerr.Code), uerr.Code, uerr.Message, uerr.Details)
		return
	}
	defer os.RemoveAll(storage.UploadDir(a.Config.UploadDir, jobID))

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	result, err := media.Probe(ctx, a.Config.FFPROBEBinary, received.FilePath, 15*time.Second)
	if err != nil {
		a.Logger.Warn("probe_ffprobe_failed",
			"request_id", httpx.RequestIDFrom(r.Context()),
			"error", err.Error())
		httpx.Fail(w, r, http.StatusUnprocessableEntity,
			"invalid_media", "Media could not be read", nil)
		return
	}
	if verr := media.Validate(result, a.Config); verr != nil {
		httpx.Fail(w, r, http.StatusUnprocessableEntity, verr.Code, verr.Message, nil)
		return
	}

	a.Logger.Info("probe_completed",
		"request_id", httpx.RequestIDFrom(r.Context()),
		"key_prefix", httpx.KeyPrefixFrom(r.Context()),
		"size_bytes", received.Size,
		"duration_ms", result.DurationMillis())
	httpx.Success(w, http.StatusOK, result)
}
