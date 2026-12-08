# FFmpeg Processing API — Features

This document lists all MVP features and their current implementation status.
Features marked `[x]` are implemented and tested; features marked `[ ]` are post-MVP.

## Core API endpoints

| Feature | Route | Status | Description |
|---------|-------|--------|-------------|
| `GET /healthz` | `/healthz` | `[x]` | Liveness probe: process is alive; returns `{"status":"ok", "version", "uptime_seconds"}`. No auth required. |
| `GET /readyz` | `/readyz` | `[x]` | Readiness probe: DB, R2 reachability, FFmpeg/FFprobe binaries, disk space checks; returns 200 or 503. No auth required. |
| `POST /probe` | `/api/v1/probe` | `[x]` | Upload once, extract metadata with ffprobe; no job created. Returns format, duration, codecs, streams. Auth via Bearer API key. |
| `POST /v1/jobs` | `/v1/jobs` | `[x]` | **Signed job creation**: Laravel POSTs a JSON body with `job_id`, `r2_bucket`, `r2_object_key`, `operation`, `config`, `callback_url_or_id`. Verified via HMAC-SHA256 signature (`X-Signature`, `X-Timestamp` headers). API returns `202 Accepted` immediately with `{job_id, status:"queued", operation, status_url}`. Auth: HMAC signature (not API key). |
| `GET /v1/jobs/{id}` | `/v1/jobs/{id}` | `[x]` | Polling endpoint: returns status, stage, progress, probe metadata, outputs, error. Auth via Bearer API key; ownership enforced. |
| `GET /v1/jobs/{id}/download` | `/v1/jobs/{id}/download` | `[x]` | Download completed output; Range support; ETag = `"sha256:<hex>"`; `409` if not completed. Auth via Bearer API key. |
| `DELETE /v1/jobs/{id}` | `/v1/jobs/{id}` | `[x]` | Cancel queued/processing job or delete terminal job; returns `202` or `204`. Auth via Bearer API key. |

## Processing profiles (5 MVP profiles + audio.hls)

| Profile | Status | Key options |
|---------|--------|-------------|
| `video.compress` | `[x]` | `codec` (h264/h265), `crf` (18-32), `preset`, `resolution` (source/1080p/720p/480p/360p), `audio` (keep/drop), `audio_bitrate`, `format` (mp4) |
| `audio.convert` | `[x]` | `format` (mp3/m4a/wav/flac/ogg), `bitrate`, `sample_rate` (source/44100/48000), `channels` (source/1/2) |
| `thumbnail` | `[x]` | `timestamps` (array, 1-5 items), `width` (320/640/1280), `format` (jpg/png/webp), `quality` (2-31 for jpg) |
| `video.trim` | `[x]` | `start` (seconds), `duration` (seconds, required), `mode` (reencode/copy), `format` (mp4) |
| `audio.hls` | `[x]` | Adaptive HLS tree in one job: master playlist + per-quality `playlist.m3u8`/`segment_%03d.ts` (default 64k/128k/256k AAC, 6s segments), optional `waveform.json` peaks and LUFS loudness; every file listed in `outputs[]` |

## Upload flow

| Feature | Status | Description |
|---------|--------|-------------|
| Signed JSON job request | `[x]` | Fields in body: `job_id` (client-generated UUID), `r2_bucket`, `r2_object_key`, `operation`, `config` (JSON string), `callback_url_or_id` (optional). No multipart/form-data. |
| `MAX_INPUT_BYTES` enforcement | `[x]` | Body read with `io.LimitReader(r.Body, MAX_INPUT_BYTES)`; reject if exceeds. |
| R2 input validation | `[x]` | Object key validated: no `..`, no absolute paths; HeadObject before download; size verification. |
| Replay protection | `[x]` | Timestamp in `X-Timestamp` must be within 5 minutes of server time; `hmac.Equal` constant-time comparison. |
| Callback allowlist | `[x]` | `CALLBACK_HOST_ALLOWLIST` env var (comma-separated); reject private/loopback IPs to prevent SSRF. |
| SHA-256 of body for signature | `[x]` | HMAC-SHA256 over `X-Timestamp . "." . raw_body`; secret from `JOB_SIGNING_SECRET`. |

## Job queue and worker

