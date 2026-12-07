# Comprehensive Security, QA & Architecture Audit Report

**Project:** FFmpeg Processing API (`github.com/developer-badhan/ffmpeg-api`)  
**Audit Date:** 2026-12-07  
**Audit Type:** Read-Only Full-Codebase Security, QA, Performance & Architecture Audit  
**Scope:** 100% of application source, tests, migrations, deployment configs, scripts, and dependencies (`92` non-generated repository files across `cmd/`, `internal/`, `deploy/`, `scripts/`, and root config)

---

## 1. Executive Summary

The FFmpeg Processing API is a pure-Go (`go 1.24`, `CGO_ENABLED=0`) media processing service backed by SQLite (`modernc.org/sqlite` in WAL mode) and optional S3/Cloudflare R2 object storage, deployed behind Nginx and systemd. There is **no web frontend** (UI/UX, XSS, and browser CSRF checks are therefore N/A; the API is consumed via REST/curl/Postman/webhooks).

### Overall Risk Posture: **HIGH**
While the codebase demonstrates strong foundational practices in several areas—such as parameterized SQL queries (no SQL injection), `exec.CommandContext` without shell interpolation (no OS command injection), constant-time HMAC/SHA-256 comparisons, strict systemd sandboxing, and a clean test suite (`go test ./...` passes)—the audit identified **2 Critical**, **7 High**, **13 Medium**, and **8 Low** findings that pose immediate security, data-integrity, and operational risks in production:

1. **Unauthenticated Memory-Exhaustion DoS (`POST /v1/jobs`)**: `handleSignedJobCreate` reads up to `MAX_INPUT_BYTES` (1 GiB default) into heap memory (`io.ReadAll`) **before** verifying the HMAC signature, with no rate limiter or upload semaphore.
2. **Cross-Tenant IDOR on All Signed Jobs (`api_key_id IS NULL`)**: `Jobs.GetOwned`, `Jobs.RequestCancel`, and `Jobs.CancelQueued` match `OR api_key_id IS NULL`, and `Jobs.Delete` has no ownership predicate at all—allowing any valid API key holder to read, download, cancel, or delete any HMAC-signed job.
3. **Broken Core Workflows in S3/R2 & Callback Mode**:
   - `GET /jobs/{id}` calls `os.Stat` on local `OutputDir`, so `output` metadata (`download_url`, `size_bytes`, `sha256`) is always `nil` in S3/R2 mode.
   - Webhook callback delivery (`callback_url` / `callback_id` / `CALLBACK_SIGNING_SECRET`) is validated and persisted on ingestion but **never implemented** in the worker/runner.
   - `runner.fail` and `runner.cancel` call `os.Remove(filepath.Join(UploadDir, ""))` on cloud jobs, which attempts to delete `UploadDir` itself.
4. **Data-Integrity & Lifecycle Bugs**: Variable-length `time.RFC3339Nano` text timestamps break SQLite `<` comparisons (`RecoverStale`, `ListExpired`, `ListForCleanup`), `SHUTDOWN_GRACE_SECONDS` is bypassed because `workerCancel()` kills running FFmpeg jobs immediately before `Manager.Wait`, and `MarkCanceled` ignores `workerID`.

---

## 2. Application Architecture & End-to-End Workflows

### Architecture Overview
```text
Client (API Key / HMAC)
   │
   ▼
Nginx (TLS termination, client_max_body_size 2G)
   │
   ▼
Go HTTP Server (cmd/ffmpeg-api/serve.go -> internal/api/router.go)
   ├── Public:  GET /healthz, GET /readyz
   ├── API Key: POST /api/v1/probe, POST /api/v1/jobs, GET /v1/jobs/{id},
   │            GET /v1/jobs/{id}/download, DELETE /v1/jobs/{id}
   └── HMAC:    POST /v1/jobs (R2/S3 signed job submission)
   │
   ├──► SQLite (WAL mode: api_keys, jobs, schema_migrations)
   └──► Storage (LocalStore or S3Store/R2)
   │
   ▼
Worker Pool (internal/jobs/manager.go -> runner.go)
   ├── ClaimOne (SQLite atomic UPDATE ... RETURNING)
   ├── Media Probe & Processing (ffprobe + ffmpeg via exec.CommandContext)
   └── Upload Output & MarkCompleted / MarkFailed / MarkCanceled
```

