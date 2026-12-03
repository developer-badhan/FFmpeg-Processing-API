package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

// Jobs is the durable job queue repository.
type Jobs struct{ db *sql.DB }

// NewJobs returns a repository backed by database.
func NewJobs(database *sql.DB) *Jobs { return &Jobs{db: database} }

const jobColumns = `id, api_key_id, profile, status, progress, options_json,
	input_path, input_size, input_sha256, input_duration_ms,
	output_path, output_size, output_mime, output_sha256, output_name,
	error_code, error_message, exit_code, attempts, cancel_requested, worker_id,
	created_at, started_at, heartbeat_at, finished_at, expires_at`

type scanner interface{ Scan(dest ...any) error }

func scanJob(row scanner) (*domain.Job, error) {
	var j domain.Job
	var status string
	var progress, cancelRequested, attempts int
	var inputSize int64
	var exitCode, inputDurationMS sql.NullInt64
	var inputSHA sql.NullString
	var outputPath, outputMime, outputSHA, outputName, errorCode, errorMessage, workerID sql.NullString
	var outputSize sql.NullInt64
	var startedAt, heartbeatAt, finishedAt sql.NullString

	err := row.Scan(
		&j.ID, &j.APIKeyID, &j.Profile, &status, &progress, &j.OptionsJSON,
		&j.InputPath, &inputSize, &inputSHA, &inputDurationMS,
		&outputPath, &outputSize, &outputMime, &outputSHA, &outputName,
		&errorCode, &errorMessage, &exitCode, &attempts, &cancelRequested, &workerID,
		&j.CreatedAt, &startedAt, &heartbeatAt, &finishedAt, &j.ExpiresAt,
	)
	if err != nil {
		return nil, err
	}
	j.Status = domain.JobStatus(status)
	j.Progress = progress
	j.InputSize = inputSize
	j.InputSHA256 = inputSHA.String
	if inputDurationMS.Valid {
		j.InputDurationMS = inputDurationMS.Int64
	}
	j.OutputPath, j.OutputMIME, j.OutputSHA256 = outputPath.String, outputMime.String, outputSHA.String
	j.OutputName = outputName.String
	if outputSize.Valid {
		j.OutputSize = outputSize.Int64
	}
	j.ErrorCode, j.ErrorMessage = errorCode.String, errorMessage.String
	if exitCode.Valid {
		j.ExitCode = int(exitCode.Int64)
	}
	j.Attempts = attempts
	j.CancelRequested = cancelRequested == 1
	j.WorkerID = workerID.String
	j.StartedAt, j.HeartbeatAt, j.FinishedAt = startedAt.String, heartbeatAt.String, finishedAt.String
	return &j, nil
}

// Insert stores a new queued job. Callers supply the canonical options JSON and
// a relative input path; absolute paths are never persisted.
func (s *Jobs) Insert(ctx context.Context, j *domain.Job) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO jobs (
			id, api_key_id, profile, status, progress, options_json,
			input_path, input_size, input_sha256, input_duration_ms,
			created_at, expires_at, idempotency_key)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.APIKeyID, j.Profile, string(domain.StatusQueued), j.OptionsJSON,
		j.InputPath, j.InputSize, j.InputSHA256, j.InputDurationMS,
		j.CreatedAt, j.ExpiresAt, nil,
	)
	if err != nil {
		return fmt.Errorf("insert job: %w", err)
	}
	return nil
}

// Get returns a job by ID regardless of owner (used by workers).
func (s *Jobs) Get(ctx context.Context, id string) (*domain.Job, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+jobColumns+` FROM jobs WHERE id = ?`, id)
	return scanJob(row)
}

// GetOwned returns a job only if it belongs to keyID. Unknown and unowned jobs
// are intentionally indistinguishable to clients.
func (s *Jobs) GetOwned(ctx context.Context, id string, keyID int64) (*domain.Job, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT `+jobColumns+` FROM jobs WHERE id = ? AND api_key_id = ?`, id, keyID)
	return scanJob(row)
}

// ClaimOne atomically claims the oldest eligible queued job. Per-key
// concurrency is enforced inside the same transaction.
func (s *Jobs) ClaimOne(ctx context.Context, workerID string) (*domain.Job, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	row := tx.QueryRowContext(ctx, `
		UPDATE jobs
		SET status = 'processing', worker_id = ?, started_at = ?,
		    heartbeat_at = ?, attempts = attempts + 1, progress = 0,
		    error_code = NULL, error_message = NULL
		WHERE id = (
			SELECT j.id FROM jobs j
			JOIN api_keys k ON k.id = j.api_key_id
			WHERE j.status = 'queued' AND k.active = 1
			  AND (SELECT COUNT(*) FROM jobs p
			       WHERE p.api_key_id = j.api_key_id
			         AND p.status = 'processing') < k.max_concurrent_jobs
			ORDER BY j.created_at ASC
			LIMIT 1
		)
		AND status = 'queued'
		RETURNING id, api_key_id, profile, options_json, input_path,
		          input_size, input_sha256, input_duration_ms, attempts`,
		workerID, now, now,
	)

	var j domain.Job
	var sha sql.NullString
	var duration sql.NullInt64
	err = row.Scan(&j.ID, &j.APIKeyID, &j.Profile, &j.OptionsJSON,
		&j.InputPath, &j.InputSize, &sha, &duration, &j.Attempts)
	j.InputSHA256 = sha.String
	if duration.Valid {
		j.InputDurationMS = duration.Int64
	}
	if errors.Is(err, sql.ErrNoRows) {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("claim job: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	j.Status = domain.StatusProcessing
	j.WorkerID = workerID
	j.StartedAt, j.HeartbeatAt = now, now
	return &j, nil
}

// UpdateProgress writes progress only from the owning worker.
func (s *Jobs) UpdateProgress(ctx context.Context, id, workerID string, progress int) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET progress = ? WHERE id = ? AND worker_id = ? AND status = 'processing'`,
		progress, id, workerID)
	return err
}

