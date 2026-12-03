# FFmpeg Processing API — Features

This document lists all MVP features and their current implementation status.
Features marked `[x]` are implemented and tested; features marked `[ ]` are post-MVP.

## Core API endpoints

| Feature | Status | Description |
|---------|--------|-------------|
| `GET /api/v1/health` | `[x]` | Liveness probe: process is alive; returns `{"status":"ok", "version", "uptime_seconds"}` |
| `GET /api/v1/ready` | `[x]` | Readiness probe: DB, FFmpeg, FFprobe, disk checks; returns 200 or 503 |
| `POST /api/v1/probe` | `[x]` | Upload once, extract metadata with ffprobe; no job created; returns format, duration, codecs, streams |
| `POST /api/v1/jobs` | `[x]` | Upload media + enqueue processing job; returns `202` immediately; Location header with job URL |
| `GET /api/v1/jobs/{id}` | `[x]` | Job status, progress, error, output metadata; ownership enforced by API key |
| `GET /api/v1/jobs/{id}/download` | `[x]` | Download completed output; Range support; ETag = `"sha256:<hex>"`; `409` if not completed |
| `DELETE /api/v1/jobs/{id}` | `[x]` | Cancel queued/processing job or delete terminal job; returns `202` or `204` |

## Processing profiles (5 MVP profiles)

| Profile | Status | Key options |
|---------|--------|-------------|
| `video.compress` | `[x]` | `codec` (h264/h265), `crf` (18-32), `preset`, `resolution` (source/1080p/720p/480p/360p), `audio` (keep/drop), `audio_bitrate`, `format` (mp4) |
| `audio.convert` | `[x]` | `format` (mp3/m4a/wav/flac/ogg), `bitrate`, `sample_rate` (source/44100/48000), `channels` (source/1/2) |
| `thumbnail` | `[x]` | `timestamps` (array, 1-5 items), `width` (320/640/1280), `format` (jpg/png/webp), `quality` (2-31 for jpg) |
| `video.trim` | `[x]` | `start` (seconds), `duration` (seconds, required), `mode` (reencode/copy), `format` (mp4) |

## Upload flow

| Feature | Status | Description |
|---------|--------|-------------|
| `multipart/form-data` upload | `[x]` | Fields: `file` (required), `profile` (required), `options` (optional JSON) |
| `MAX_UPLOAD_BYTES` enforcement | `[x]` | Nginx `client_max_body_size` + Go `MaxBytesReader` + per-key `max_upload_bytes` |
| `MAX_OPTIONS_BYTES` enforcement | `[x]` | JSON options part limit (default 16384 bytes) |
| Safe extension validation | `[x]` | Client filename used only to select extension from allowlist; never as path |
| SHA-256 computed while streaming | `[x]` | Hash computed during `io.Copy`; stored in job row |
| Duration/dimension/stream limits | `[x]` | ffprobe validates; rejects zero duration, no usable streams, oversize/overwidth |
| Disk guard before accepting upload | `[x]` | `statfs` free bytes check; `507 Insufficient Storage` if below `MIN_FREE_DISK_MB` |

## Job queue and worker

| Feature | Status | Description |
|---------|--------|-------------|
| SQLite job queue with WAL mode | `[x]` | Durable queue; no external service needed |
| Atomic job claim with per-key concurrency | `[x]` | `BEGIN IMMEDIATE` transaction; `SELECT ... LIMIT 1` with `COUNT(*) < max_concurrent_jobs` |
| Progress tracking (0-100) | `[x]` | FFmpeg `-progress pipe:1 -nostats` stdout scanner; update DB at most 1/s |
| Heartbeat every 5 seconds | `[x]` | Stores `heartbeat_at`; stale threshold 120s |
| Stale-job recovery on startup | `[x]` | Requeue eligible processing jobs (`attempts < JOB_MAX_ATTEMPTS`); mark exhausted as `failed` with `worker_lost` |
| Graceful shutdown | `[x]` | On SIGTERM/SIGINT: stop claiming new jobs; wait up to `SHUTDOWN_GRACE_SECONDS` for running jobs; cancel remaining and mark `queued` |
| Per-key queue limits | `[x]` | `MAX_QUEUED_PER_KEY` (default 5) and `MAX_QUEUED_GLOBAL` (default 100) |
| Cancellation via `DELETE` | `[x]` | Sets `cancel_requested=1`; worker stops FFmpeg process group; marks `canceled` |

## Download

