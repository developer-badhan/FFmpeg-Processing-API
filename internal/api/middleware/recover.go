package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"

	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
)

// Recover converts panics into a generic 500 response. Stack traces are logged
// server-side only and never returned to clients.
func Recover(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					logger.Error("panic",
						"request_id", httpx.RequestIDFrom(r.Context()),
						"panic", v,
						"stack", string(debug.Stack()),
					)
					httpx.Fail(w, r, http.StatusInternalServerError,
						"internal_error", "An unexpected error occurred", nil)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
