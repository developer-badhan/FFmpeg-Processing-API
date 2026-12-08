package db

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"sort"
	"strings"
	"time"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrate applies all embedded migrations in lexical order, recording each in
// schema_migrations inside the same transaction, and then idempotently
// reconciles any legacy or drifted schema columns/constraints.
func Migrate(ctx context.Context, database *sql.DB) error {
	if _, err := database.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    TEXT PRIMARY KEY,
			applied_at TEXT NOT NULL
		)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		var applied int
		if err := database.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, name,
		).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %s: %w", name, err)
		}
		if applied > 0 {
			continue
		}

		body, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		tx, err := database.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations(version, applied_at) VALUES (?, ?)`,
			name, time.Now().UTC().Format(time.RFC3339Nano),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %s: %w", name, err)
		}
	}

	if err := reconcileJobsSchema(ctx, database); err != nil {
		return fmt.Errorf("reconcile schema: %w", err)
	}
	return nil
}

type columnSpec struct {
	name string
	def  string
}

var canonicalJobsColumns = []columnSpec{
	{"id", "TEXT PRIMARY KEY"},
	{"api_key_id", "INTEGER REFERENCES api_keys(id)"},
	{"profile", "TEXT NOT NULL DEFAULT ''"},
	{"operation", "TEXT NOT NULL DEFAULT ''"},
	{"config", "TEXT NOT NULL DEFAULT '{}'"},
	{"bucket", "TEXT NOT NULL DEFAULT ''"},
	{"input_prefix", "TEXT NOT NULL DEFAULT ''"},
	{"input_key", "TEXT NOT NULL DEFAULT ''"},
	{"input_path", "TEXT NOT NULL DEFAULT ''"},
	{"output_prefix", "TEXT NOT NULL DEFAULT ''"},
	{"output_path", "TEXT"},
	{"output_size", "INTEGER"},
	{"output_mime", "TEXT"},
	{"output_sha256", "TEXT"},
	{"output_name", "TEXT"},
	{"callback_url", "TEXT NOT NULL DEFAULT ''"},
	{"callback_id", "TEXT NOT NULL DEFAULT ''"},
	{"status", "TEXT NOT NULL CHECK (status IN ('queued','downloading','probing','processing','uploading','completed','failed','canceled'))"},
	{"progress", "INTEGER NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100)"},
	{"options_json", "TEXT NOT NULL DEFAULT '{}'"},
	{"input_size", "INTEGER NOT NULL DEFAULT 0"},
	{"input_sha256", "TEXT"},
	{"input_duration_ms", "INTEGER"},
	{"probe_duration", "REAL"},
	{"probe_codec", "TEXT"},
	{"probe_width", "INTEGER"},
	{"probe_height", "INTEGER"},
	{"probe_bitrate", "INTEGER"},
	{"probe_audio_streams", "INTEGER NOT NULL DEFAULT 0"},
	{"outputs", "TEXT NOT NULL DEFAULT '[]'"},
	{"error_code", "TEXT"},
	{"error_message", "TEXT"},
	{"exit_code", "INTEGER"},
	{"attempts", "INTEGER NOT NULL DEFAULT 0"},
	{"cancel_requested", "INTEGER NOT NULL DEFAULT 0"},
	{"worker_id", "TEXT"},
	{"created_at", "TEXT NOT NULL"},
	{"started_at", "TEXT"},
	{"heartbeat_at", "TEXT"},
	{"finished_at", "TEXT"},
	{"expires_at", "TEXT NOT NULL"},
	{"files_deleted_at", "TEXT"},
	{"idempotency_key", "TEXT"},
	{"loudness_lufs", "REAL"},
	{"probe_sample_rate", "INTEGER"},
	{"probe_channels", "INTEGER"},
	{"output_rel_prefix", "TEXT NOT NULL DEFAULT ''"},
}

const canonicalJobsCreateSQL = `
CREATE TABLE jobs_new (
    id                  TEXT PRIMARY KEY,
    api_key_id          INTEGER REFERENCES api_keys(id),
    profile             TEXT NOT NULL DEFAULT '',
    operation           TEXT NOT NULL DEFAULT '',
    config              TEXT NOT NULL DEFAULT '{}',
    bucket              TEXT NOT NULL DEFAULT '',
    input_prefix        TEXT NOT NULL DEFAULT '',
    input_key           TEXT NOT NULL DEFAULT '',
    input_path          TEXT NOT NULL DEFAULT '',
    output_prefix       TEXT NOT NULL DEFAULT '',
    output_path         TEXT,
    output_size         INTEGER,
    output_mime         TEXT,
    output_sha256       TEXT,
    output_name         TEXT,
    callback_url        TEXT NOT NULL DEFAULT '',
    callback_id         TEXT NOT NULL DEFAULT '',
    status              TEXT NOT NULL CHECK (
                            status IN ('queued','downloading','probing','processing','uploading','completed','failed','canceled')
                        ),
    progress            INTEGER NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
    options_json        TEXT NOT NULL DEFAULT '{}',
    input_size          INTEGER NOT NULL DEFAULT 0,
    input_sha256        TEXT,
    input_duration_ms   INTEGER,
    probe_duration      REAL,
    probe_codec         TEXT,
    probe_width         INTEGER,
    probe_height        INTEGER,
    probe_bitrate       INTEGER,
    probe_audio_streams INTEGER NOT NULL DEFAULT 0,
    outputs             TEXT NOT NULL DEFAULT '[]',
    error_code          TEXT,
    error_message       TEXT,
    exit_code           INTEGER,
    attempts            INTEGER NOT NULL DEFAULT 0,
    cancel_requested    INTEGER NOT NULL DEFAULT 0,
    worker_id           TEXT,
    created_at          TEXT NOT NULL,
    started_at          TEXT,
    heartbeat_at        TEXT,
    finished_at         TEXT,
    expires_at          TEXT NOT NULL,
    files_deleted_at    TEXT,
    idempotency_key     TEXT,
    loudness_lufs       REAL,
    probe_sample_rate   INTEGER,
    probe_channels      INTEGER,
    output_rel_prefix   TEXT NOT NULL DEFAULT ''
)`

const jobsIndexesSQL = `
CREATE INDEX IF NOT EXISTS jobs_queue_idx ON jobs(status, created_at);
CREATE INDEX IF NOT EXISTS jobs_key_created_idx ON jobs(api_key_id, created_at DESC);
CREATE INDEX IF NOT EXISTS jobs_expiry_idx ON jobs(expires_at) WHERE status IN ('completed','failed','canceled');
CREATE UNIQUE INDEX IF NOT EXISTS jobs_idempotency_idx ON jobs(api_key_id, idempotency_key) WHERE idempotency_key IS NOT NULL;`

// reconcileJobsSchema idempotently upgrades any existing jobs table (whether
// from an earlier 0001_init.sql revision or a partial migration) so all
// columns, nullable api_key_id, status constraints, and indexes are present.
func reconcileJobsSchema(ctx context.Context, database *sql.DB) error {
	conn, err := database.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	rows, err := conn.QueryContext(ctx, `PRAGMA table_info(jobs)`)
	if err != nil {
		return err
	}
	existingCols := map[string]bool{}
	apiKeyNotNull := false
	for rows.Next() {
		var cid, notNull, pk int
		var name, colType string
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			_ = rows.Close()
			return err
		}
		existingCols[name] = true
		if name == "api_key_id" && notNull != 0 {
			apiKeyNotNull = true
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()

	if len(existingCols) == 0 {
		return nil
	}

	var tableSQL string
	if err := conn.QueryRowContext(ctx,
		`SELECT COALESCE(sql, '') FROM sqlite_master WHERE type='table' AND name='jobs'`,
	).Scan(&tableSQL); err != nil {
		return err
	}
	hasExtendedStatuses := strings.Contains(tableSQL, "'downloading'") &&
		strings.Contains(tableSQL, "'probing'") &&
		strings.Contains(tableSQL, "'uploading'")

	if apiKeyNotNull || !hasExtendedStatuses {
		if err := rebuildJobsTable(ctx, conn, existingCols); err != nil {
			return err
		}
	} else {
		for _, col := range canonicalJobsColumns {
			if existingCols[col.name] {
				continue
			}
			stmt := fmt.Sprintf("ALTER TABLE jobs ADD COLUMN %s %s", col.name, col.def)
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("add column %s: %w", col.name, err)
			}
		}
	}

	if _, err := conn.ExecContext(ctx, jobsIndexesSQL); err != nil {
		return fmt.Errorf("ensure jobs indexes: %w", err)
	}
	return nil
}

func rebuildJobsTable(ctx context.Context, conn *sql.Conn, existingCols map[string]bool) error {
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	}()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `DROP TABLE IF EXISTS jobs_new`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, canonicalJobsCreateSQL); err != nil {
		return fmt.Errorf("create jobs_new: %w", err)
	}

	var targetCols, selectCols []string
	for _, col := range canonicalJobsColumns {
		if !existingCols[col.name] {
			continue
		}
		targetCols = append(targetCols, col.name)
		if col.name == "api_key_id" {
			selectCols = append(selectCols, "CASE WHEN api_key_id = 0 THEN NULL ELSE api_key_id END")
		} else {
			selectCols = append(selectCols, col.name)
		}
	}
	copySQL := fmt.Sprintf(
		"INSERT INTO jobs_new (%s) SELECT %s FROM jobs",
		strings.Join(targetCols, ", "),
		strings.Join(selectCols, ", "),
	)
	if _, err := tx.ExecContext(ctx, copySQL); err != nil {
		return fmt.Errorf("copy jobs data: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE jobs`); err != nil {
		return fmt.Errorf("drop legacy jobs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE jobs_new RENAME TO jobs`); err != nil {
		return fmt.Errorf("rename jobs_new: %w", err)
	}
	if _, err := tx.ExecContext(ctx, jobsIndexesSQL); err != nil {
		return fmt.Errorf("recreate indexes: %w", err)
	}
	return tx.Commit()
}