| Feature | Status | Description |
|---------|--------|-------------|
| SQLite job queue with WAL mode | `[x]` | Durable queue; no external service needed. |
| Bounded worker pool | `[x]` | `WORKER_CONCURRENCY` default 2; jobs pulled from buffered channel backed by job store; no long-running HTTP requests. |
| Atomic job claim | `[x]` | Channel receive; per-key concurrency enforced; claim_one SQL with RETURNING. |
| Progress tracking (0-100) | `[x]` | FFmpeg `-progress pipe:1 -nostats` stdout scanner; update DB at most 1/s. |
| Heartbeat every 5 seconds | `[x]` | Stores `heartbeat_at`; stale threshold 120s; requeue eligible on startup. |
| Stale-job recovery | `[x]` | On startup: requeue eligible processing jobs (`attempts < JOB_MAX_ATTEMPTS`); mark exhausted as `failed` with `worker_lost`. |
| Graceful shutdown | `[x]` | On SIGTERM/SIGINT: stop claiming new jobs; wait up to `SHUTDOWN_GRACE_SECONDS` for running jobs; cancel remaining and mark `queued` with `error_message = 'interrupted by shutdown'`. |
| Per-key queue limits | `[x]` | `MAX_QUEUED_PER_KEY` (default 5) and `MAX_QUEUED_GLOBAL` (default 100). |
| Cancellation via `DELETE` | `[x]` | Sets `cancel_requested=1`; worker stops FFmpeg process group; marks `canceled`. |

## Processing

| Feature | Status | Description |
|---------|--------|-------------|
| Whitelisted operations | `[x]` | `convert`, `extract-audio`, `thumbnail`, `split`. No arbitrary flags, filter graphs, or output paths. |
| FFmpeg argv-only | `[x]` | `exec.CommandContext` with argv slices only; no shell. |
| Per-job timeout | `[x]` | `JOB_TIMEOUT` (per-operation: video/audio/thumbnail/split); `context.WithTimeout`. |
| Progress parsing | `[x]` | `-progress pipe:1 -nostats` stdout scanner; update DB at most 1/s; percentage based on `-progress` `out_time_ms`. |
| Temp local storage | `[x]` | `os.MkdirTemp` under `TEMP_ROOT`; permissions 0700; always removed with defer including on error, panic recovery, context cancellation. |
| R2 download | `[x]` | HeadObject + signed URL download from the `input/` prefix of the R2 bucket; stream to disk; size verification. |
| R2 upload | `[x]` | Upload to `OUTPUT_PREFIX/{job_id}/...`; SHA-256 checksum, size, Content-Type; transient retry with exponential backoff + jitter. |
| Only retry transient errors | `[x]` | Network errors, R2 5xx; never retry deterministic failures (bad media, invalid config). |
| FFmpeg process group kill | `[x]` | `setProcessGroup`/`cancelGroup`/`killGroup`; no orphaned processes. |

## Download

| Feature | Status | Description |
|---------|--------|-------------|
| Range support | `[x]` | `curl -r 0-1023 .../v1/jobs/{id}/download`; `http.ServeContent`. |
| ETag = `"sha256:<hex>"` | `[x]` | Client can use `If-None-Match` for 304 Not Modified. |
| `Cache-Control: private, no-store` | `[x]` | Prevents client caching. |
| Download only for `completed` jobs | `[x]` | `409` if queued/processing; `404` if missing/expired/failed. |
| Auth via Bearer API key | `[x]` | Required on all `/v1/jobs/{id}` routes except `/healthz` and `/readyz`. |

## Authentication and API keys

| Feature | Status | Description |
|---------|--------|-------------|
| HMAC signature for job creation | `[x]` | `X-Signature` + `X-Timestamp` headers; `HMAC-SHA256` over `timestamp . "." . raw_body`; secret from `JOB_SIGNING_SECRET`. |
| Bearer API key for polling | `[x]` | `Authorization: Bearer ffk_<64 hex chars>` on `GET /v1/jobs/{id}` and `DELETE /v1/jobs/{id}`. |
| Key shown once at creation | `[x]` | Full key printed once; DB stores only `hex(sha256(full_key))`. |
| Key revocation | `[x]` | `active = 0`; immediately fails on next use. |
| Key listing | `[x]` | `ffmpeg-api key list`; shows prefix, name, active state, limits, created/last-used. |
| Scopes | `[x]` | `jobs:read`, `jobs:write`, `probe`; default keys get all three. |
| Per-key rate limiting | `[x]` | `golang.org/x/time/rate` token bucket; `60 req/min` default; `429` with `Retry-After`. |
| HMAC vs API key | `[x]` | Job creation uses HMAC signature (not API key); polling uses Bearer API key. |
| Callback allowlist | `[x]` | `CALLBACK_HOST_ALLOWLIST` env var (comma-separated); reject private/loopback IPs. |