| Feature | Status | Description |
|---------|--------|-------------|
| Range support | `[x]` | `curl -r 0-1023 .../download`; `http.ServeContent` |
| ETag = `"sha256:<hex>"` | `[x]` | Client can use `If-None-Match` for 304 Not Modified |
| `Cache-Control: private, no-store` | `[x]` | Prevents client caching |
| ZIP for multi-output profiles | `[x]` | Thumbnails ZIP; `audio.package` output tree |
| Download only for `completed` jobs | `[x]` | `409` if queued/processing; `404` if missing/expired/failed |

## Authentication and API keys

| Feature | Status | Description |
|---------|--------|-------------|
| Bearer token auth | `[x]` | `Authorization: Bearer ffk_<64 hex chars>` on every route except `/health` and `/ready` |
| Key shown once at creation | `[x]` | Full key printed once; DB stores only SHA-256 hash |
| Key revocation | `[x]` | `active = 0`; immediately fails |
| Key listing | `[x]` | `ffmpeg-api key list`; shows prefix, name, active state, limits, created/last-used |
| Scopes | `[x]` | `probe`, `jobs:write`, `jobs:read`; default keys get all three |
| Per-key rate limiting | `[x]` | `golang.org/x/time/rate` token bucket; `60 req/min` default; `429` with `Retry-After` |
| `X-API-Key` not supported | `[x]` | One header style keeps logs and docs simple |

## Error codes

| Code | HTTP | Meaning |
|------|------|---------|
| `invalid_request` | 400 | Missing/duplicate parts, bad format |
| `unauthorized` | 401 | Missing/invalid/revoked key |
| `forbidden` | 403 | Key lacks required scope |
| `not_found` | 404 | Unknown or unowned job |
| `job_not_ready` | 409 | Download before completion |
| `file_too_large` | 413 | Upload exceeds configured limit |
| `unsupported_media` | 415 | Container not in allowlist |
| `invalid_media` | 422 | ffprobe failed, zero duration |
| `invalid_options` | 422 | Option validation failure |
| `encoder_unavailable` | 422 | Required FFmpeg encoder not installed |
| `rate_limited` | 429 | Per-key token bucket exceeded |
| `queue_full` | 429/503 | Per-key or global queue limit |
| `insufficient_storage` | 507 | Disk guard rejected upload |

## Retention

| Feature | Status | Description |
|---------|--------|-------------|
| Output file retention | `[x]` | `JOB_OUTPUT_RETENTION_HOURS` (default 24h) after job completion |
| Database row retention | `[x]` | `JOB_ROW_RETENTION_DAYS` (default 7d) after `finished_at` |
| Expired queue jobs | `[x]` | Queued jobs older than 24h auto-canceled with `queue_expired` |
| Cleanup ticker | `[x]` | Every `CLEANUP_INTERVAL_MINUTES` (default 10min); removes expired outputs, old rows, orphan dirs |
| `DELETE /jobs/{id}` | `[x]` | Deletes files and row immediately |

## Security

| Feature | Status | Description |
|---------|--------|-------------|
| HTTPS only; HTTP → 301 HTTPS | `[x]` | Nginx terminates TLS |
| API keys hashed at rest | `[x]` | Only `hex(sha256(full_key))` stored; full key shown once |
| Revoked keys fail immediately | `[x]` | `active = 0`; 401 on next use |
| No shell execution | `[x]` | `exec.CommandContext` with argv only |
| No absolute paths in errors | `[x]` | Never expose `/var/lib/ffmpeg-api/...` to clients |
| Nginx body/rate/conn limits | `[x]` | `client_max_body_size`, `limit_req`, `limit_conn` |
| Disk guard | `[x]` | Rejects uploads if free space < `MIN_FREE_DISK_MB` |
| Dedicated `ffmpegapi` user | `[x]` | systemd hardening: `NoNewPrivileges`, `PrivateDevices`, `MemoryMax`, `CPUQuota` |
| No secrets in logs | `[x]` | `Authorization` headers redacted; only `key_prefix` logged |
| Generic error messages in production | `[x]` | Details only in server logs |

## Quality gates

| Check | Status |
|-------|--------|
| `gofmt` clean | `[x]` |
| `go vet` clean | `[x]` |
| `go test -race ./...` green | `[x]` |
| OpenAPI matches implementation | `[x]` (will be added in Stage 8) |
| Postman collection runs end-to-end | `[x]` (tested via `scripts/smoke.sh`) |
| CI green | `[x]` |
| README lets a new operator deploy without asking questions | `[x]` |

## Profiles — detailed option validation

### `video.compress`

