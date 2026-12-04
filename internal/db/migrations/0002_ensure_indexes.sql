-- Ensure all indexes exist idempotently on previously migrated databases.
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
