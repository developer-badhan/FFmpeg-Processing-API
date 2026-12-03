package auth

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// Key is an API-key row. KeyHash is never exposed by the CLI or API.
type Key struct {
	ID                int64
	Name              string
	KeyHash           string
	KeyPrefix         string
	Scopes            string
	RateLimitPerMin   int
	MaxUploadBytes    int64
	MaxConcurrentJobs int
	Active            bool
	CreatedAt         string
	LastUsedAt        sql.NullString
}

// Store provides the database operations for API keys.
type Store struct{ db *sql.DB }

// NewStore returns a key store backed by database.
func NewStore(database *sql.DB) *Store { return &Store{db: database} }

// Create inserts a new active key and returns the row plus the full secret,
// which is shown to the operator exactly once.
func (s *Store) Create(ctx context.Context, name string, rateLimit, maxConcurrent int, maxUploadBytes int64) (*Key, string, error) {
	full, hash, prefix, err := Generate()
	if err != nil {
		return nil, "", err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO api_keys
			(name, key_hash, key_prefix, scopes, rate_limit_per_min,
			 max_upload_bytes, max_concurrent_jobs, active, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		name, hash, prefix, JoinScopes(DefaultScopes), rateLimit,
		maxUploadBytes, maxConcurrent, now,
	)
	if err != nil {
		return nil, "", fmt.Errorf("insert api key: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, "", fmt.Errorf("read api key id: %w", err)
	}
	return &Key{
		ID: id, Name: name, KeyHash: hash, KeyPrefix: prefix,
		Scopes: JoinScopes(DefaultScopes), RateLimitPerMin: rateLimit,
		MaxUploadBytes: maxUploadBytes, MaxConcurrentJobs: maxConcurrent,
		Active: true, CreatedAt: now,
	}, full, nil
}

// GetByHash looks up an active key by the SHA-256 of the presented secret.
func (s *Store) GetByHash(ctx context.Context, hash string) (*Key, error) {
	var k Key
	var active int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, key_hash, key_prefix, scopes, rate_limit_per_min,
		       max_upload_bytes, max_concurrent_jobs, active, created_at, last_used_at
		FROM api_keys WHERE key_hash = ?`, hash,
	).Scan(&k.ID, &k.Name, &k.KeyHash, &k.KeyPrefix, &k.Scopes,
		&k.RateLimitPerMin, &k.MaxUploadBytes, &k.MaxConcurrentJobs,
		&active, &k.CreatedAt, &k.LastUsedAt)
	if err != nil {
		return nil, err
	}
	k.Active = active == 1
	return &k, nil
}

// List returns all keys, oldest first.
func (s *Store) List(ctx context.Context) ([]Key, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, key_prefix, scopes, rate_limit_per_min,
		       max_upload_bytes, max_concurrent_jobs, active, created_at, last_used_at
		FROM api_keys ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []Key
	for rows.Next() {
		var k Key
		var active int
		if err := rows.Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.Scopes,
			&k.RateLimitPerMin, &k.MaxUploadBytes, &k.MaxConcurrentJobs,
			&active, &k.CreatedAt, &k.LastUsedAt); err != nil {
			return nil, err
		}
		k.Active = active == 1
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// Revoke deactivates a key by its display prefix. It returns false if no key
// matched.
func (s *Store) Revoke(ctx context.Context, prefix string) (bool, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE api_keys SET active = 0 WHERE key_prefix = ? AND active = 1`, prefix)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TouchLastUsed records usage at most once per minute per key to avoid write
// amplification on every request.
func (s *Store) TouchLastUsed(ctx context.Context, id int64) error {
	now := time.Now().UTC()
	cutoff := now.Add(-time.Minute).Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		UPDATE api_keys SET last_used_at = ?
		WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`,
		now.Format(time.RFC3339Nano), id, cutoff)
	return err
}
