package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

func TestMigrateIsIdempotent(t *testing.T) {
	database, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	for i := 0; i < 3; i++ {
		if err := Migrate(context.Background(), database); err != nil {
			t.Fatalf("migration run %d: %v", i+1, err)
		}
	}
	var count int
	if err := database.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 3 {
		t.Fatalf("want 3 applied migrations, got %d", count)
	}

	var tables int
	if err := database.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('api_keys','jobs')`,
	).Scan(&tables); err != nil {
		t.Fatal(err)
	}
	if tables != 2 {
		t.Fatalf("want api_keys and jobs tables, got %d", tables)
	}
}

func TestMigrateReconcilesLegacyAndDriftedSchemas(t *testing.T) {
	// Simulate a DB created with the mid-refactor schema where 0001_init.sql was
	// recorded, api_key_id was NOT NULL, and output_path/profile were missing.
	database, err := Open(filepath.Join(t.TempDir(), "drifted.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	_, err = database.Exec(`
		CREATE TABLE schema_migrations (version TEXT PRIMARY KEY, applied_at TEXT NOT NULL);
		INSERT INTO schema_migrations(version, applied_at) VALUES ('0001_init.sql', '2026-01-01T00:00:00Z');
		CREATE TABLE api_keys (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			key_hash TEXT NOT NULL UNIQUE,
			key_prefix TEXT NOT NULL,
			scopes TEXT NOT NULL DEFAULT 'probe,jobs:write,jobs:read',
			rate_limit_per_min INTEGER NOT NULL DEFAULT 60,
			max_upload_bytes INTEGER NOT NULL DEFAULT 2147483648,
			max_concurrent_jobs INTEGER NOT NULL DEFAULT 1,
			active INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			last_used_at TEXT
		);
		CREATE TABLE jobs (
			id TEXT PRIMARY KEY,
			api_key_id INTEGER NOT NULL REFERENCES api_keys(id),
			operation TEXT NOT NULL DEFAULT '',
			config TEXT NOT NULL DEFAULT '{}',
		bucket TEXT NOT NULL DEFAULT '',
		input_prefix TEXT NOT NULL DEFAULT '',
		input_key TEXT NOT NULL DEFAULT '',
			output_prefix TEXT NOT NULL DEFAULT '',
			callback_url TEXT NOT NULL DEFAULT '',
			callback_id TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL CHECK (status IN ('queued','processing','completed','failed','canceled')),
			progress INTEGER NOT NULL DEFAULT 0,
			options_json TEXT NOT NULL DEFAULT '{}',
			input_size INTEGER NOT NULL,
			input_sha256 TEXT,
			input_duration_ms INTEGER,
			outputs TEXT NOT NULL DEFAULT '[]',
			error_code TEXT,
			error_message TEXT,
			exit_code INTEGER,
			attempts INTEGER NOT NULL DEFAULT 0,
			cancel_requested INTEGER NOT NULL DEFAULT 0,
			worker_id TEXT,
			created_at TEXT NOT NULL,
			started_at TEXT,
			heartbeat_at TEXT,
			finished_at TEXT,
			expires_at TEXT NOT NULL,
			files_deleted_at TEXT,
			idempotency_key TEXT
		);
	`)
	if err != nil {
		t.Fatal(err)
	}

	// Run Migrate twice to prove idempotency on drifted DB.
	for i := 0; i < 2; i++ {
		if err := Migrate(context.Background(), database); err != nil {
			t.Fatalf("migrate run %d: %v", i+1, err)
		}
	}

	// Signed job with APIKeyID=0 (stored as NULL) must insert cleanly without FK failure.
	repo := NewJobs(database)
	now := time.Now().UTC()
	signedJob := &domain.Job{
		ID:          "job_signed_1",
		Operation:   "convert",
		Config:      `{"codec":"h264"}`,
		Bucket:      "incoming",
		InputPrefix: "input",
		InputKey:    "sample.mp4",
		Status:      domain.StatusQueued,
		CreatedAt:   now.Format(time.RFC3339Nano),
		ExpiresAt:   now.Add(time.Hour).Format(time.RFC3339Nano),
	}
	if err := repo.Insert(context.Background(), signedJob); err != nil {
		t.Fatalf("insert signed job after reconcile: %v", err)
	}
	got, err := repo.Get(context.Background(), "job_signed_1")
	if err != nil {
		t.Fatalf("get signed job: %v", err)
	}
	if got.APIKeyID != 0 || got.Bucket != "incoming" {
		t.Fatalf("unexpected job: %+v", got)
	}
}
