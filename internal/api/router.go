// Package api wires the HTTP router, middleware and handlers together.
package api

import (
	"net/http"

	"github.com/developer-badhan/ffmpeg-api/internal/api/middleware"
)

// NewRouter builds the ServeMux and wraps it in the shared middleware chain.
// Order: request ID -> panic recovery -> access log -> handler.
// Authentication and rate limiting are inserted in Stage 1.
func (a *App) NewRouter() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints (no authentication).
	mux.HandleFunc("GET /api/v1/health", a.handleHealth)
	mux.HandleFunc("GET /api/v1/ready", a.handleReady)

	var h http.Handler = mux
	h = middleware.AccessLog(a.Logger)(h)
	h = middleware.Recover(a.Logger)(h)
	h = middleware.RequestID(h)
	return h
}
