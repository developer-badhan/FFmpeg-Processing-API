package middleware

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
)

func testStore(t *testing.T) (*auth.Store, *sql.DB) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := db.Migrate(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	return auth.NewStore(database), database
}

func okHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func TestAuthRequiresBearer(t *testing.T) {
	store, _ := testStore(t)
	h := Auth(store, auth.ScopeJobsWrite)(okHandler())

	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("want 401, got %d", w.Code)
	}
	if w.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatal("missing WWW-Authenticate header")
	}
}

func TestAuthValidAndRevoked(t *testing.T) {
	store, _ := testStore(t)
	_, full, err := store.Create(context.Background(), "test", 60, 1, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	key, err := store.GetByHash(context.Background(), auth.Hash(full))
	if err != nil {
		t.Fatal(err)
	}

	h := Auth(store, auth.ScopeJobsWrite)(okHandler())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+full)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("valid key: want 204, got %d", w.Code)
	}
	if KeyFrom(req.Context()) != nil {
		t.Fatal("key should be added to the downstream request context")
	}

	if _, err := store.Revoke(context.Background(), key.KeyPrefix); err != nil {
		t.Fatal(err)
	}
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+full)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key: want 401, got %d", w.Code)
	}
}

func TestAuthScopeDenial(t *testing.T) {
	store, database := testStore(t)
	_, full, err := store.Create(context.Background(), "probe-only", 60, 1, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.Exec(`UPDATE api_keys SET scopes = ?`, auth.ScopeProbe); err != nil {
		t.Fatal(err)
	}

	h := Auth(store, auth.ScopeJobsWrite)(okHandler())
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+full)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("want 403, got %d", w.Code)
	}
}

func TestRateLimitReturns429WithRetryAfter(t *testing.T) {
	store, _ := testStore(t)
	_, fullKey, err := store.Create(context.Background(), "limited", 4, 1, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	limiter := auth.NewLimiter()
	h := Auth(store, auth.ScopeProbe)(RateLimit(limiter)(okHandler()))

	send := func() int {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+fullKey)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code
	}

	// Burst for 4/min is 1, so the first request passes and the second is limited.
	if got := send(); got != http.StatusNoContent {
		t.Fatalf("first request: want 204, got %d", got)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+fullKey)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second request: want 429, got %d", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After header")
	}
}

func TestAuthAcceptsCaseInsensitiveBearerAndXAPIKey(t *testing.T) {
	store, _ := testStore(t)
	_, full, err := store.Create(context.Background(), "postman-compat", 60, 1, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	h := Auth(store, auth.ScopeProbe)(okHandler())

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "bearer  "+full+" ")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusNoContent {
		t.Fatalf("lowercase bearer: want 204, got %d", w.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set("X-API-Key", full)
	w2 := httptest.NewRecorder()
	h.ServeHTTP(w2, req2)
	if w2.Code != http.StatusNoContent {
		t.Fatalf("X-API-Key fallback: want 204, got %d", w2.Code)
	}
}