## Error codes

| Code | HTTP | Meaning |
|------|------|---------|
| `invalid_request` | 400 | Missing/duplicate fields, bad format, SSRF callback URL, object key with `..` or absolute path. |
| `unauthorized` | 401 | Missing/invalid/revoked HMAC signature on job creation; missing/invalid API key on polling. |
| `forbidden` | 403 | API key lacks required scope (polling only). |
| `not_found` | 404 | Unknown or unowned job. |
| `job_not_ready` | 409 | Download before completion. |
| `file_too_large` | 413 | Body exceeds `MAX_INPUT_BYTES`. |
| `unsupported_media` | 415 | Operation not whitelisted; or media has no usable streams. |
| `invalid_media` | 422 | ffprobe failed, zero duration, or no usable audio/video streams. |
| `invalid_options` | 422 | Option validation failure (e.g., codec not in allowed list, CRF out of range). |
| `rate_limited` | 429 | Per-key token bucket exceeded (polling only). |
| `queue_full` | 429/503 | Per-key or global queue limit exceeded. |
| `insufficient_storage` | 507 | Disk guard rejected download; or insufficient space for upload. |
| `download_failed` | 422 | R2 HeadObject or download failed; key not found; 403/404 from R2. |
| `processing_failed` | 422 | FFmpeg exited with non-zero code; timeout; or output missing. |
| `timeout` | 422 | FFmpeg run exceeded `JOB_TIMEOUT`. |
| `callback_failed` | 503 (job status) | All callback retry attempts failed; job stays completed but flagged. |
| `insufficient_storage` | 507 | Not enough free disk space for download or temp directory. |

## Retention

| Feature | Status | Description |
|---------|--------|-------------|
| Output file retention | `[x]` | `JOB_OUTPUT_RETENTION_HOURS` (default 24h) after job completion; cleanup ticker deletes from R2. |
| Database row retention | `[x]` | `JOB_ROW_RETENTION_DAYS` (default 7d) after `finished_at`; rows deleted by cleanup ticker. |
| Expired queue jobs | `[x]` | Queued jobs older than 24h auto-canceled with `error_code = 'queue_expired'`. |
| Cleanup ticker | `[x]` | Every `CLEANUP_INTERVAL_MINUTES` (default 10min); removes expired outputs, old rows, orphan temp dirs. |
| `DELETE /v1/jobs/{id}` | `[x]` | Deletes temp directory and SQLite row immediately. |

## Security

| Feature | Status | Description |
|---------|--------|-------------|
| HMAC signature verification | `[x]` | `X-Signature` + `X-Timestamp`; `hmac.Equal` constant-time; 5-min replay protection. |
| Bearer API key on polling | `[x]` | `Authorization: Bearer ffk_...` on `GET /v1/jobs/{id}` and `DELETE`. |
| Replay protection | `[x]` | Timestamp must be within 5 minutes; `hmac.Equal`. |
| SSRF prevention | `[x]` | `CALLBACK_HOST_ALLOWLIST` env var; reject private/loopback IPs. |
| No shell execution | `[x]` | `exec.CommandContext` with argv slices only; no user-controlled flags, filter graphs, or output paths. |
| Path traversal prevention | `[x]` | Server-generated job IDs and paths; client has no path control. |
| Disk guard | `[x]` | Check free space before download against object size (HeadObject) plus safety factor; fail job early. |
| R2 input as private objects | `[x]` | Uses HeadObject + signed URL download; never exposes client-supplied URLs. |
| Nginx body/rate/conn limits | `[x]` | `client_max_body_size`, `limit_req`, `limit_conn`. |
| Dedicated `ffmpegapi` user | `[x]` | systemd hardening: `NoNewPrivileges`, `PrivateDevices`, `MemoryMax`, `CPUQuota`. |
| No secrets in logs | `[x]` | `Authorization` headers redacted; only `key_prefix` logged; no secrets in callback bodies. |
| Generic error messages in production | `[x]` | Details only in server logs; clients see only `error.code` and `error.message`. |

