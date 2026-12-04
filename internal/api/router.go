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
	mux.HandleFunc("GET /api/v1/health", a.handleHealthz)
	mux.HandleFunc("GET /api/v1/ready", a.handleReadyz)

	// Signed job creation endpoint (auth via HMAC signature).
	mux.Handle("POST /v1/jobs", http.HandlerFunc(a.handleSignedJobCreate))

	// Multipart upload job creation endpoint (auth via Bearer API key).
	mux.Handle("POST /api/v1/jobs", a.protect("jobs:write", http.HandlerFunc(a.handleCreateJob)))

	// Probe endpoints (auth via Bearer API key).
	probeHandler := a.protect("probe", http.HandlerFunc(a.handleProbe))
	mux.Handle("POST /probe", probeHandler)
	mux.Handle("POST /v1/probe", probeHandler)
	mux.Handle("POST /api/v1/probe", probeHandler)

	// Job status, download and delete endpoints under both /v1 and /api/v1 prefixes.
	statusHandler := a.protect("jobs:read", http.HandlerFunc(a.handleJobStatus))
	downloadHandler := a.protect("jobs:read", http.HandlerFunc(a.handleDownload))
	deleteHandler := a.protect("jobs:write", http.HandlerFunc(a.handleDeleteJob))

	mux.Handle("GET /v1/jobs/{id}", statusHandler)
	mux.Handle("GET /api/v1/jobs/{id}", statusHandler)
	mux.Handle("GET /v1/jobs/{id}/download", downloadHandler)
	mux.Handle("GET /api/v1/jobs/{id}/download", downloadHandler)
	mux.Handle("DELETE /v1/jobs/{id}", deleteHandler)
	mux.Handle("DELETE /api/v1/jobs/{id}", deleteHandler)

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
