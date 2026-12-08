package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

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
	sha := job.OutputSHA256
	targetKey := job.OutputPath
	localRel := job.OutputPath
	root := a.Config.OutputDir
	if job.Profile == "audio.hls" {
		root = a.Config.StreamsDir
	}

	// Optional ?path={quality}/{file} selects one file from a multi-output
	// (directory) job such as audio.hls. The requested path is only ever
	// matched against the job's recorded outputs, never used as a raw
	// filesystem path.
	if reqPath := strings.TrimSpace(r.URL.Query().Get("path")); reqPath != "" {
		if strings.Contains(reqPath, "..") || strings.HasPrefix(reqPath, "/") {
			httpx.Fail(w, r, http.StatusBadRequest, "invalid_request", "Invalid path", nil)
			return
		}
		var found *domain.Output
		for i := range job.Outputs {
			out := &job.Outputs[i]
			if out.Key == reqPath || strings.HasSuffix(out.Key, "/"+reqPath) {
				found = out
				break
			}
		}
		if found == nil {
			httpx.Fail(w, r, http.StatusNotFound, "not_found", "Output file not found", nil)
			return
		}
		targetKey = found.Key
		localRel = found.Key
		if job.Profile == "audio.hls" {
			// Local keys are "{prefix}/{rel}"; job.OutputPath is the master
			// key "{prefix}/master.m3u8", so its directory is the prefix.
			if idx := strings.LastIndex(job.OutputPath, "/"); idx >= 0 {
				localRel = job.OutputPath[:idx+1] + reqPath
			}
		}
		name = storage.SafeName(path.Base(reqPath))
		if found.ContentType != "" {
			mime = found.ContentType
		}
		if found.ChecksumSHA256 != "" {
			sha = found.ChecksumSHA256
		}
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if a.Store.String() == "s3" {
		// Object-storage backend: stream the object straight to the client.
		cw := &countingWriter{w: w}
		w.Header().Set("ETag", `"sha256:`+sha+`"`)
		n, err := a.Store.Download(r.Context(), targetKey, cw)
		if err != nil {
			a.Logger.Error("download_failed", "job_id", job.ID, "key", targetKey, "error", err)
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

	path := filepath.Join(root, localRel)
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
	w.Header().Set("ETag", `"sha256:`+sha+`"`)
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
