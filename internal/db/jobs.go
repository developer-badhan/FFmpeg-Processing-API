package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

// Jobs is the durable job queue repository.
type Jobs struct{ db *sql.DB }

// NewJobs returns a repository backed by database.
func NewJobs(database *sql.DB) *Jobs { return &Jobs{db: database} }

// JobColumns lists every column read from the jobs table.
var JobColumns = `id, api_key_id, profile, operation, config, bucket, input_prefix, input_key, input_path,
	output_prefix, output_path, output_size, output_mime, output_sha256, output_name,
	callback_url, callback_id, status, progress, options_json,
	input_size, input_sha256, input_duration_ms,
	probe_duration, probe_codec, probe_width, probe_height, probe_bitrate, probe_audio_streams,
	outputs, error_code, error_message, exit_code, attempts, cancel_requested, worker_id,
	created_at, started_at, heartbeat_at, finished_at, expires_at`

type scanner interface{ Scan(dest ...any) error }

// scanJob scans a *sql.Row or *sql.Rows from the jobs table into a domain.Job.
func scanJob(row scanner) (*domain.Job, error) {
	var j domain.Job
	var apiKeyID sql.NullInt64
	var status string
	var progress, cancelRequested, attempts int
	var inputSize int64
	var inputDurationMS sql.NullInt64
	var inputSHA sql.NullString
	var outputPath, outputMIME, outputSHA, outputName sql.NullString
	var outputSize sql.NullInt64
	var startedAt, heartbeatAt, finishedAt sql.NullString
	var probeDuration sql.NullFloat64
	var probeCodec sql.NullString
	var probeWidth, probeHeight, probeBitRate, probeAudioStreams sql.NullInt64
	var errorCode, errorMessage, workerID sql.NullString
	var exitCode sql.NullInt64
	var outputsStr sql.NullString

	err := row.Scan(
		&j.ID, &apiKeyID, &j.Profile, &j.Operation, &j.Config, &j.Bucket, &j.InputPrefix, &j.InputKey, &j.InputPath,
		&j.OutputPrefix, &outputPath, &outputSize, &outputMIME, &outputSHA, &outputName,
		&j.CallbackURL, &j.CallbackID, &status, &progress, &j.OptionsJSON,
		&inputSize, &inputSHA, &inputDurationMS,
		&probeDuration, &probeCodec, &probeWidth, &probeHeight, &probeBitRate, &probeAudioStreams,
		&outputsStr, &errorCode, &errorMessage, &exitCode, &attempts, &cancelRequested, &workerID,
		&j.CreatedAt, &startedAt, &heartbeatAt, &finishedAt, &j.ExpiresAt,
	)
	if err != nil {
		return nil, err
	}
	if apiKeyID.Valid {
		j.APIKeyID = apiKeyID.Int64
	}
	j.Status = domain.JobStatus(status)
	j.Progress = progress
	j.InputSize = inputSize
	j.InputSHA256 = inputSHA.String
	if inputDurationMS.Valid {
		j.InputDurationMS = inputDurationMS.Int64
	}
	j.OutputPath = outputPath.String
	if outputSize.Valid {
		j.OutputSize = outputSize.Int64
	}
	j.OutputMIME = outputMIME.String
	j.OutputSHA256 = outputSHA.String
	j.OutputName = outputName.String

	if probeDuration.Valid {
		j.ProbeDuration = probeDuration.Float64
	}
	if probeCodec.Valid {
		j.ProbeCodec = probeCodec.String
	}
	if probeWidth.Valid {
		j.ProbeWidth = int(probeWidth.Int64)
	}
	if probeHeight.Valid {
		j.ProbeHeight = int(probeHeight.Int64)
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
	return &j, nil
}

// parseOutputs parses the JSON outputs array into a slice of domain.Output.
func parseOutputs(s string) []domain.Output {
	var out []domain.Output
	if s == "" {
		return out
	}
	if err := json.Unmarshal([]byte(s), &out); err != nil {
		return nil
	}
	return out
}

// Insert stores a new queued job.
func (s *Jobs) Insert(ctx context.Context, j *domain.Job) error {
	var apiKeyID any
	if j.APIKeyID > 0 {
		apiKeyID = j.APIKeyID
	}
	configStr := j.Config
	if configStr == "" {
		configStr = "{}"
	}
	optionsStr := j.OptionsJSON
	if optionsStr == "" {
		optionsStr = "{}"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO jobs (
			id, api_key_id, profile, operation, config, bucket, input_prefix, input_key, input_path,
			output_prefix, callback_url, callback_id, status, progress, options_json,
			input_size, input_sha256, input_duration_ms,
			probe_duration, probe_codec, probe_width, probe_height, probe_bitrate, probe_audio_streams,
			outputs, created_at, expires_at, idempotency_key)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, apiKeyID, j.Profile, j.Operation, configStr, j.Bucket, j.InputPrefix, j.InputKey, j.InputPath,
		j.OutputPrefix, j.CallbackURL, j.CallbackID, string(domain.StatusQueued), j.Progress, optionsStr,
		j.InputSize, j.InputSHA256, j.InputDurationMS,
		j.ProbeDuration, j.ProbeCodec, j.ProbeWidth, j.ProbeHeight, j.ProbeBitRate, j.ProbeAudioStreams,
		"[]",
		j.CreatedAt, j.ExpiresAt, nil,
	)
	if err != nil {
		return fmt.Errorf("insert job: %w", err)
	}
	return nil
}

// Get returns a job by ID regardless of owner.
func (s *Jobs) Get(ctx context.Context, id string) (*domain.Job, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+JobColumns+" FROM jobs WHERE id = ?", id)
	return scanJob(row)
}