// Heartbeat refreshes the worker liveness timestamp.
func (s *Jobs) Heartbeat(ctx context.Context, id, workerID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET heartbeat_at = ? WHERE id = ? AND worker_id = ? AND status = 'processing'`,
		now, id, workerID)
	return err
}

// MarkCompleted records a successful result.
func (s *Jobs) MarkCompleted(ctx context.Context, id, workerID string, outputPath, outputName, mime, sha string, size int64, retention time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'completed', progress = 100,
		    output_path = ?, output_name = ?, output_mime = ?, output_sha256 = ?,
		    output_size = ?, error_code = NULL, error_message = NULL,
		    worker_id = NULL, finished_at = ?, expires_at = ?
		WHERE id = ? AND worker_id = ? AND status = 'processing'`,
		outputPath, outputName, mime, sha, size,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano),
		id, workerID)
	return err
}

// MarkFailed records a terminal failure with a client-safe code and message.
func (s *Jobs) MarkFailed(ctx context.Context, id, workerID, code, message string, exitCode int, retention time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'failed', error_code = ?, error_message = ?, exit_code = ?,
		    worker_id = NULL, finished_at = ?, expires_at = ?
		WHERE id = ? AND worker_id = ? AND status = 'processing'`,
		code, message, exitCode,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano),
		id, workerID)
	return err
}

// MarkCanceled records a canceled job. workerID may be empty for queued jobs.
func (s *Jobs) MarkCanceled(ctx context.Context, id, workerID string, retention time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'canceled', worker_id = NULL,
		    finished_at = ?, expires_at = ?, progress = 0
		WHERE id = ? AND status IN ('queued','processing')`,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano), id)
	return err
}

// RequestCancel sets the durable cancellation flag for a processing job.
func (s *Jobs) RequestCancel(ctx context.Context, id string, keyID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET cancel_requested = 1
		 WHERE id = ? AND api_key_id = ? AND status = 'processing'`, id, keyID)
	return err
}

// CancelQueued immediately cancels a queued job.
func (s *Jobs) CancelQueued(ctx context.Context, id string, keyID int64, retention time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'canceled', finished_at = ?, expires_at = ?, progress = 0
		WHERE id = ? AND api_key_id = ? AND status = 'queued'`,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano), id, keyID)
	return err
}

// CountForKey returns queued + processing jobs for one key.
func (s *Jobs) CountForKey(ctx context.Context, keyID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM jobs WHERE api_key_id = ? AND status IN ('queued','processing')`,
		keyID).Scan(&n)
	return n, err
}

// CountGlobal returns queued + processing jobs across all keys.
func (s *Jobs) CountGlobal(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM jobs WHERE status IN ('queued','processing')`).Scan(&n)
	return n, err
}

// RecoverStale requeues stale processing jobs with attempts remaining and
// fails those that have exhausted their attempts.
func (s *Jobs) RecoverStale(ctx context.Context, staleBefore time.Time, maxAttempts int, retention time.Duration) error {
	cutoff := staleBefore.UTC().Format(time.RFC3339Nano)
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'queued', worker_id = NULL, started_at = NULL,
		    heartbeat_at = NULL, error_message = 'requeued after stale worker'
		WHERE status = 'processing' AND heartbeat_at < ? AND attempts < ?`,
		cutoff, maxAttempts); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'failed', error_code = 'worker_lost',
		    error_message = 'Processing worker stopped unexpectedly',
		    worker_id = NULL, finished_at = ?, expires_at = ?
		WHERE status = 'processing' AND heartbeat_at < ? AND attempts >= ?`,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano),
		cutoff, maxAttempts)
	return err
}

// RequeueOwned returns a processing job to the queue during graceful shutdown.
func (s *Jobs) RequeueOwned(ctx context.Context, workerID string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'queued', worker_id = NULL,
		    started_at = NULL, heartbeat_at = NULL,
		    error_message = 'interrupted by shutdown'
		WHERE status = 'processing' AND worker_id = ?`, workerID)
	return err
}

// Delete removes a job row.
func (s *Jobs) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id)
	return err
}

// ListExpired returns terminal jobs whose outputs have expired but have not
// yet been swept, plus queued jobs older than the queue TTL.
func (s *Jobs) ListExpired(ctx context.Context, now time.Time) ([]*domain.Job, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+jobColumns+` FROM jobs
		WHERE (status IN ('completed','failed','canceled') AND expires_at < ?
		       AND files_deleted_at IS NULL)
		   OR (status = 'queued' AND created_at < ?)`,
		now.UTC().Format(time.RFC3339Nano),
		now.UTC().Add(-24*time.Hour).Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// ListForCleanup returns terminal jobs older than the row retention window.
func (s *Jobs) ListForCleanup(ctx context.Context, cutoff time.Time) ([]*domain.Job, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+jobColumns+` FROM jobs WHERE status IN ('completed','failed','canceled') AND finished_at < ?`,
		cutoff.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Job
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// MarkFilesDeleted records that a job's output files were removed.
func (s *Jobs) MarkFilesDeleted(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET files_deleted_at = ?, output_path = NULL,
		    output_size = 0, output_name = '' WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}
