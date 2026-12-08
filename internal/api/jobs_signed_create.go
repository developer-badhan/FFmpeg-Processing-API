package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
)

// handleSignedJobCreate accepts a signed job request from Laravel (or any HTTP
// client) over HTTPS. The request must include:
//   - X-Signature: HMAC-SHA256 hex of (timestamp + "." + raw body)
//   - X-Timestamp: Unix epoch seconds (must be within 5 minutes of server time)
//   - JSON body with: job_id, r2_bucket, r2_object_key, operation, config, callback_url/callback_id
//
// Returns 202 Accepted immediately; processing happens asynchronously.
func (a *App) handleSignedJobCreate(w http.ResponseWriter, r *http.Request) {
	if a.Config.JobSigningSecret == "" {
		httpx.Fail(w, r, http.StatusServiceUnavailable, "signing_unconfigured",
			"JOB_SIGNING_SECRET is not configured", nil)
		return
	}

	// --- Signature verification ---
	sig := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Signature")))
	tsStr := strings.TrimSpace(r.Header.Get("X-Timestamp"))
	if sig == "" || tsStr == "" {
		httpx.Fail(w, r, http.StatusUnauthorized, "unauthorized",
			"X-Signature and X-Timestamp headers are required", nil)
		return
	}
	if len(sig) != 64 || !isLowerHex(sig) {
		httpx.Fail(w, r, http.StatusUnauthorized, "unauthorized",
			"Invalid signature format", nil)
		return
	}

	// Replay protection: timestamp must be within 5 minutes of server time.
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil {
		httpx.Fail(w, r, http.StatusUnauthorized, "unauthorized",
			"Timestamp is invalid", nil)
		return
	}
	delta := time.Since(time.Unix(ts, 0))
	if delta > 5*time.Minute || delta < -5*time.Minute {
		httpx.Fail(w, r, http.StatusUnauthorized, "unauthorized",
			"Signature timestamp is expired or out of window", nil)
		return
	}

	// Read JSON body bounded to 64 KiB before HMAC verification to prevent
	// unauthenticated memory exhaustion.
	const maxSignedBodyBytes = 64 << 10
	r.Body = http.MaxBytesReader(w, r.Body, maxSignedBodyBytes)
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			httpx.Fail(w, r, http.StatusRequestEntityTooLarge, "file_too_large",
				"Request body exceeds 64 KiB limit", nil)
			return
		}
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"Could not read request body", nil)
		return
	}

	// Verify HMAC-SHA256 over: timestamp + "." + raw_body
	mac := hmac.New(sha256.New, []byte(a.Config.JobSigningSecret))
	mac.Write([]byte(tsStr))
	mac.Write([]byte("."))
	mac.Write(bodyBytes)
	computedSig := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(computedSig), []byte(sig)) {
		httpx.Fail(w, r, http.StatusUnauthorized, "unauthorized",
			"Invalid signature", nil)
		return
	}
	if !signedReplayGuard.markSeen(tsStr + ":" + sig) {
		httpx.Fail(w, r, http.StatusUnauthorized, "unauthorized",
			"Replayed signature", nil)
		return
	}

	// Parse JSON body (config may be a JSON object or JSON-encoded string).
	var payload struct {
		JobID            string          `json:"job_id"`
		R2Bucket         string          `json:"r2_bucket"`
		R2ObjectKey      string          `json:"r2_object_key"`
		Operation        string          `json:"operation"`
		Config           json.RawMessage `json:"config"`
		OutputPathPrefix string          `json:"output_path_prefix,omitempty"`
		CallbackURL      string          `json:"callback_url,omitempty"`
		CallbackID       string          `json:"callback_id,omitempty"`
	}
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"Invalid JSON payload", nil)
		return
	}

	// Validate required fields.
	if !validSignedJobID.MatchString(payload.JobID) {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"job_id must be 1-64 characters of [A-Za-z0-9_-]", nil)
		return
	}
	if strings.TrimSpace(payload.R2Bucket) == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request", "r2_bucket is required", nil)
		return
	}
	if strings.TrimSpace(payload.R2ObjectKey) == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request", "r2_object_key is required", nil)
		return
	}
	if strings.TrimSpace(payload.Operation) == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request", "operation is required", nil)
		return
	}

	// Validate object key (no "..", no absolute paths).
	if strings.Contains(payload.R2ObjectKey, "..") || strings.HasPrefix(payload.R2ObjectKey, "/") {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"r2_object_key must be a relative key without '..'", nil)
		return
	}

	// Validate the optional output path prefix (relative storage prefix the
	// outputs are published under instead of the job ID, e.g. a song UUID
	// for Musix re-processing stability).
	payload.OutputPathPrefix = strings.TrimSpace(payload.OutputPathPrefix)
	if payload.OutputPathPrefix != "" && !validOutputPathPrefix(payload.OutputPathPrefix) {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"output_path_prefix must be a relative prefix without '..' or leading '/'", nil)
		return
	}

	// Validate operation / profile is whitelisted.
	if !isAllowedOperation(payload.Operation) {
		httpx.Fail(w, r, http.StatusUnsupportedMediaType, "unsupported_media",
			"operation is not whitelisted", nil)
		return
	}

	// Validate callback URL against allowlist when provided.
	if payload.CallbackURL != "" && !isAllowedCallbackURL(payload.CallbackURL, a.Config.CallbackHostAllowlist) {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"callback_url host is not in CALLBACK_HOST_ALLOWLIST", nil)
		return
	}

	configStr := normalizeConfigJSON(payload.Config)

	// Check idempotency: same job ID already exists -> 200 with existing job (or 409 on mismatch).
	if existingJob, err := a.Jobs.Get(r.Context(), payload.JobID); err == nil {
		if existingJob.Bucket != payload.R2Bucket || existingJob.InputKey != payload.R2ObjectKey || existingJob.Operation != payload.Operation || existingJob.OutputRelPrefix != payload.OutputPathPrefix {
			httpx.Fail(w, r, http.StatusConflict, "conflict",
				"Job ID already exists with a different payload", nil)
			return
		}
		a.Logger.Info("job_idempotent", "job_id", payload.JobID)
		statusURL := a.Config.PublicBaseURL + "/v1/jobs/" + existingJob.ID
		httpx.Success(w, http.StatusOK, map[string]any{
			"job_id":     existingJob.ID,
			"status":     string(existingJob.Status),
			"operation":  existingJob.Operation,
			"progress":   existingJob.Progress,
			"created_at": existingJob.CreatedAt,
			"status_url": statusURL,
		})
		return
	}

	retention := time.Duration(a.Config.JobOutputRetentionHours) * time.Hour
	now := time.Now().UTC()
	job := &domain.Job{
		ID:              payload.JobID,
		Operation:       payload.Operation,
		Profile:         operationToProfile(payload.Operation),
		Config:          configStr,
		OptionsJSON:     configStr,
		Bucket:          payload.R2Bucket,
		InputPrefix:     a.Config.InputPrefix,
		InputKey:        payload.R2ObjectKey,
		OutputPrefix:    a.Config.OutputPrefix,
		OutputRelPrefix: payload.OutputPathPrefix,
		CallbackURL:     payload.CallbackURL,
		CallbackID:      payload.CallbackID,
		Status:          domain.StatusQueued,
		CreatedAt:       db.FormatTime(now),
		ExpiresAt:       db.FormatTime(now.Add(retention)),
	}
	if err := a.Jobs.Insert(r.Context(), job); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "idempotency") {
			httpx.Fail(w, r, http.StatusConflict, "conflict",
				"Job ID already exists", nil)
			return
		}
		a.Logger.Error("insert_job_failed", "job_id", job.ID, "error", err)
		httpx.Fail(w, r, http.StatusInternalServerError, "internal_error",
			"Could not enqueue job", nil)
		return
	}

	a.Logger.Info("job_queued_signed",
		"request_id", httpx.RequestIDFrom(r.Context()),
		"job_id", job.ID, "operation", job.Operation,
		"bucket", job.Bucket, "key", job.InputKey)

	statusURL := a.Config.PublicBaseURL + "/v1/jobs/" + job.ID
	w.Header().Set("Location", "/v1/jobs/"+job.ID)
	httpx.Success(w, http.StatusAccepted, map[string]any{
		"job_id":     job.ID,
		"status":     string(job.Status),
		"operation":  job.Operation,
		"created_at": job.CreatedAt,
		"status_url": statusURL,
	})
}