// GetOwned returns a job if it belongs to keyID or is an unowned signed job (api_key_id IS NULL).
func (s *Jobs) GetOwned(ctx context.Context, id string, keyID int64) (*domain.Job, error) {
	row := s.db.QueryRowContext(ctx,
		"SELECT "+JobColumns+" FROM jobs WHERE id = ? AND (api_key_id = ? OR api_key_id IS NULL)",
		id, keyID)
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
			WHERE j.status = 'queued' AND (j.api_key_id IS NULL OR j.api_key_id = 0 OR k.active = 1)
			  AND (
					(SELECT COUNT(*) FROM jobs p
					   WHERE COALESCE(p.api_key_id, 0) = COALESCE(j.api_key_id, 0)
					     AND p.status IN ('downloading','probing','processing','uploading'))
					< CASE WHEN j.api_key_id IS NULL OR j.api_key_id = 0 THEN 1
						   ELSE (SELECT k2.max_concurrent_jobs FROM api_keys k2 WHERE k2.id = j.api_key_id)
					  END
				)
			ORDER BY j.created_at ASC
			LIMIT 1
		)
		AND status = 'queued'
		RETURNING `+JobColumns,
		workerID, now, now,
	)

	j, err := scanJob(row)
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
	return j, nil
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
		`UPDATE jobs SET heartbeat_at = ? WHERE id = ? AND worker_id = ? AND status IN ('downloading','probing','processing','uploading')`,
		now, id, workerID)
	return err
}

// MarkCompleted records a successful result (both multi-output JSON and legacy primary output fields).
func (s *Jobs) MarkCompleted(ctx context.Context, id, workerID string, outputs []domain.Output, probe *domain.ProbeResult, retention time.Duration) error {
	now := time.Now().UTC()
	outputJSON, err := json.Marshal(outputs)
	if err != nil {
		outputJSON = []byte("[]")
	}

	var outPath, outMIME, outSHA, outName string
	var outSize int64
	if len(outputs) > 0 {
		outPath = outputs[0].Key
		outSize = outputs[0].SizeBytes
		outMIME = outputs[0].ContentType
		outSHA = outputs[0].ChecksumSHA256
		outName = filepath.Base(outputs[0].Key)
	}

	var probeDur float64
	var probeCodec string
	var probeW, probeH, probeAudio int
	var probeBitrate int64
	if probe != nil {
		probeDur = probe.DurationSeconds
		probeBitrate = probe.BitRate
		probeAudio = probe.Streams.Audio
		if probe.Video != nil {
			probeCodec = probe.Video.Codec
			probeW = probe.Video.Width
			probeH = probe.Video.Height
		} else if probe.Audio != nil {
			probeCodec = probe.Audio.Codec
		}
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'completed', progress = 100,
		    outputs = ?, output_path = ?, output_size = ?, output_mime = ?,
		    output_sha256 = ?, output_name = ?,
		    probe_duration = ?, probe_codec = ?, probe_width = ?, probe_height = ?,
		    probe_bitrate = ?, probe_audio_streams = ?,
		    error_code = NULL, error_message = NULL,
		    worker_id = NULL, finished_at = ?, expires_at = ?
		WHERE id = ? AND worker_id = ? AND status IN ('processing','uploading')`,
		string(outputJSON), outPath, outSize, outMIME, outSHA, outName,
		probeDur, probeCodec, probeW, probeH, probeBitrate, probeAudio,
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
		WHERE id = ? AND worker_id = ? AND status IN ('downloading','probing','processing','uploading')`,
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
		WHERE id = ? AND status IN ('queued','downloading','probing','processing','uploading')`,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano), id)
	return err
}