### Critical Workflow Traces
1. **Multipart Upload Workflow (`POST /api/v1/jobs` → `Worker` → `GET /download`)**:
   - `Middleware` (`RequestID` → `Recover` → `AccessLog` → `Auth` + `RateLimiter` + `RequireScope`) → `handleCreateJob` → `UploadSem` → `CheckDisk` → `CountForKey`/`CountGlobal` (non-atomic TOCTOU) → `storage.Receive` → `profiles.Get` → `media.Probe` (missing `-protocol_whitelist file`) → `media.Validate` (`NaN` bypass) → `profile.Validate` → `Jobs.Insert` → `202 Accepted`.
   - `Manager.loop` → `ClaimOne` → `runner.run` → `ffmpeg` → `MoveOutput` / `S3Store.Upload` (`context.Background()`) → `MarkCompleted` → `handleDownload`.
2. **HMAC-Signed Cloud Job Workflow (`POST /v1/jobs` → `Worker` → Callback)**:
   - Unprotected route (no rate limit) → timestamp check (±5m, no nonce) → `io.ReadAll` up to 1 GiB (**before HMAC**) → `hmac.Equal` → unvalidated `job_id` → no profile option validation → `Jobs.Insert(api_key_id=NULL)` → `ClaimOne` (serialized to concurrency `1`) → `runner.run` → **callback never sent**.

---

## 3. Verification & Test Suite Baseline

Executed non-destructive test run (`go test ./...`) on 2026-12-07:
- **Passed:** `internal/api` (12.12s), `internal/api/middleware` (6.42s), `internal/auth` (1.37s), `internal/config` (1.44s), `internal/db` (5.36s), `internal/jobs` (5.79s), `internal/media` (6.13s), `internal/media/profiles` (1.75s), `internal/storage` (cached; 0.65s uncached).
- **No test files:** `cmd/ffmpeg-api`, `internal/domain`, `internal/httpx`, `internal/logging`, `internal/version`.

---

## 4. Detailed Findings

### Critical

#### [CRIT-01] Unauthenticated Memory-Exhaustion DoS on `POST /v1/jobs` Before HMAC Verification
- **Affected Files:** `internal/api/jobs_signed_create.go:34-79`, `internal/api/router.go:23`, `internal/config/config.go:147`
- **Description:** `POST /v1/jobs` (`handleSignedJobCreate`) has no rate limiter or concurrency semaphore. It validates only that `X-Signature` is non-empty and `X-Timestamp` is within ±5 minutes, then executes `io.ReadAll(io.LimitReader(r.Body, a.Config.MaxInputBytes+1))` (`MaxInputBytes` defaults to `1073741824` = 1 GiB) **before** computing and verifying the HMAC-SHA256 signature.
- **Reproduction:** Send concurrent `POST /v1/jobs` requests with `X-Timestamp: <now>`, `X-Signature: deadbeef`, and a large HTTP body (up to 1 GiB).
- **Business Impact:** Unauthenticated attackers can exhaust server RAM (`MemoryMax=1500M` in `deploy/ffmpeg-api.service`) and crash the service with a single pair of concurrent requests.
- **Recommended Fix:** Bound `POST /v1/jobs` JSON bodies with `http.MaxBytesReader(w, r.Body, 64<<10)` (or `MaxOptionsBytes`), validate `X-Signature` is 64 hex chars before reading, and apply IP rate limiting / concurrency limits.