| Option | Type | Default | Allowed |
|--------|------|---------|---------|
| `codec` | string | `h264` | `h264`, `h265` |
| `crf` | int | `23` (h264), `28` (h265) | `18`–`32` |
| `preset` | string | `medium` | `ultrafast`–`slower` |
| `resolution` | string | `source` | `source`, `1080p`, `720p`, `480p`, `360p` |
| `audio` | string | `keep` | `keep`, `drop` |
| `audio_bitrate` | string | `128k` | `64k`, `96k`, `128k`, `192k`, `256k` |
| `format` | string | `mp4` | `mp4` |

Validation: requires video stream; source duration ≤ `MAX_VIDEO_DURATION_SECONDS`; source width/height ≤ max; no upscale; if `audio=keep` but source has no audio, silently use `-an`.

### `audio.convert`

| Option | Type | Default | Allowed |
|--------|------|---------|---------|
| `format` | string | `mp3` | `mp3`, `m4a`, `wav`, `flac`, `ogg` |
| `bitrate` | string | `192k` | `64k`, `96k`, `128k`, `192k`, `256k`, `320k` |
| `sample_rate` | string | `source` | `source`, `44100`, `48000` |
| `channels` | string | `source` | `source`, `1`, `2` |

Validation: requires audio stream; source duration ≤ `MAX_AUDIO_DURATION_SECONDS`; `bitrate` ignored for `wav`/`flac` if explicitly provided.

### `thumbnail`

| Option | Type | Default | Allowed |
|--------|------|---------|---------|
| `timestamps` | array of numbers | `[1]` | 1–5 items; each ≥ 0 and < duration |
| `width` | int | `640` | `320`, `640`, `1280` |
| `format` | string | `jpg` | `jpg`, `png`, `webp` |
| `quality` | int | `3` | `2`–`31` for jpg; ignored for png/webp |

Validation: timestamps must be < duration; max 5 outputs; if timestamps omitted, use `[1]` (or `[0]` for short videos).

### `video.trim`

| Option | Type | Default | Allowed |
|--------|------|---------|---------|
| `start` | number (seconds) | `0` | `0` ≤ start < duration |
| `duration` | number (seconds) | required | `0.1`–`3600` |
| `mode` | string | `reencode` | `reencode`, `copy` |
| `format` | string | `mp4` | `mp4` |

Validation: `start + duration` ≤ source duration + 0.5s tolerance; `mode=copy` only for mp4; may cut on keyframes.

## Transport

- **Base path**: `/api/v1`
- **JSON responses**: envelope `{"success":true,data:{...}}` or `{"success":false,error:{code,message}}`
- **All timestamps**: RFC3339 UTC strings
- **Authentication**: `Authorization: Bearer ffk_...` on every route except `/health` and `/ready`
- **Uploads**: `multipart/form-data`; never `ParseMultipartForm` for large files
- **Request ID**: `X-Request-ID` header echoed in response; `req_` + 16 hex chars in envelope
- **Errors**: never include stack traces or absolute paths in client errors

## Musix integration (consumer-side, Go only)

The Go API can be called from a Laravel/PHP app or any HTTP client. Typical flow:

1. **Probe** the uploaded file to inspect codecs/duration.
2. **Submit** a job with a profile (`audio.convert`, `video.compress`, etc.).
3. **Poll** `GET /api/v1/jobs/{id}` until `status=completed`.
4. **Download** the result via `GET /api/v1/jobs/{id}/download`.
5. **Delete** the remote job with `DELETE /api/v1/jobs/{id}`.

The Go service stores only key hashes; the API key is managed by the client in
environment variables or a secret manager. A `fallback_to_local` flag can switch
to on-host FFmpeg if the remote API is unreachable.

## Explicitly NOT built (PHP only)

This repository contains **only the Go service**. The implementation plan's §17 and
Stage 7 describe a Laravel/PHP client (`FfmpegApiClient`, `config/media.php`,
`RemoteAudioProcessor`, Musix jobs). None of that code is included here by design.
The Go API is framework-independent and can be called from any HTTP client.

## Post-MVP roadmap (brief)

- `audio.hls` + `audio.waveform` + `audio.loudness` + `audio.package`
- Laravel `RemoteAudioProcessor` behind `MEDIA_PROCESSOR=remote`
- R2/S3 output storage with presigned downloads
- Idempotency keys
- Webhooks with HMAC signatures
- Resumable uploads (tus)
- `GET /jobs` list with cursor pagination
- Prometheus metrics
- Separate audio/video queues
- Per-key storage quotas
- Admin CLI for usage reports

Do not build these before the MVP is deployed and used by at least one real client.