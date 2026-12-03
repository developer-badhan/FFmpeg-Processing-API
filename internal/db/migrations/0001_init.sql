-- Pragmas (journal_mode=WAL, synchronous=NORMAL, foreign_keys=ON,
-- busy_timeout=5000, wal_autocheckpoint=1000) are set in the connection DSN
-- by db.Open because they cannot be changed inside a migration transaction.

CREATE TABLE IF NOT EXISTS api_keys (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    name                TEXT NOT NULL,
    key_hash            TEXT NOT NULL UNIQUE,
    key_prefix          TEXT NOT NULL,
    scopes              TEXT NOT NULL DEFAULT 'probe,jobs:write,jobs:read',
    rate_limit_per_min  INTEGER NOT NULL DEFAULT 60,
    max_upload_bytes    INTEGER NOT NULL DEFAULT 2147483648,
    max_concurrent_jobs INTEGER NOT NULL DEFAULT 1,
    active              INTEGER NOT NULL DEFAULT 1,
    created_at          TEXT NOT NULL,
    last_used_at        TEXT
);

CREATE TABLE IF NOT EXISTS jobs (
    id               TEXT PRIMARY KEY,
    api_key_id       INTEGER NOT NULL REFERENCES api_keys(id),
    profile          TEXT NOT NULL,
    status           TEXT NOT NULL CHECK (
                         status IN ('queued','processing','completed','failed','canceled')
                     ),
    progress         INTEGER NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
    options_json     TEXT NOT NULL DEFAULT '{}',
    input_path       TEXT NOT NULL,
    input_size       INTEGER NOT NULL,
    input_sha256     TEXT,
    input_duration_ms INTEGER,
    output_path      TEXT,
    output_size      INTEGER,
    output_mime      TEXT,
    output_sha256    TEXT,
    output_name      TEXT,
    error_code       TEXT,
    error_message    TEXT,
    exit_code        INTEGER,
    attempts         INTEGER NOT NULL DEFAULT 0,
    cancel_requested INTEGER NOT NULL DEFAULT 0,
    worker_id        TEXT,
    idempotency_key  TEXT,
    created_at       TEXT NOT NULL,
    started_at       TEXT,
    heartbeat_at     TEXT,
    finished_at      TEXT,
    expires_at       TEXT NOT NULL,
    files_deleted_at TEXT
);

CREATE INDEX IF NOT EXISTS jobs_queue_idx
    ON jobs(status, created_at);

CREATE INDEX IF NOT EXISTS jobs_key_created_idx
    ON jobs(api_key_id, created_at DESC);

CREATE INDEX IF NOT EXISTS jobs_expiry_idx
    ON jobs(expires_at)
    WHERE status IN ('completed','failed','canceled');

CREATE UNIQUE INDEX IF NOT EXISTS jobs_idempotency_idx
    ON jobs(api_key_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;