#### [CRIT-02] Cross-Tenant IDOR on All HMAC-Signed Jobs (`api_key_id IS NULL`)
- **Affected Files:** `internal/db/jobs.go:165-170, 323-339, 392-395`, `internal/api/jobs_signed_create.go:155-170`, `internal/api/jobs_status.go:20`, `internal/api/jobs_download.go:22`, `internal/api/jobs_delete.go:20, 66`
- **Description:** Signed jobs created via `POST /v1/jobs` have `APIKeyID: 0`, stored as `NULL`. `Jobs.GetOwned`, `Jobs.RequestCancel`, and `Jobs.CancelQueued` filter with `WHERE id = ? AND (api_key_id = ? OR api_key_id IS NULL)`. `Jobs.Delete` filters only by `WHERE id = ?`.
- **Reproduction:** Authenticate as any API key with `jobs:read` or `jobs:write` and call `GET /v1/jobs/{signed_job_id}`, `GET /v1/jobs/{signed_job_id}/download`, or `DELETE /v1/jobs/{signed_job_id}`.
- **Business Impact:** Complete loss of tenant isolation for all cloud/signed jobs: any API key holder can read metadata, download outputs, or cancel/delete signed jobs belonging to other tenants.
- **Recommended Fix:** Remove `OR api_key_id IS NULL` from `GetOwned`, `RequestCancel`, and `CancelQueued`; add `api_key_id` scoping to `Delete`; use a dedicated service key or HMAC-authenticated endpoints for signed-job status/download/delete.

---

### High

#### [HIGH-01] Variable-Length `time.RFC3339Nano` Timestamps Break SQLite Lexicographical Comparisons
- **Affected Files:** `internal/db/jobs.go:180, 238, 292, 306, 318, 337, 360, 376, 404-405, 425, 446`
- **Description:** Timestamps are stored as `TEXT` using `time.RFC3339Nano`, which strips trailing fractional zeros (e.g., `.5Z` vs `Z`). In ASCII, `'Z'` (90) > `'.'` (46), so `"2026-01-01T00:00:00Z" > "2026-01-01T00:00:00.5Z"` is `TRUE` in SQLite `<` / `ORDER BY` comparisons.
- **Business Impact:** Missed or premature job expiration (`ListExpired`, `ListForCleanup`), broken stale-worker recovery (`RecoverStale`), and misordered FIFO queue claims (`ClaimOne`).
- **Recommended Fix:** Format all UTC timestamps with fixed-width nanoseconds (`"2006-01-02T15:04:05.000000000Z"`) or store Unix epoch nanoseconds as `INTEGER`.

#### [HIGH-02] Graceful Shutdown Kills Running Jobs Immediately & Races `sync.WaitGroup`
- **Affected Files:** `cmd/ffmpeg-api/serve.go:111-122`, `cmd/ffmpeg-api/worker.go:51-60`, `internal/jobs/manager.go:69-99, 128-145`, `internal/jobs/runner.go:134`
- **Description:** Both `serve.go` and `worker.go` cancel the `Manager.Start(ctx)` context *before* calling `Manager.Wait(graceCtx)`. Because `runner.run` derives `runCtx` from that `ctx`, active FFmpeg processes are killed immediately instead of waiting for `ShutdownGraceSeconds`. Additionally, `Manager.loop` calls `m.wg.Add(1)` *after* `ClaimOne` returns, creating a race where `Wait()` can return before a newly claimed job increments `wg`.
- **Business Impact:** `SHUTDOWN_GRACE_SECONDS` is ineffective; deploys/restarts abruptly abort in-flight transcodes and can race `database.Close()`.
- **Recommended Fix:** Separate the claim-loop stop signal from the job execution context (cancel job contexts only after `graceCtx` expires), and call `m.wg.Add(1)` before `ClaimOne` (calling `m.wg.Done()` if `job == nil`).

#### [HIGH-03] `GET /jobs/{id}` Output Metadata Always `nil` in S3/R2 Mode
- **Affected Files:** `internal/api/jobs_status.go:51-61`
- **Description:** `handleStatus` runs `os.Stat(filepath.Join(a.Config.OutputDir, job.OutputPath))` before populating `payload["output"]`. In S3/R2 mode, `job.OutputPath` is an S3 object key, not a local file, so `os.Stat` always fails.
- **Business Impact:** Clients polling `GET /v1/jobs/{id}` or `/api/v1/jobs/{id}` in S3/R2 mode never receive `output` (`download_url`, `size_bytes`, `sha256`, `filename`).
- **Recommended Fix:** When `a.Store != nil && a.Store.String() == "s3"`, check `a.Store.Head(r.Context(), job.OutputPath)` (or trust DB state while `files_deleted_at` is null).

