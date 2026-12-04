package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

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

	// Read body once (bounded by MaxInputBytes).
	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, a.Config.MaxInputBytes+1))
	if err != nil {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"Could not read request body", nil)
		return
	}
	if int64(len(bodyBytes)) > a.Config.MaxInputBytes {
		httpx.Fail(w, r, http.StatusRequestEntityTooLarge, "file_too_large",
			"Request body exceeds MAX_INPUT_BYTES", nil)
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

	// Parse JSON body (config may be a JSON object or JSON-encoded string).
	var payload struct {
		JobID       string          `json:"job_id"`
		R2Bucket    string          `json:"r2_bucket"`
		R2ObjectKey string          `json:"r2_object_key"`
		Operation   string          `json:"operation"`
		Config      json.RawMessage `json:"config"`
		CallbackURL string          `json:"callback_url,omitempty"`
		CallbackID  string          `json:"callback_id,omitempty"`
	}
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"Invalid JSON payload", nil)
		return
	}

	// Validate required fields.
	if strings.TrimSpace(payload.JobID) == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request", "job_id is required", nil)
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

	// Check idempotency: same job ID already exists -> 200 with existing job.
	if existingJob, err := a.Jobs.Get(r.Context(), payload.JobID); err == nil {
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
		ID:           payload.JobID,
		Operation:    payload.Operation,
		Profile:      operationToProfile(payload.Operation),
		Config:       configStr,
		OptionsJSON:  configStr,
		Bucket:       payload.R2Bucket,
		InputPrefix:  a.Config.InputPrefix,
		InputKey:     payload.R2ObjectKey,
		OutputPrefix: a.Config.OutputPrefix,
		CallbackURL:  payload.CallbackURL,
		CallbackID:   payload.CallbackID,
		Status:       domain.StatusQueued,
		CreatedAt:    now.Format(time.RFC3339Nano),
		ExpiresAt:    now.Add(retention).Format(time.RFC3339Nano),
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
		"video.compress", "audio.convert", "video.trim":
		return true
	default:
		return false
	}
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
