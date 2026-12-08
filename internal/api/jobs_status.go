package api

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/developer-badhan/ffmpeg-api/internal/api/middleware"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
)

// handleJobStatus returns the public status of one job. A failed job is still
// a 200 response; the failure is expressed in the payload.
func (a *App) handleJobStatus(w http.ResponseWriter, r *http.Request) {
	key := middleware.KeyFrom(r.Context())
	id := r.PathValue("id")
	job, err := a.Jobs.GetOwned(r.Context(), id, key.ID)
	if errors.Is(err, sql.ErrNoRows) {
		httpx.Fail(w, r, http.StatusNotFound, "not_found", "Job not found", nil)
		return
	}
	if err != nil {
		a.Logger.Error("get_job_failed", "job_id", id, "error", err)
		httpx.Fail(w, r, http.StatusInternalServerError, "internal_error",
			"Could not read job", nil)
		return
	}

	payload := map[string]any{
		"job_id":      job.ID,
		"profile":     job.Profile,
		"operation":   job.Operation,
		"status":      string(job.Status),
		"progress":    job.Progress,
		"created_at":  job.CreatedAt,
		"started_at":  nullableString(job.StartedAt),
		"finished_at": nullableString(job.FinishedAt),
		"expires_at":  job.ExpiresAt,
		"error":       nil,
		"output":      nil,
	}
	if len(job.Outputs) > 0 {
		payload["outputs"] = job.Outputs
	}
	if job.LoudnessLUFS != nil {
		payload["loudness_lufs"] = *job.LoudnessLUFS
	}
	if job.ProbeDuration > 0 || job.ProbeCodec != "" {
		probe := map[string]any{
			"duration_ms": int64(job.ProbeDuration * 1000),
			"codec":       job.ProbeCodec,
		}
		if job.ProbeSampleRate > 0 || job.ProbeChannels > 0 {
			probe["audio"] = map[string]any{
				"sample_rate": job.ProbeSampleRate,
				"channels":    job.ProbeChannels,
				"bit_rate":    job.ProbeBitRate,
			}
		}
		payload["probe"] = probe
	}
	if job.ErrorCode != "" {
		payload["error"] = domain.Error{Code: job.ErrorCode, Message: job.ErrorMessage}
	}
	if job.Status == domain.StatusCompleted && job.OutputPath != "" {
		available := false
		if a.Store != nil && a.Store.String() == "s3" {
			if _, err := a.Store.Head(r.Context(), job.OutputPath); err == nil {
				available = true
			}
		} else {
			root := a.Config.OutputDir
			if job.Profile == "audio.hls" {
				root = a.Config.StreamsDir
			}
			if _, err := os.Stat(filepath.Join(root, job.OutputPath)); err == nil {
				available = true
			}
		}
		if available {
			payload["output"] = map[string]any{
				"filename":     job.OutputName,
				"size_bytes":   job.OutputSize,
				"mime":         job.OutputMIME,
				"sha256":       job.OutputSHA256,
				"download_url": a.Config.PublicBaseURL + "/api/v1/jobs/" + job.ID + "/download",
			}
		}
	}
	httpx.Success(w, http.StatusOK, payload)
}

func nullableString(v string) any {
	if v == "" {
		return nil
	}
	return v
}