#### [HIGH-04] Webhook Callback Delivery, Signing & Runtime SSRF Protection Missing
- **Affected Files:** `internal/jobs/runner.go` (absent), `internal/db/jobs.go:24, 54, 140, 146`, `internal/api/jobs_signed_create.go:129-134, 236-249`
- **Description:** `CallbackURL`, `CallbackID`, `CallbackSigningSecret`, and `CallbackHostAllowlist` are validated and stored on job creation, but `runner.go` and `manager.go` never send any HTTP callback on completion, failure, or cancellation.
- **Business Impact:** Async cloud job consumers relying on webhooks never receive job completion/failure notifications.
- **Recommended Fix:** Implement signed callback delivery with exponential backoff retries on terminal states, using a redirect-disabled `http.Client` and dial-time IP validation to prevent DNS-rebinding SSRF.

#### [HIGH-05] `MarkCanceled` Ignores `workerID`, Allowing Stale Workers to Overwrite Reclaimed Jobs
- **Affected Files:** `internal/db/jobs.go:312-320`
- **Description:** `Jobs.MarkCanceled` accepts `workerID` but omits `worker_id = ?` from its SQL `WHERE` clause.
- **Business Impact:** After `RecoverStale` reassigns a stalled job to Worker B, a late cancellation update from Worker A can overwrite Worker B's active job to `canceled`.
- **Recommended Fix:** Restrict `MarkCanceled` with `AND worker_id = ?` (queued cancellations already use `CancelQueued`).

#### [HIGH-06] Cloud Job Failure/Cancel Calls `os.Remove` on `UploadDir` Root
- **Affected Files:** `internal/jobs/runner.go:72, 326, 332`
- **Description:** Cloud/signed jobs have `job.InputPath == ""`. `runner.fail` and `runner.cancel` call `os.Remove(filepath.Join(r.cfg.UploadDir, job.InputPath))`, which resolves to `r.cfg.UploadDir` itself.
- **Business Impact:** If `UPLOAD_DIR` is empty when a cloud job fails or is canceled, `os.Remove` deletes the `UPLOAD_DIR` directory, breaking subsequent local uploads.
- **Recommended Fix:** Guard with `if job.InputPath != ""`.

#### [HIGH-07] Signed Jobs Globally Serialized to Concurrency `1` in `ClaimOne`
- **Affected Files:** `internal/db/jobs.go:190-197`
- **Description:** `ClaimOne` groups all `api_key_id IS NULL` jobs into bucket `0` with a hardcoded concurrency cap of `1`.
- **Business Impact:** Setting `WORKER_CONCURRENCY > 1` has no effect on signed/cloud jobs; all signed jobs run single-threaded globally.
- **Recommended Fix:** Use a configurable concurrency limit (e.g., `WORKER_CONCURRENCY` or dedicated setting) for `api_key_id IS NULL` jobs.

#### [HIGH-08] Predictable `/tmp` Build Path & Service-Owned Binary in `scripts/deploy.sh`
- **Affected Files:** `scripts/deploy.sh:10-17`
- **Description:** Running as `root`, `deploy.sh` builds to predictable `/tmp/ffmpeg-api.new` (CWE-377 symlink/pre-creation race) and installs `$BIN_DIR` and `$BIN_DIR/ffmpeg-api` owned by `ffmpegapi:ffmpegapi` with mode `0750`.
- **Business Impact:** Local privilege escalation / binary tampering risk during deploy, and a compromised `ffmpegapi` process can overwrite its own binary for persistence.
- **Recommended Fix:** Use `mktemp` (or build inside `$BIN_DIR`) and set ownership to `root:ffmpegapi` mode `0750`.

---

### Medium

