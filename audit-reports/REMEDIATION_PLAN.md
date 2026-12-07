# Prioritized Remediation Plan

This plan sequences fixes by risk reduction and dependency order so the team can eliminate Critical/High exposures first without breaking existing workflows.

---

## Phase 1: Immediate Security Hotfixes (P0 — Blockers for Production)

1. **Fix Unauthenticated DoS on `POST /v1/jobs` (`CRIT-01`)**
   - **Files:** `internal/api/jobs_signed_create.go`, `internal/api/router.go`
   - **Action:** Replace `MaxInputBytes` body limit with `http.MaxBytesReader(w, r.Body, 64<<10)`, validate `X-Signature` is 64 hex chars before reading, and wrap `/v1/jobs` with IP-based rate limiting.
   - **Verify:** Integration test sending a 10 MiB body with an invalid signature returns `413` / `401` without allocating >64 KiB.

2. **Eliminate Cross-Tenant IDOR on Signed Jobs (`CRIT-02`)**
   - **Files:** `internal/db/jobs.go`, `internal/api/jobs_delete.go`, `internal/api/jobs_status.go`, `internal/api/jobs_download.go`
   - **Action:** Remove `OR api_key_id IS NULL` from `GetOwned`, `RequestCancel`, and `CancelQueued`; add `api_key_id` enforcement to `Delete` (or introduce `DeleteOwned` + `CancelQueuedSystem` for `Cleanup`). Bind signed jobs to a dedicated service key or HMAC-authenticated read/delete routes.
   - **Verify:** Integration test confirming API key A cannot `GET`, `download`, or `DELETE` a signed job or API key B's job (`404`).

3. **Harden `scripts/deploy.sh` (`HIGH-08`)**
   - **Files:** `scripts/deploy.sh`
   - **Action:** Build into `mktemp` with `EXIT` trap (or directly in `$BIN_DIR`) and `install -o root -g ffmpegapi -m 0750`.

---

## Phase 2: Data Integrity, Shutdown & Core Broken Workflows (P1)

4. **Standardize Fixed-Width Timestamps in SQLite (`HIGH-01`)**
   - **Files:** `internal/db/jobs.go`, `internal/api/jobs_create.go`, `internal/api/jobs_signed_create.go`
   - **Action:** Introduce a shared `db.FormatTime(time.Time)` helper using `"2006-01-02T15:04:05.000000000Z"` (or store Unix epoch nanoseconds as `INTEGER`).
   - **Verify:** Unit tests comparing timestamps with zero vs non-zero nanoseconds in `RecoverStale` and `ListExpired`.

5. **Fix Graceful Shutdown & `WaitGroup` Race (`HIGH-02`)**
   - **Files:** `cmd/ffmpeg-api/serve.go`, `cmd/ffmpeg-api/worker.go`, `internal/jobs/manager.go`, `internal/jobs/runner.go`
   - **Action:** Decouple claim-loop stop context from job execution context; cancel active jobs only when `graceCtx` expires. Call `m.wg.Add(1)` before `ClaimOne`. Track background tickers (`StartJanitor`, `StartTicker`, `staleCheckInterval`) with a `WaitGroup` before `database.Close()` (`MED-13`).

6. **Fix `GET /jobs/{id}` in S3/R2 Mode & Guard `os.Remove` on Cloud Jobs (`HIGH-03`, `HIGH-06`)**
   - **Files:** `internal/api/jobs_status.go`, `internal/jobs/runner.go`
   - **Action:** In `handleStatus`, check `a.Store.Head(...)` when `a.Store.String() == "s3"`. In `runner.fail` / `runner.cancel`, guard `os.Remove` with `if job.InputPath != ""`.

7. **Implement Signed Webhook Callbacks & Harden `MarkCanceled` / `ClaimOne` (`HIGH-04`, `HIGH-05`, `HIGH-07`)**
   - **Files:** `internal/jobs/runner.go`, `internal/db/jobs.go`
   - **Action:**
     - Add `AND worker_id = ?` to `Jobs.MarkCanceled`.
     - Replace hardcoded `1` concurrency for `api_key_id IS NULL` in `ClaimOne` with configurable worker concurrency.
     - Implement `CallbackSigningSecret` HMAC-SHA256 webhook delivery with retries and a dial-time SSRF-safe `http.Client`.

---

## Phase 3: Defense-in-Depth & Validation Hardening (P2)

8. **Media & Storage Security (`MED-05`, `MED-06`, `MED-07`, `MED-08`, `MED-12`)**
   - Add `"-protocol_whitelist", "file"` to `media.Probe` (`internal/media/ffprobe.go`).
   - Wire `media.StripMetadataAndQueue()` / `-map_metadata -1` into all profiles (`internal/media/profiles/*.go`).
   - Reject `NaN`/`Inf` in `parseFloat` and `media.Validate`.
   - Enforce strict traversal + symlink checks in `LocalStore.resolve` (`internal/storage/local.go`).
   - Spool `S3Store.Download` to `cfg.TempDir` instead of `/tmp`, and pass cancellable contexts to `Download`/`Upload`.

9. **API & Concurrency Hardening (`MED-01` – `MED-04`, `MED-09` – `MED-11`)**
   - Validate `payload.JobID` against `^[A-Za-z0-9_-]{1,64}$`, add replay nonce/signature cache, and validate profile options in `handleSignedJobCreate`.
   - Clamp `perMin` in `Limiter.Allow`; add `UploadSem` and `key.MaxUploadBytes` to `handleProbe`.
   - Enforce queue limits atomically in `Jobs.Insert`; cap multipart parts in `storage.Receive`; track reserved bytes in `CheckDisk`.
   - Check `RowsAffected()` in `CancelQueued`; delete S3 objects in `handleDeleteJob` and `Cleanup`; handle S3 `Download` errors cleanly before `200 OK`.

---

## Phase 4: Hygiene, Observability & Infra Polish (P3)

10. **Operational & Config Cleanup (`MED-13`, `LOW-01` – `LOW-08`)**
    - Enforce `TrustProxy` in `RequestID` and log client IP in `AccessLog`.
    - Default `CALLBACK_HOST_ALLOWLIST` to `""` in production; validate positive retention/queue config values.
    - Make `doctor` read-only; populate `idempotency_key` in `Jobs.Insert`; fix or remove `JobStatus.StatusMachine`.
    - Cache `/readyz` briefly; drain `Runner.Run` stdout when `onLine == nil`; update `deploy/install.sh` (Go 1.24+, `ufw` rules) and `deploy/nginx.conf` (`default_server`).