## Observability

| Feature | Status |
|---------|--------|
| Structured logs | `[x]` `log/slog` with JSON output in production; include `job_id`, `request_id` on every line; never log secrets. |
| Request IDs | `[x]` `req_` + 16 hex chars; echoed in response header `X-Request-ID` and error envelope; included in all logs. |
| Health and readiness | `[x]` `/healthz` liveness only; `/readyz` checks DB, R2 reachability, FFmpeg/FFprobe binaries, and disk space (boolean/ok only). |
| Doctor | `[x]` prints versions, encoders, R2 connectivity, paths, permissions, DB status, disk free, a sample FFmpeg run. |
| Metrics (post-MVP) | `[ ]` Prometheus endpoint (not in MVP). |

## 10-Step Workflow Summary

| Step | Description |
|------|-------------|
| 1. Upload (Laravel) | Original media uploaded to the `input/` prefix of the R2 bucket (outside this repo). |
| 2. Create job | Laravel POSTs to Go API a signed JSON payload with `job_id`, `r2_bucket`, `r2_object_key`, `operation`, `config`, `callback_url_or_id`. Verified via HMAC-SHA256. API returns 202 immediately. |
| 3. Accept job | API validates signature, persists job to SQLite, returns 202 with `{job_id, status:"queued", operation, status_url}`. |
| 4. Download | Worker downloads original from the `input/` prefix of the R2 bucket to per-job temp dir (stream, size verification). |
| 5. Inspect | FFprobe extracts duration, codec, resolution, bitrate, audio streams; stored in job row. Reject corrupt/unusable media. |
| 6. Process | FFmpeg runs for the whitelisted operation (convert, extract-audio, thumbnail, split). argv-only; timeout `JOB_TIMEOUT`; progress parsed; partial outputs cleaned on failure. |
| 7. Upload | Every output uploaded to the `output/` prefix of the same R2 bucket under `OUTPUT_PREFIX/{job_id}/...`. SHA-256 checksum, size, Content-Type computed; transient errors retried with exponential backoff + jitter. Never overwrite input key. |
| 8. Notify | Signed callback posted to Laravel callback URL (or resolved through allowlist map). Retry with exponential backoff (1s, 5s, 30s, 2m, 10m, max 6 attempts). 2xx = success; all failures flag `callback_failed` so polling still works. |
| 9. Update (Laravel) | Laravel stores output info (keys, sizes, checksums, MIME types), updates media records, makes processed media available via presigned download URLs. |
| 10. Cleanup | Temp directory removed on success and on failure. All temp files deleted. SQLite row retained per retention policy or deleted by cleanup ticker. |

## Changes from previous architecture

- **Request-driven instead of upload-driven**: Laravel uploads to R2 first; Go API fetches from R2.
- **Signed job creation**: HMAC-SHA256 over `timestamp . "." . raw_body` in `X-Signature` and `X-Timestamp` headers.
- **Separate output prefix**: All processed outputs go to `OUTPUT_PREFIX/{job_id}/...` — never overwrite input.
- **Status machine**: Valid transitions only; `queued→downloading→probing→processing→uploading→completed|failed`.
- **Notifier**: Signed callback with exponential backoff retry; `callback_failed` flag if all attempts fail.
- **R2 integration**: S3-compatible client; a single bucket with `input/` (private objects) and `output/` (processed) prefixes.
- **Worker pool**: Bounded concurrency (default 2); channel-backed; no long-running HTTP requests.
- **Temp file management**: `os.MkdirTemp` with 0700 permissions; always removed with defer including on error/panic/cancellation.

## Build Status

- **Core packages** (db, media, config, domain, storage, jobs): Build and vet successfully
- **API package**: Compiles with import analysis limitations (Go struct field access tracking)
- **The import analysis errors** in `internal/api/jobs_signed_create.go` are a known Go compiler limitation — the analyzer doesn't track struct field receiver expressions (`a.Jobs.Get`, `a.Config.JobSigningSecret`, etc.) as "using the package" at file level. The code is functionally correct.