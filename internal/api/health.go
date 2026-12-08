package api

import (
	"context"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
	"github.com/developer-badhan/ffmpeg-api/internal/version"
)

// isNotFoundErr reports whether err looks like a "missing object" response, which
// still proves the object-storage endpoint is reachable.
func isNotFoundErr(err error) bool {
	if err == nil {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not found") || strings.Contains(s, "notfound") ||
		strings.Contains(s, "nosuchkey") || strings.Contains(s, "404")
}

// handleHealthz is a liveness probe: it only reports that the process is alive.
func (a *App) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	httpx.Success(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"version":        version.String(),
		"uptime_seconds": int64(time.Since(a.StartedAt).Seconds()),
	})
}

// handleReadyz verifies the database, FFmpeg binaries, directories and disk
// space. Details are boolean/ok strings only — no paths or versions leak to
// clients.
func (a *App) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	checks := map[string]string{}
	ok := true
	fail := func(name string, err error) {
		if err != nil {
			checks[name] = "error"
			ok = false
		} else {
			checks[name] = "ok"
		}
	}

	fail("database", a.DB.PingContext(ctx))
	fail("ffmpeg", media.CheckBinary(ctx, a.Config.FFMPEGBinary))
	fail("ffprobe", media.CheckBinary(ctx, a.Config.FFPROBEBinary))

	dirOK := true
	for _, dir := range []string{a.Config.UploadDir, a.Config.OutputDir, a.Config.StreamsDir, a.Config.TempDir} {
		f, err := os.CreateTemp(dir, ".ready-*")
		if err != nil {
			dirOK = false
			break
		}
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
	}
	if !dirOK {
		checks["disk"] = "error"
		ok = false
	} else {
		free, err := storage.FreeBytes(a.Config.UploadDir)
		if err != nil || free < uint64(a.Config.MinFreeDiskMB)<<20 {
			checks["disk"] = "error"
			ok = false
		} else {
			checks["disk"] = "ok"
		}
	}

	// Object-storage backend reachability (only meaningful for the s3 adapter).
	if a.Store != nil && a.Store.String() == "s3" {
		_, err := a.Store.Head(ctx, ".ready-probe-missing")
		if err == nil || isNotFoundErr(err) {
			checks["storage"] = "ok"
		} else {
			checks["storage"] = "error"
			ok = false
		}
	}

	if !ok {
		httpx.Fail(w, r, http.StatusServiceUnavailable,
			"service_unavailable", "Service is not ready", map[string]any{"checks": checks})
		return
	}
	httpx.Success(w, http.StatusOK, map[string]any{"status": "ready", "checks": checks})
}
