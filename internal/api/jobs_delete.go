package api

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/api/middleware"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

// handleDeleteJob cancels a queued/processing job or removes a terminal job.
func (a *App) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	key := middleware.KeyFrom(r.Context())
	id := r.PathValue("id")
	job, err := a.Jobs.GetOwned(r.Context(), id, key.ID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, http.StatusNotFound, "not_found", "Job not found", nil)
		return
	}
	if err != nil {
		httpx.Fail(w, r, http.StatusInternalServerError, "internal_error",
			"Could not read job", nil)
		return
	}

	retention := time.Duration(a.Config.JobOutputRetentionHours) * time.Hour
	switch job.Status {
	case domain.StatusQueued:
		if err := a.Jobs.CancelQueued(r.Context(), id, key.ID, retention); err != nil {
			httpx.Fail(w, r, http.StatusInternalServerError, "internal_error",
				"Could not cancel job", nil)
			return
		}
		a.removeJobFiles(id)
		a.Logger.Info("job_canceled", "job_id", id, "key_prefix", key.KeyPrefix)
		httpx.Success(w, http.StatusOK, map[string]any{
			"job_id":     id,
			"status":     string(domain.StatusCanceled),
			"message":    "Job canceled and its files were removed",
			"status_url": a.Config.PublicBaseURL + "/api/v1/jobs/" + id,
		})

	case domain.StatusDownloading, domain.StatusProbing, domain.StatusProcessing, domain.StatusUploading:
		if err := a.Jobs.RequestCancel(r.Context(), id, key.ID); err != nil {
			httpx.Fail(w, r, http.StatusInternalServerError, "internal_error",
				"Could not request cancellation", nil)
			return
		}
		if a.Manager != nil {
			a.Manager.Cancel(id)
		}
		a.Logger.Info("cancel_requested", "job_id", id, "key_prefix", key.KeyPrefix)
		httpx.Success(w, http.StatusAccepted, map[string]any{
			"job_id":     id,
			"status":     string(domain.StatusProcessing),
			"status_url": a.Config.PublicBaseURL + "/api/v1/jobs/" + id,
		})

	default:
		a.removeJobFiles(id)
		if err := a.Jobs.Delete(r.Context(), id); err != nil {
			httpx.Fail(w, r, http.StatusInternalServerError, "internal_error",
				"Could not delete job", nil)
			return
		}
		a.Logger.Info("job_deleted", "job_id", id, "key_prefix", key.KeyPrefix)
		httpx.Success(w, http.StatusOK, map[string]any{
			"job_id":  id,
			"status":  "deleted",
			"message": "Job and its files were permanently deleted",
		})
	}
}

func (a *App) removeJobFiles(id string) {
	_ = os.RemoveAll(storage.UploadDir(a.Config.UploadDir, id))
	_ = os.RemoveAll(storage.OutputDir(a.Config.OutputDir, id))
	_ = os.RemoveAll(storage.TempDir(a.Config.TempDir, id))
}