| ID | Title | File & Line | Impact & Fix Summary |
|---|---|---|---|
| **MED-01** | Unvalidated `job_id` path traversal in `handleSignedJobCreate` | `internal/api/jobs_signed_create.go:98-101`, `internal/storage/paths.go:36-42` | `../` in `job_id` escapes `UploadDir`/`OutputDir`/`TempDir` in `os.RemoveAll`. Validate `job_id` with `^[A-Za-z0-9_-]{1,64}$`. |
| **MED-02** | Replay window without nonce/signature deduplication | `internal/api/jobs_signed_create.go:42-54, 138-151` | 10-minute replay window allows re-submitting deleted jobs; idempotency check doesn't verify payload match. Add bounded signature/nonce cache and payload check. |
| **MED-03** | Rate limiter bypass when `RateLimitPerMin < 1` | `internal/auth/limiter.go:28-37, 45-48` | `newBucket` clamps to `1`, but `Allow` compares against unclamped `perMin`, reallocating a fresh bucket on every request. Clamp before comparing. |
| **MED-04** | `POST /probe` bypasses `UploadSem` & per-key `MaxUploadBytes` | `internal/api/probe.go:16-28` | Unbounded concurrent `/probe` uploads and uses global `MaxUploadBytes` instead of `key.MaxUploadBytes`. Acquire `UploadSem` and use `key.MaxUploadBytes`. |
| **MED-05** | `ffprobe` missing `-protocol_whitelist file` | `internal/media/ffprobe.go:42-51` | Malicious media containers/playlists renamed to `.mp4` can trigger outbound `http`/`tcp`/`udp` requests (SSRF). Pass `-protocol_whitelist file`. |
| **MED-06** | Source metadata not stripped (`StripMetadataAndQueue` unused) | `internal/media/args.go:21-23`, `internal/media/profiles/*.go` | EXIF/GPS/author metadata leaks into outputs. Call `StripMetadataAndQueue()` / pass `-map_metadata -1` across all profiles. |
| **MED-07** | `NaN` / `Inf` float bypass in `ffprobe` & `media.Validate` | `internal/media/ffprobe.go:121-127`, `internal/media/validate.go:20,30,34` | `"NaN"` duration bypasses `<= 0` and `> MaxDurationSeconds` checks. Reject `math.IsNaN` and `math.IsInf`. |
| **MED-08** | `LocalStore.resolve` silently normalizes traversal & targets root | `internal/storage/local.go:30-35, 96-107` | Never returns an error; empty/`.`/`..` keys resolve to `root` itself (`Delete("")` removes `root`). Reject empty/`..`/symlink escapes. |
| **MED-09** | TOCTOU races on queue limits, disk checks & unbounded multipart parts | `internal/api/jobs_create.go:42-51`, `internal/storage/storage.go:17-31`, `internal/storage/upload.go:81-165` | Concurrent uploads bypass `MaxQueuedPerKey`/`MaxQueuedGlobal` and `CheckDisk`; `NextPart()` lacks part-count limit. Enforce atomically and cap parts. |
| **MED-10** | Silent `200 OK` on S3 download error & missing `Range` support in S3 mode | `internal/api/jobs_download.go:53-65` | S3 `Download` failure returns `200 OK` with 0 bytes; `Range` header ignored in S3 mode. Return `502`/`500` if 0 bytes written and support `Range` get. |
| **MED-11** | TOCTOU race between `handleDeleteJob` and `ClaimOne` + orphaned S3 objects | `internal/api/jobs_delete.go:20-40, 80-84`, `internal/db/jobs.go:332-339` | `CancelQueued` ignores `RowsAffected()`, deleting files of a freshly claimed job; `removeJobFiles` ignores S3 objects. Check `RowsAffected()` and delete S3 keys. |
| **MED-12** | Cloud download/upload ignore cancellation & `S3Store.Download` uses `/tmp` | `internal/jobs/runner.go:82, 260`, `internal/storage/s3.go:86-91` | Download runs before `registry.add`; upload uses `context.Background()`; `s3dl-*` spools to `/tmp` (`PrivateTmp`/RAM) instead of `TEMP_DIR`. |
| **MED-13** | Unawaited background goroutines, `doctor` mutates DB, `idempotency_key` unused, `StatusMachine` broken, `RecoverStale` leaks inputs | `cmd/ffmpeg-api/serve.go:43,85`, `cmd/ffmpeg-api/doctor.go:93-95`, `internal/db/jobs.go:150,370-378`, `internal/domain/job.go:97-115` | Background tickers race `database.Close()`; `doctor` runs `Migrate`; `Insert` hardcodes `nil` for `idempotency_key`; `StatusMachine` checks `valid[s]`; `worker_lost` inputs linger 7 days. |