// RequestCancel sets the durable cancellation flag.
func (s *Jobs) RequestCancel(ctx context.Context, id string, keyID int64) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE jobs SET cancel_requested = 1
		 WHERE id = ? AND (api_key_id = ? OR api_key_id IS NULL) AND status IN ('downloading','probing','processing','uploading')`,
		id, keyID)
	return err
}

// CancelQueued immediately cancels a queued job.
func (s *Jobs) CancelQueued(ctx context.Context, id string, keyID int64, retention time.Duration) error {
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'canceled', finished_at = ?, expires_at = ?, progress = 0
		WHERE id = ? AND (api_key_id = ? OR api_key_id IS NULL) AND status = 'queued'`,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano), id, keyID)
	return err
}

// CountForKey returns queued + active jobs for one key.
func (s *Jobs) CountForKey(ctx context.Context, keyID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM jobs WHERE api_key_id = ? AND status IN ('queued','downloading','probing','processing','uploading')`,
		keyID).Scan(&n)
	return n, err
}

// CountGlobal returns queued + active jobs across all keys.
func (s *Jobs) CountGlobal(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM jobs WHERE status IN ('queued','downloading','probing','processing','uploading')`).Scan(&n)
	return n, err
}

// RecoverStale requeues stale active jobs.
func (s *Jobs) RecoverStale(ctx context.Context, staleBefore time.Time, maxAttempts int, retention time.Duration) error {
	cutoff := staleBefore.UTC().Format(time.RFC3339Nano)
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'queued', worker_id = NULL, started_at = NULL,
		    heartbeat_at = NULL, error_message = 'requeued after stale worker'
		WHERE status IN ('downloading','probing','processing','uploading') AND heartbeat_at < ? AND attempts < ?`,
		cutoff, maxAttempts); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs
		SET status = 'failed', error_code = 'worker_lost',
		    error_message = 'Processing worker stopped unexpectedly',
		    worker_id = NULL, finished_at = ?, expires_at = ?
		WHERE status IN ('downloading','probing','processing','uploading') AND heartbeat_at < ? AND attempts >= ?`,
		now.Format(time.RFC3339Nano), now.Add(retention).Format(time.RFC3339Nano),
		cutoff, maxAttempts)
	return err
}

// RequeueOwned returns active jobs owned by workerID to the queue during graceful shutdown.
func (s *Jobs) RequeueOwned(ctx context.Context, workerID string) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE jobs SET status = 'queued', worker_id = NULL,
		    started_at = NULL, heartbeat_at = NULL,
		    error_message = 'interrupted by shutdown'
		WHERE status IN ('downloading','probing','processing','uploading') AND worker_id = ?`, workerID)
	return err
}

// Delete removes a job row.
func (s *Jobs) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM jobs WHERE id = ?`, id)
	return err
}

// ListExpired returns terminal jobs whose outputs have expired and stale queued jobs.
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
		"SELECT "+JobColumns+" FROM jobs WHERE status IN ('completed','failed','canceled') AND finished_at < ?",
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
		    output_size = 0, output_name = '', outputs = '[]' WHERE id = ?`,
		time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}
