// Package middleware contains the HTTP middleware chain used by the API.
package middleware

import (
	"net/http"

	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
)

// RequestID accepts a sane X-Request-ID from the client (or reverse proxy) and
// otherwise generates one. It echoes the value in the response header and adds
// it to the request context for logging and error envelopes.
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if !httpx.IsSafeRequestID(id) {
			id = httpx.NewRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		next.ServeHTTP(w, r.WithContext(httpx.WithRequestID(r.Context(), id)))
	})
}
