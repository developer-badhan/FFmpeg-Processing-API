package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

// Jobs is the durable job queue repository.
type Jobs struct{ db *sql.DB }

// NewJobs returns a repository backed by database.
func NewJobs(database *sql.DB) *Jobs { return &Jobs{db: database} }

// JobColumns lists the columns read from the jobs table.
var JobColumns = `id, api_key_id, operation, config, input_bucket, input_key, output_prefix,
	callback_url, callback_id, status, progress, options_json,
	input_size, input_sha256, input_duration_ms,
	probe_duration, probe_codec, probe_width, probe_height, probe_bitrate, probe_audio_streams,
	outputs, error_code, error_message, exit_code, attempts, cancel_requested, worker_id,
	created_at, started_at, heartbeat_at, finished_at, expires_at`

// scanJob scans a sql.Row from the jobs table into a domain.Job.
func scanJob(row *sql.Row) (*domain.Job, error) {
	var j domain.Job
	var status string
	var progress, cancelRequested, attempts int
	var inputSize int64
	var inputDurationMS sql.NullInt64
	var inputSHA sql.NullString
	var startedAt, heartbeatAt, finishedAt sql.NullString
	var probeDuration sql.NullFloat64
	var probeCodec, probeWidthStr, probeHeightStr sql.NullString
	var probeBitRate sql.NullInt64
	var probeAudioStreams sql.NullInt64
	var errorCode, errorMessage, workerID sql.NullString
	var exitCode sql.NullInt64
	var outputsStr sql.NullString

	err := row.Scan(
		&j.ID, &j.Operation, &j.Config, &j.InputBucket, &j.InputKey,
		&j.OutputPrefix, &j.CallbackURL, &j.CallbackID,
		&status, &progress, &j.OptionsJSON,
		&inputSize, &inputSHA, &inputDurationMS,
		&probeDuration, &probeCodec, &probeWidthStr, &probeHeightStr, &probeBitRate, &probeAudioStreams,
		&outputsStr, &errorCode, &errorMessage, &exitCode, &attempts, &cancelRequested, &workerID,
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
	// probe metadata
	if probeDuration.Valid {
		j.ProbeDuration = probeDuration.Float64
	}
	if probeCodec.Valid {
		j.ProbeCodec = probeCodec.String
	}
	if probeWidthStr.Valid {
		var w int
		fmt.Sscanf(probeWidthStr.String, "%d", &w)
		j.ProbeWidth = w
	}
	if probeHeightStr.Valid {
		var h int
		fmt.Sscanf(probeHeightStr.String, "%d", &h)
		j.ProbeHeight = h
	}
	if probeBitRate.Valid {
		j.ProbeBitRate = probeBitRate.Int64
	}
	if probeAudioStreams.Valid {
		j.ProbeAudioStreams = int(probeAudioStreams.Int64)
	}
	// outputs
	j.Outputs = parseOutputs(outputsStr.String)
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

// parseOutputs parses the JSON outputs array into a slice of domain.Output.
func parseOutputs(s string) []domain.Output {
	var out []domain.Output
	if s == "" {
		return out
	}
	var arr []map[string]any
	if err := json.Unmarshal([]byte(s), &arr); err != nil {
		return out
	}
	for _, m := range arr {
		key, _ := m["key"].(string)
		sizeBytes, _ := m["size_bytes"].(float64)
		contentType, _ := m["content_type"].(string)
		checksumSHA256, _ := m["checksum_sha256"].(string)
		out = append(out, domain.Output{
			Key:              key,
			SizeBytes:        int64(sizeBytes),
			ContentType:      contentType,
			ChecksumSHA256:   checksumSHA256,
		})
	}
	return out
}

// Insert stores a new queued job.
func (s *Jobs) Insert(ctx context.Context, j *domain.Job) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO jobs (
			id, api_key_id, operation, config, input_bucket, input_key, output_prefix,
			callback_url, callback_id, status, progress, options_json,
			input_size, input_sha256, input_duration_ms,
			probe_duration, probe_codec, probe_width, probe_height, probe_bitrate, probe_audio_streams,
			outputs, created_at, expires_at, idempotency_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.APIKeyID, j.Operation, j.Config, j.InputBucket, j.InputKey, j.OutputPrefix,
		j.CallbackURL, j.CallbackID, string(domain.StatusQueued), j.Progress, j.OptionsJSON,
		j.InputSize, j.InputSHA256, j.InputDurationMS,
		j.ProbeDuration, j.ProbeCodec, j.ProbeWidth, j.ProbeHeight, j.ProbeBitRate, j.ProbeAudioStreams,
		[]byte("[]"),
		j.CreatedAt, j.ExpiresAt, nil,
	)
	if err != nil {
		return fmt.Errorf("insert job: %w", err)
	}
	return nil
}

// Get returns a job by ID regardless of owner.
func (s *Jobs) Get(ctx context.Context, id string) (*domain.Job, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+strings.Replace(JobColumns, ",", ",", -1)+" FROM jobs WHERE id = ?", id)
	return scanJob(row)
}

