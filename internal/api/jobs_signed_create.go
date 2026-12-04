package api

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/domain"
	"github.com/developer-badhan/ffmpeg-api/internal/httpx"
)

// handleSignedJobCreate accepts a signed job request from Laravel over HTTPS.
// The request must include:
//   - X-Signature: HMAC-SHA256 hex of (timestamp + "." + raw body)
//   - X-Timestamp: Unix epoch seconds (must be within 5 minutes)
//   - JSON body with: job_id, r2_bucket, r2_object_key, operation, callback_url_or_id, operation config
//
// Returns 202 Accepted immediately; processing happens asynchronously.
func (a *App) handleSignedJobCreate(w http.ResponseWriter, r *http.Request) {
	// --- Signature verification ---
	sig := r.Header.Get("X-Signature")
	tsStr := r.Header.Get("X-Timestamp")
	if sig == "" || tsStr == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "missing_signature",
			"X-Signature and X-Timestamp headers are required", nil)
		return
	}

	// Replay protection: timestamp must be within 5 minutes
	ts, err := strconv.ParseInt(tsStr, 10, 64)
	if err != nil || time.Since(time.Unix(ts, 0)) > 5*time.Minute {
		httpx.Fail(w, r, http.StatusBadRequest, "signature_expired",
			"Timestamp is expired or invalid", nil)
		return
	}

	// Read the body once (we already read it for signature calc, but re-read limited)
	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, a.Config.MaxInputBytes))
	if err != nil {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_request",
			"Could not read request body", nil)
		return
	}

	// Verify HMAC
	expectedSig := hmac.New(sha256.New, []byte(a.Config.JobSigningSecret))
	expectedSig.Write(bodyBytes)
	computedSig := hex.EncodeToString(expectedSig.Sum(nil))
	if !hmac.Equal([]byte(computedSig), []byte(sig)) {
		httpx.Fail(w, r, http.StatusBadRequest, "bad_signature",
			"Invalid signature", nil)
		return
	}

	// Parse JSON body
	var payload struct {
		JobID       string `json:"job_id"`
		R2Bucket    string `json:"r2_bucket"`
		R2ObjectKey string `json:"r2_object_key"`
		Operation   string `json:"operation"`
		Config      string `json:"config"` // JSON string of operation-specific options
		CallbackURL string `json:"callback_url,omitempty"`
		CallbackID  string `json:"callback_id,omitempty"` // optional identifier resolved through allowlist
	}
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_json",
			"Invalid JSON payload", nil)
		return
	}

	// Validate required fields
	if payload.JobID == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "missing_job_id",
			"job_id is required", nil)
		return
	}
	if payload.R2Bucket == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "missing_bucket",
			"r2_bucket is required", nil)
		return
	}
	if payload.R2ObjectKey == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "missing_object_key",
			"r2_object_key is required", nil)
		return
	}
	if payload.Operation == "" {
		httpx.Fail(w, r, http.StatusBadRequest, "missing_operation",
			"operation is required", nil)
		return
	}

	// Validate object key (no "..", no absolute paths)
	if strings.Contains(payload.R2ObjectKey, "..") {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_object_key",
			"object key contains ..", nil)
		return
	}
	if strings.HasPrefix(payload.R2ObjectKey, "/") {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_object_key",
			"object key must not be absolute", nil)
		return
	}

	// Validate operation is whitelisted
	validOperations := []string{"convert", "extract-audio", "thumbnail", "split"}
	opOK := false
	for _, op := range validOperations {
		if op == payload.Operation {
			opOK = true
			break
		}
	}
	if !opOK {
		httpx.Fail(w, r, http.StatusBadRequest, "invalid_operation",
			"operation not whitelisted", nil)
		return
	}

	// Check idempotency: same job ID already exists -> 200 with existing job
	// (Laravel should not resend the same job, but we avoid double-processing.)
	var existingJob *domain.Job
	existingJob, err = a.Jobs.Get(r.Context(), payload.JobID)
	if err == nil {
		a.Logger.Info("job_idempotent", "job_id", payload.JobID)
		statusURL := a.Config.PublicBaseURL + "/v1/jobs/" + existingJob.ID
		httpx.Success(w, http.StatusOK, map[string]any{
			"job_id":     existingJob.ID,
			"status":     string(existingJob.Status),
			"progress":   existingJob.Progress,
			"created_at": existingJob.CreatedAt,
			"status_url": statusURL,
		})
		return
	}

	// Persist the job
	retention := time.Duration(a.Config.JobOutputRetentionHours) * time.Hour
	now := time.Now().UTC()
	job := &domain.Job{
		ID:                payload.JobID,
		Operation:         payload.Operation,
		Config:            payload.Config,
		InputBucket:       payload.R2Bucket,
		InputKey:          payload.R2ObjectKey,
		OutputPrefix:      a.Config.OutputPrefix,
		CallbackURL:       payload.CallbackURL,
		CallbackID:        payload.CallbackID,
		Status:            domain.StatusQueued,
		Progress:          0,
		OptionsJSON:       "", // will be filled by profile validation later
		InputSize:         0,
		InputSHA256:       "",
		InputDurationMS:   0,
		ProbeDuration:     0,
		ProbeCodec:        "",
		ProbeWidth:        0,
		ProbeHeight:       0,
		ProbeBitRate:      0,
		ProbeAudioStreams: 0,
		Outputs:           nil,
		ErrorCode:         "",
		ErrorMessage:      "",
		Attempts:          0,
		CancelRequested:   false,
		WorkerID:          "",
		CreatedAt:         now.Format(time.RFC3339Nano),
		ExpiresAt:         now.Add(retention).Format(time.RFC3339Nano),
	}
	if err := a.Jobs.Insert(r.Context(), job); err != nil {
		// Check for conflict: same ID with different payload
		if strings.Contains(err.Error(), "idempotency") {
			httpx.Fail(w, r, http.StatusConflict, "conflict",
				"Job ID already exists with a different payload", nil)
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
		"bucket", job.InputBucket, "key", job.InputKey)

	statusURL := a.Config.PublicBaseURL + "/v1/jobs/" + job.ID
	httpx.Success(w, http.StatusAccepted, map[string]any{
		"job_id":     job.ID,
		"status":     string(job.Status),
		"operation":  job.Operation,
		"created_at": job.CreatedAt,
		"status_url": statusURL,
	})
}
