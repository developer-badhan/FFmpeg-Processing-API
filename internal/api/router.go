// Package api wires the HTTP router, middleware and handlers together.
package api

import (
	"net/http"

	"github.com/developer-badhan/ffmpeg-api/internal/api/middleware"
)

// NewRouter builds the ServeMux and wraps it in the shared middleware chain.
// Global order: request ID -> panic recovery -> access log -> router.
// Protected routes additionally pass through protect(): auth then rate limit.
func (a *App) NewRouter() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints (no authentication).
	mux.HandleFunc("GET /api/v1/health", a.handleHealth)
	mux.HandleFunc("GET /api/v1/ready", a.handleReady)

	// Protected endpoints are registered in later stages, e.g.:
	// mux.Handle("POST /api/v1/probe", a.protect("probe", http.HandlerFunc(a.handleProbe)))

	var h http.Handler = mux
	h = middleware.AccessLog(a.Logger)(h)
	h = middleware.Recover(a.Logger)(h)
	h = middleware.RequestID(h)
	return h
}

// protect applies per-key authentication and rate limiting to a single route.
func (a *App) protect(scope string, next http.Handler) http.Handler {
	return middleware.Auth(a.Keys, scope)(middleware.RateLimit(a.Limiter)(next))
}
