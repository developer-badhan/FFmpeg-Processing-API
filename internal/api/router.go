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
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("GET /readyz", a.handleReadyz)

	// Signed job creation endpoint (auth via HMAC signature, not API key).
	mux.Handle("POST /v1/jobs", http.HandlerFunc(a.handleSignedJobCreate))

	// Polling endpoint (auth via API key, same as other job endpoints).
	mux.Handle("GET /v1/jobs/{id}", a.protect("jobs:read", http.HandlerFunc(a.handleJobStatus)))

	// Protected endpoints: auth -> per-key rate limit -> handler.
	mux.Handle("POST /api/v1/probe", a.protect("probe", http.HandlerFunc(a.handleProbe)))
	mux.Handle("DELETE /api/v1/jobs/{id}", a.protect("jobs:write", http.HandlerFunc(a.handleDeleteJob)))
	mux.Handle("GET /api/v1/jobs/{id}/download", a.protect("jobs:read", http.HandlerFunc(a.handleDownload)))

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
