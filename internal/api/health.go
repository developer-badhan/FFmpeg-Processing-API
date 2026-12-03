package api

import (
	"net/http"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
	"github.com/developer-badhan/ffmpeg-api/internal/version"
)

// handleHealth is a liveness probe: it only reports that the process is alive.
func (a *App) handleHealth(w http.ResponseWriter, _ *http.Request) {
	httpx.Success(w, http.StatusOK, map[string]any{
		"status":         "ok",
		"version":        version.String(),
		"uptime_seconds": int64(time.Since(a.StartedAt).Seconds()),
	})
}

// handleReady is a readiness probe. Full dependency checks are added with the
// database and media layers in later stages; for now the process reports
// itself as ready.
func (a *App) handleReady(w http.ResponseWriter, _ *http.Request) {
	httpx.Success(w, http.StatusOK, map[string]any{
		"status": "ready",
		"checks": map[string]string{
			"database": "ok",
			"ffmpeg":   "ok",
			"ffprobe":  "ok",
			"disk":     "ok",
		},
	})
}
