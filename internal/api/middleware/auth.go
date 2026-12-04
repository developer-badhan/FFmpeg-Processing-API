package middleware

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
)

type keyCtxKey struct{}

// WithKey stores the authenticated key in the request context.
func WithKey(ctx context.Context, k *auth.Key) context.Context {
	return context.WithValue(ctx, keyCtxKey{}, k)
}

// KeyFrom returns the authenticated key, or nil if the request was not
// authenticated.
func KeyFrom(ctx context.Context) *auth.Key {
	if k, ok := ctx.Value(keyCtxKey{}).(*auth.Key); ok {
		return k
	}
	return nil
}

// Auth enforces Bearer authentication (or X-API-Key fallback) and the scope
// required by a route. It never logs the full key — only its prefix.
func Auth(store *auth.Store, requiredScope string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			full := extractAPIKey(r)
			if full == "" {
				w.Header().Set("WWW-Authenticate", "Bearer")
				httpx.Fail(w, r, http.StatusUnauthorized,
					"unauthorized", "Missing or malformed API key", nil)
				return
			}
			key, err := store.GetByHash(r.Context(), auth.Hash(full))
			if err != nil || !key.Active || !auth.Verify(full, key.KeyHash) {
				w.Header().Set("WWW-Authenticate", "Bearer")
				httpx.Fail(w, r, http.StatusUnauthorized,
					"unauthorized", "Invalid or revoked API key", nil)
				return
			}
			if !auth.HasScope(auth.ParseScopes(key.Scopes), requiredScope) {
				httpx.Fail(w, r, http.StatusForbidden,
					"forbidden", "API key lacks the required scope", nil)
				return
			}

			ctx := WithKey(r.Context(), key)
			ctx = httpx.WithKeyPrefix(ctx, key.KeyPrefix)
			ctx = httpx.WithAPIKey(ctx, key)
			_ = store.TouchLastUsed(ctx, key.ID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

func extractAPIKey(r *http.Request) string {
	if header := strings.TrimSpace(r.Header.Get("Authorization")); header != "" {
		scheme, token, ok := strings.Cut(header, " ")
		if !ok || !strings.EqualFold(strings.TrimSpace(scheme), "Bearer") {
			return ""
		}
		token = strings.TrimSpace(token)
		token = strings.Trim(token, `"'`)
		return token
	}
	if apiKey := strings.TrimSpace(r.Header.Get("X-API-Key")); apiKey != "" {
		return strings.Trim(apiKey, `"'`)
	}
	return ""
}

// RateLimit applies the per-key token bucket. It must run after Auth so the
// key (and its personal limit) is available in the context.
func RateLimit(limiter *auth.Limiter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := KeyFrom(r.Context())
			if key == nil {
				next.ServeHTTP(w, r)
				return
			}
			ok, retry := limiter.Allow(r.Context(), key.ID, key.RateLimitPerMin)
			if !ok {
				seconds := int64((retry + time.Second - 1) / time.Second)
				w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
				httpx.Fail(w, r, http.StatusTooManyRequests,
					"rate_limited", "Too many requests", nil)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