---

### Low

1. **`TrustProxy` unused & `AccessLog` omits client IP** (`internal/config/config.go:22`, `internal/api/middleware/requestid.go:15-18`, `accesslog.go:44-52`).
2. **`CALLBACK_HOST_ALLOWLIST` defaults to `localhost,127.0.0.1`** (`internal/config/config.go:149`) — unsafe default if deployed to production without override.
3. **`handleDeleteJob` hardcodes `"status": "processing"`** (`internal/api/jobs_delete.go:60`) even when job is `downloading`/`probing`/`uploading`.
4. **Unauthenticated `/readyz` performs disk writes & S3 `Head` per request** (`internal/api/health.go:39-99`) — cache briefly to avoid I/O amplification.
5. **`handleSignedJobCreate` skips profile option validation at submission** (`internal/api/jobs_signed_create.go:122-137`) — inconsistent with `handleCreateJob` (`422 invalid_options`).
6. **`Runner.Run` stdout pipe deadlock risk if `onLine == nil` & non-Linux `process_other.go` only kills parent PID** (`internal/media/ffmpeg.go:71-89`, `internal/media/process_other.go:7-20`).
7. **`RequiredEncoders` omits `aac` for `h265`; `MoveOutput` omits `name` validation; `Cleanup` misses S3 objects on old-row purge; `runner.go:250` dereferences `r.store` without nil check** (`internal/media/profiles/registry.go:48-52`, `internal/storage/output.go:32-36`, `internal/storage/cleanup.go:88-100`).
8. **Deployment & script hygiene**: `deploy/install.sh` installs `ufw` without configuring rules and mentions Go `1.23+` (`go.mod` is `1.24`); `deploy/nginx.conf:16` redirects via `$host` without `default_server`; `.env.example` binds `0.0.0.0:8080`; `scripts/dev.sh` uses `air@latest`; `scripts/smoke.sh` leaves test keys and uses `/tmp/ffmpeg-api-output.mp4`.

---

## 5. Audited Module Coverage Tracker

All **92** non-generated repository files were inspected (0 unaudited modules):
- `cmd/ffmpeg-api/` (7/7): `cleanup.go`, `doctor.go`, `key.go`, `main.go`, `migrate.go`, `serve.go`, `worker.go`
- `internal/api/` (11/11): `app.go`, `errors.go`, `health.go`, `jobs_create.go`, `jobs_delete.go`, `jobs_download.go`, `jobs_integration_test.go`, `jobs_signed_create.go`, `jobs_status.go`, `probe.go`, `router.go`
- `internal/api/middleware/` (5/5): `accesslog.go`, `auth.go`, `auth_test.go`, `recover.go`, `requestid.go`
- `internal/auth/` (5/5): `keys.go`, `keys_test.go`, `limiter.go`, `scopes.go`, `store.go`
- `internal/config/` (2/2): `config.go`, `config_test.go`
- `internal/db/` (8/8): `db.go`, `db_test.go`, `jobs.go`, `jobs_test.go`, `migrate.go`, `migrations/0001_init.sql`, `migrations/0002_ensure_indexes.sql`
- `internal/domain/` (4/4): `job.go`, `options.go`, `probe.go`, `profile.go`
- `internal/httpx/` (2/2): `context.go`, `response.go`
- `internal/jobs/` (5/5): `manager.go`, `progress.go`, `progress_test.go`, `registry.go`, `runner.go`
- `internal/logging/` & `internal/version/` (2/2): `logging.go`, `version.go`
- `internal/media/` & `internal/media/profiles/` (16/16): all args, binary, ffmpeg, ffprobe, process, validate, and profile files
- `internal/storage/` (15/15): cleanup, disk (`linux`/`windows`/`other`), local, output, paths, s3, storage, store, upload, and tests
- `deploy/`, `scripts/`, & root (10/10): `deploy/*`, `scripts/*`, `go.mod`, `.env.example`, `.gitignore`
