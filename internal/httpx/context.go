package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
)

type ctxKey int

const (
	ctxKeyRequestID ctxKey = iota
	ctxKeyAPIKey
	ctxKeyKeyPrefix
)

var safeRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// WithRequestID stores a request ID in the context.
func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, ctxKeyRequestID, id)
}

// RequestIDFrom retrieves the request ID, or an empty string if absent.
func RequestIDFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyRequestID).(string); ok {
		return v
	}
	return ""
}

// NewRequestID generates a req_ prefixed random identifier.
func NewRequestID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "req_" + hex.EncodeToString(b)
}

// IsSafeRequestID reports whether a client-supplied request ID may be trusted.
func IsSafeRequestID(v string) bool { return safeRequestID.MatchString(v) }

// WithAPIKey stores the authenticated key record in the context.
func WithAPIKey(ctx context.Context, key any) context.Context {
	return context.WithValue(ctx, ctxKeyAPIKey, key)
}

// APIKeyFrom retrieves the authenticated key record.
func APIKeyFrom(ctx context.Context) any { return ctx.Value(ctxKeyAPIKey) }

// WithKeyPrefix stores the authenticated key prefix for logging.
func WithKeyPrefix(ctx context.Context, prefix string) context.Context {
	return context.WithValue(ctx, ctxKeyKeyPrefix, prefix)
}

// KeyPrefixFrom retrieves the authenticated key prefix (never the full key).
func KeyPrefixFrom(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKeyKeyPrefix).(string); ok {
		return v
	}
	return ""
}