func isAllowedOperation(op string) bool {
	switch op {
	case "convert", "extract-audio", "thumbnail", "split",
		"video.compress", "audio.convert", "video.trim", "audio.hls":
		return true
	default:
		return false
	}
}

var validOutputPathPrefixRe = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

// validOutputPathPrefix accepts a relative slash-separated key prefix with
// no empty, "." or ".." segments.
func validOutputPathPrefix(p string) bool {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") {
		return false
	}
	if !validOutputPathPrefixRe.MatchString(p) {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func operationToProfile(op string) string {
	switch op {
	case "convert":
		return "video.compress"
	case "extract-audio":
		return "audio.convert"
	case "split":
		return "video.trim"
	default:
		return op
	}
}

func normalizeConfigJSON(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "{}"
	}
	if strings.HasPrefix(trimmed, `"`) {
		var unquoted string
		if err := json.Unmarshal(raw, &unquoted); err == nil && strings.TrimSpace(unquoted) != "" {
			return unquoted
		}
	}
	return trimmed
}

var validSignedJobID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type replayCache struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

var signedReplayGuard = &replayCache{seen: make(map[string]time.Time)}

func (c *replayCache) markSeen(key string) bool {
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.seen) > 4096 {
		for k, exp := range c.seen {
			if now.After(exp) {
				delete(c.seen, k)
			}
		}
	}
	if exp, ok := c.seen[key]; ok && now.Before(exp) {
		return false
	}
	c.seen[key] = now.Add(10 * time.Minute)
	return true
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func isAllowedCallbackURL(rawURL, allowlist string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, allowed := range strings.Split(allowlist, ",") {
		allowed = strings.ToLower(strings.TrimSpace(allowed))
		if allowed != "" && host == allowed {
			return true
		}
	}
	return false
}