// GetOwned returns a job only if it belongs to keyID.
func (s *Jobs) GetOwned(ctx context.Context, id string, keyID int64) (*domain.Job, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+strings.Replace(JobColumns, ",", ",", -1)+" FROM jobs WHERE id = ? AND api_key_id = ?", id, keyID)
	return scanJob(row)
}

// ClaimOne atomically claims the oldest eligible queued job.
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
			LEFT JOIN api_keys k ON k.id = j.api_key_id
			WHERE j.status = 'queued' AND (k.active = 1 OR j.api_key_id = 0)
			  AND (
					(SELECT COUNT(*) FROM jobs p
					   WHERE p.api_key_id = j.api_key_id
					     AND p.status = 'processing')
					< CASE WHEN j.api_key_id = 0 THEN 1
						   ELSE (SELECT k2.max_concurrent_jobs FROM api_keys k2 WHERE k2.id = j.api_key_id)
					  END
				)
			ORDER BY j.created_at ASC
		LIMIT 1
	)
	AND status = 'queued'
	RETURNING id, api_key_id, operation, config, input_bucket, input_key, output_prefix,
		callback_url, callback_id, status, progress, options_json, input_size,
		input_sha256, input_duration_ms,
		probe_duration, probe_codec, probe_width, probe_height, probe_bitrate, probe_audio_streams,
		outputs, error_code, error_message, exit_code, attempts`,
		workerID, now,
	)

	var j domain.Job
	var sha sql.NullString
	var duration sql.NullInt64
	err = row.Scan(&j.ID, &j.Operation, &j.Config, &j.InputBucket, &j.InputKey,
		&j.OutputPrefix, &j.CallbackURL, &j.CallbackID,
		&j.Status, &j.Progress, &j.OptionsJSON,
		&j.InputSize, &sha, &duration, &j.ProbeDuration, &j.ProbeCodec,
		&j.ProbeWidth, &j.ProbeHeight, &j.ProbeBitRate, &j.ProbeAudioStreams,
		&j.Outputs, &j.ErrorCode, &j.ErrorMessage, &j.ExitCode, &j.Attempts)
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
func (s *Jobs) MarkCompleted(ctx context.Context, id, workerID string, outputs []domain.Output, probe *domain.ProbeResult, retention time.Duration) error {
	now := time.Now().UTC()
	outputJSON, err := json.Marshal(outputs)
	if err != nil {
		outputJSON = []byte("[]")
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'completed', progress = 100,
		    outputs = ?, error_code = NULL, error_message = NULL,
		    worker_id = NULL, finished_at = ?, expires_at = ?
		WHERE id = ? AND worker_id = ? AND status = 'processing'`,
		string(outputJSON),
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano),
		id, workerID)
	return err
}

// MarkFailed records a terminal failure.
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

