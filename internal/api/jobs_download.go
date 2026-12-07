package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/developer-badhan/ffmpeg-api/internal/api/middleware"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

// handleDownload streams a completed output with Range and ETag support. It
// never exposes the filesystem path.
func (a *App) handleDownload(w http.ResponseWriter, r *http.Request) {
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
	switch job.Status {
	case domain.StatusQueued, domain.StatusDownloading, domain.StatusProbing, domain.StatusProcessing, domain.StatusUploading:
		httpx.Fail(w, r, http.StatusConflict, "job_not_ready",
			"Output is not ready yet", nil)
		return
	}
	if job.Status != domain.StatusCompleted || job.OutputPath == "" {
		httpx.Fail(w, r, http.StatusNotFound, "not_found", "Output not found", nil)
		return
	}

	name := storage.SafeName(job.OutputName)
	mime := job.OutputMIME
	if mime == "" {
		mime = "application/octet-stream"
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if a.Store.String() == "s3" {
		// Object-storage backend: stream the object straight to the client.
		cw := &countingWriter{w: w}
		w.Header().Set("ETag", `"sha256:`+job.OutputSHA256+`"`)
		n, err := a.Store.Download(r.Context(), job.OutputPath, cw)
		if err != nil {
			a.Logger.Error("download_failed", "job_id", job.ID, "key", job.OutputPath, "error", err)
			if cw.wrote == 0 {
				w.Header().Del("Content-Disposition")
				w.Header().Del("ETag")
				httpx.Fail(w, r, http.StatusBadGateway, "storage_error", "Could not download output", nil)
			}
			return
		}
		a.Logger.Info("download_completed",
			"request_id", httpx.RequestIDFrom(r.Context()),
			"job_id", job.ID, "key_prefix", key.KeyPrefix, "bytes", n, "backend", "s3")
		return
	}

	path := filepath.Join(a.Config.OutputDir, job.OutputPath)
	f, err := os.Open(path)
	if err != nil {
		httpx.Fail(w, r, http.StatusNotFound, "not_found", "Output not found", nil)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		httpx.Fail(w, r, http.StatusNotFound, "not_found", "Output not found", nil)
		return
	}
	w.Header().Set("ETag", `"sha256:`+job.OutputSHA256+`"`)
	http.ServeContent(w, r, name, info.ModTime(), f)

	a.Logger.Info("download_completed",
		"request_id", httpx.RequestIDFrom(r.Context()),
		"job_id", job.ID, "key_prefix", key.KeyPrefix, "bytes", info.Size())
}

type countingWriter struct {
	w     http.ResponseWriter
	wrote int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.wrote += int64(n)
	return n, err
}