// MarkCanceled records a canceled job.
func (s *Jobs) MarkCanceled(ctx context.Context, id, workerID string, retention time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'canceled', worker_id = NULL,
		    finished_at = ?, expires_at = ?, progress = 0
		WHERE id = ? AND status IN ('queued','processing')`,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano), id)
	return err
}

// RequestCancel sets the durable cancellation flag.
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

// RecoverStale requeues stale processing jobs.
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

// ListExpired returns terminal jobs whose outputs have expired.
func (s *Jobs) ListExpired(ctx context.Context, now time.Time) ([]*domain.Job, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+JobColumns+` FROM jobs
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
		var j domain.Job
		var status string
		var progress, cancelRequested, attempts int
		var inputSize int64
		var inputDurationMS sql.NullInt64
		var inputSHA sql.NullString
		var startedAt, heartbeatAt, finishedAt sql.NullString
		var probeDuration sql.NullFloat64
		var probeCodec, probeWidthStr, probeHeightStr sql.NullString
		var probeBitRate sql.NullInt64
		var probeAudioStreams sql.NullInt64
		var errorCode, errorMessage, workerID sql.NullString
		var exitCode sql.NullInt64
		var outputsStr sql.NullString

		err = rows.Scan(
			&j.ID, &j.Operation, &j.Config, &j.InputBucket, &j.InputKey,
			&j.OutputPrefix, &j.CallbackURL, &j.CallbackID,
			&status, &progress, &j.OptionsJSON,
			&inputSize, &inputSHA, &inputDurationMS,
			&probeDuration, &probeCodec, &probeWidthStr, &probeHeightStr, &probeBitRate, &probeAudioStreams,
			&outputsStr, &errorCode, &errorMessage, &exitCode, &attempts, &cancelRequested, &workerID,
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
		if probeDuration.Valid {
			j.ProbeDuration = probeDuration.Float64
		}
		if probeCodec.Valid {
			j.ProbeCodec = probeCodec.String
		}
		if probeWidthStr.Valid {
			var w int
			fmt.Sscanf(probeWidthStr.String, "%d", &w)
			j.ProbeWidth = w
		}
		if probeHeightStr.Valid {
			var h int
			fmt.Sscanf(probeHeightStr.String, "%d", &h)
			j.ProbeHeight = h
		}
		if probeBitRate.Valid {
			j.ProbeBitRate = probeBitRate.Int64
		}
		if probeAudioStreams.Valid {
			j.ProbeAudioStreams = int(probeAudioStreams.Int64)
		}
		j.Outputs = parseOutputs(outputsStr.String)
		j.ErrorCode, j.ErrorMessage = errorCode.String, errorMessage.String
		if exitCode.Valid {
			j.ExitCode = int(exitCode.Int64)
		}
		j.Attempts = attempts
		j.CancelRequested = cancelRequested == 1
		j.WorkerID = workerID.String
		j.StartedAt, j.HeartbeatAt, j.FinishedAt = startedAt.String, heartbeatAt.String, finishedAt.String
		out = append(out, &j)
	}
	return out, rows.Err()
}

// ListForCleanup returns terminal jobs older than the row retention window.
func (s *Jobs) ListForCleanup(ctx context.Context, cutoff time.Time) ([]*domain.Job, error) {
	rows, err := s.db.QueryContext(ctx,
		"SELECT "+JobColumns+" FROM jobs WHERE status IN ('completed','failed','canceled') AND finished_at < ?",
		cutoff.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.Job
	for rows.Next() {
		var j domain.Job
		var status string
		var progress, cancelRequested, attempts int
		var inputSize int64
		var inputDurationMS sql.NullInt64
		var inputSHA sql.NullString
		var startedAt, heartbeatAt, finishedAt sql.NullString
		var probeDuration sql.NullFloat64
		var probeCodec, probeWidthStr, probeHeightStr sql.NullString
		var probeBitRate sql.NullInt64
		var probeAudioStreams sql.NullInt64
		var errorCode, errorMessage, workerID sql.NullString
		var exitCode sql.NullInt64
		var outputsStr sql.NullString

		err = rows.Scan(
			&j.ID, &j.Operation, &j.Config, &j.InputBucket, &j.InputKey,
			&j.OutputPrefix, &j.CallbackURL, &j.CallbackID,
			&status, &progress, &j.OptionsJSON,
			&inputSize, &inputSHA, &inputDurationMS,
			&probeDuration, &probeCodec, &probeWidthStr, &probeHeightStr, &probeBitRate, &probeAudioStreams,
			&outputsStr, &errorCode, &errorMessage, &exitCode, &attempts, &cancelRequested, &workerID,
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
		if probeDuration.Valid {
			j.ProbeDuration = probeDuration.Float64
		}
		if probeCodec.Valid {
			j.ProbeCodec = probeCodec.String
		}
		if probeWidthStr.Valid {
			var w int
			fmt.Sscanf(probeWidthStr.String, "%d", &w)
			j.ProbeWidth = w
		}
		if probeHeightStr.Valid {
			var h int
			fmt.Sscanf(probeHeightStr.String, "%d", &h)
			j.ProbeHeight = h
		}
		if probeBitRate.Valid {
			j.ProbeBitRate = probeBitRate.Int64
		}
		if probeAudioStreams.Valid {
			j.ProbeAudioStreams = int(probeAudioStreams.Int64)
		}
		j.Outputs = parseOutputs(outputsStr.String)
		j.ErrorCode, j.ErrorMessage = errorCode.String, errorMessage.String
		if exitCode.Valid {
			j.ExitCode = int(exitCode.Int64)
		}
		j.Attempts = attempts
		j.CancelRequested = cancelRequested == 1
		j.WorkerID = workerID.String
		j.StartedAt, j.HeartbeatAt, j.FinishedAt = startedAt.String, heartbeatAt.String, finishedAt.String
		out = append(out, &j)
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