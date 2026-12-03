# FFmpeg Processing API — Architecture

## Overview

A standalone Go + FFmpeg + FFprobe + SQLite + Nginx + systemd media-processing API.
The service is **framework-independent**: any HTTP client (Laravel/PHP, Postman,
curl, custom apps) can call it, but this repository contains only the Go binary
— no PHP code is included.

The architecture follows a clean separation of concerns across packages, with
the HTTP API, job queue, FFmpeg execution, and storage all clearly delimited.

## High-level diagram

```mermaid
flowchart TB
    subgraph CLIENT["Remote applications"]
        LARAVEL["Laravel / PHP / WordPress"]
        POSTMAN["Postman (Windows)"]
        CURL["curl / CLI"]
    end

    subgraph EDGE["VPS edge - Nginx"]
        NGINX["Nginx<br/>TLS, body limit, IP rate limit,<br/>reverse proxy"]
    end

    subgraph APP["Go service (systemd binary)"]
        API["HTTP API<br/>auth, validation, handlers"]
        QUEUE["Job manager<br/>SQLite queue"]
        WORKER["Worker pool<br/>concurrency = 1"]
        PROBE["FFprobe wrapper"]
        FFMPEG["FFmpeg runner<br/>argv only, process group kill"]
        CLEAN["Cleanup ticker<br/>expired files + rows"]
    end

    subgraph DATA["Local persistence"]
        DB[("SQLite<br/>api_keys + jobs")]
        UPLOADS[("uploads/<job_id>/input.*")]
        OUTPUTS[("outputs/<job_id>/output.*")]
        TEMP[("temp/<job_id>/")]
    end

    subgraph MEDIA["Media tools"]
        FFPROBE["ffprobe"]
        FFBIN["ffmpeg"]
    end

    CLIENT -->|"HTTPS + Bearer API key"| NGINX
    NGINX -->|"127.0.0.1:8080"| API
    API -->|"validate + persist upload"| UPLOADS
    API -->|"INSERT queued job"| DB
    API -->|"ffprobe validation"| PROBE
    PROBE --> FFPROBE
    QUEUE -->|"claim job (transaction)"| DB
    WORKER --> QUEUE
    WORKER -->|"run job"| FFMPEG
    FFMPEG --> FFBIN
    FFMPEG -->|"write result"| TEMP
    TEMP -->|"atomic move"| OUTPUTS
    WORKER -->|"status, progress, error"| DB
    CLEAN -->|"delete expired"| OUTPUTS
    CLEAN -->|"delete expired rows"| DB
```

## Component responsibilities

| Component | Responsibility |
|-----------|----------------|
| **HTTP API** | Authentication, rate limiting, upload streaming, validation, job creation, status, download, delete, health |
| **SQLite** | Durable job queue and API-key registry. WAL mode. No external queue needed. |
| **Job manager** | Claims queued jobs atomically, enforces concurrency, recovers stale jobs |
| **Worker** | Runs one FFmpeg/FFprobe pipeline per job, tracks progress, handles cancellation |
| **FFprobe wrapper** | Extracts duration, streams, codecs, dimensions, sample rate, channels |
| **FFmpeg runner** | Executes allowlisted argv arrays with timeout, process-group cleanup, stderr capture |
| **Storage layer** | Streams uploads to disk, computes SHA-256, atomically moves outputs, builds ZIPs, cleans up |
| **Cleanup ticker** | Deletes expired outputs and old rows; sweeps orphan temp directories |
| **Nginx** | TLS termination, body/rate/connection limits, reverse proxy to Go binary |

## Technology choices

- **Go 1.23+** — stdlib only; no CGO, no framework dependency
- **`modernc.org/sqlite`** — pure-Go SQLite driver; WAL mode; max 4 open conns
- **`golang.org/x/time/rate`** — per-key token-bucket rate limiter
- **`net/http`** — ServeMux with method patterns; middleware chain
- **FFmpeg/FFprobe** — invoked via `exec.CommandContext` with argv slices only (no shell)
- **Nginx** — TLS, body limits, `limit_req`/`limit_conn`, proxy to `127.0.0.1:8080`
- **systemd** — service user `ffmpegapi`, `MemoryMax`, `CPUQuota`, `NoNewPrivileges`, `PrivateDevices`

## Key design decisions (from the plan)

1. **No arbitrary FFmpeg execution** — clients choose a named profile and a validated,
   typed option set only.
2. **No shell execution** — every FFmpeg/FFprobe call uses `exec.CommandContext` with an
   argv slice.
3. **Upload → persist → enqueue → return 202 immediately** — never keep an HTTP request
   open while media is processed.
4. **Do not run FFmpeg or the API as root** — dedicated `ffmpegapi` user with systemd hardening.
5. **SQLite is the MVP database** — WAL mode; no Redis, PostgreSQL, RabbitMQ.
6. **No web UI** — JSON API + CLI only.
7. **No CGO** — pure-Go SQLite binary builds and runs easily on the VPS.
8. **HLS, R2, webhooks, multi-tenant admin are post-MVP** — must not delay the MVP.

## Repository layout (key directories)

```
ffmpeg-api/
├── cmd/ffmpeg-api/          # main.go + serve.go + worker.go + doctor.go + key.go
├── internal/                # all application code (no external deps)
│   ├── api/                # HTTP handlers, router, middleware
│   ├── auth/              # API-key generation/hash/verify, per-key rate limiter
│   ├── config/            # env loading + validation + directory creation
│   ├── db/                # SQLite open/pragmas/pool + job repository
│   ├── domain/            # Job, Profile, ValidatedOptions types
│   ├── media/             # ffprobe, ffmpeg runner, args builders, profiles
│   ├── jobs/              # worker pool, claim loop, job runner, registry
│   ├── storage/           # paths, upload streaming, output move, ZIP, cleanup
│   ├── version/           # build version string
│   └── httpx/             # neutral transport helpers (avoids import cycles)
├── internal/db/migrations/  # embedded SQL migrations
├── deploy/                # systemd unit, Nginx config, env.example, install script
├── scripts/               # dev.sh, gen-fixtures.sh, smoke.sh, deploy.sh
├── go.mod / go.sum
├── .gitignore             # ffmpeg-processing-api-implementation-plan.md is ignored
└── README.md              # quick-start, API contract, deployment, security
```

## Process model

- `ffmpeg-api serve` starts the HTTP server, the cleanup ticker, and the worker pool
- `ffmpeg-api worker` starts only the worker pool (use when API and processing must
  be restarted independently)
- Both processes share the same SQLite database and directories; WAL mode makes this safe
- For the MVP, run one `serve` process with `WORKER_CONCURRENCY=1`
- On a 2 GB VPS, one 1080p x264 job can use 1–1.5 GB; keep concurrency 1

## Upload and job lifecycle

```mermaid
sequenceDiagram
    participant C as Client
    participant N as Nginx
    participant A as Go API
    participant D as SQLite
    participant W as Worker
    participant F as FFmpeg

    C->>N: POST /api/v1/jobs (multipart)
    N->>A: streamed body
    A->>A: auth + rate limit + size limits
    A->>A: stream file to uploads/{job_id}/input.ext
    A->>A: SHA-256 + ffprobe validation
    alt invalid media or options
        A->>A: delete upload
        A-->>C: 422 / 415
    else valid
        A->>D: INSERT job (queued)
        A-->>C: 202 {job_id, status:"queued"}
    end
    W->>D: claim queued job (BEGIN IMMEDIATE)
    W->>F: exec argv with timeout
    F-->>W: progress on stdout, errors on stderr
    W->>D: update progress + heartbeat
    F-->>W: exit 0
    W->>W: move output, compute SHA-256
    W->>D: status=completed, output metadata
    C->>A: GET /api/v1/jobs/{id}
    A-->>C: status=completed + download_url
    C->>A: GET /api/v1/jobs/{id}/download
    A-->>C: file bytes (Range supported)
```

## Failure behavior

- If the upload is invalid, no job row is created and the temp file is deleted.
- If FFmpeg fails, the job becomes `failed` with a safe error code/message; the full
  stderr tail is logged server-side only.
- If the process is killed or the VPS reboots, stale `processing` jobs are requeued
  once (if attempts remain) or marked failed.
- If the client disconnects during upload, the handler stops reading and deletes
  the partial file.
- If the disk is full, new uploads are rejected with `507 Insufficient Storage`
  before writing.
- If the service is shutting down, it stops claiming jobs and returns running jobs
  to `queued` so they can resume.

## Status transitions

```text
queued ──claim──> processing ──success──> completed
   │                   │
   │                   ├──ffmpeg error──> failed
   │                   ├──timeout───────> failed
   │                   ├──cancel────────> canceled
   │                   └──shutdown──────> queued (resume)
   │
   └──cancel/delete──> canceled
```

Rules:
- Only `queued` → `processing` via the claim query.
- Only the worker that owns the job may update `progress`/`heartbeat`.
- Terminal jobs never return to `processing` except via explicit stale recovery.
- `completed` requires a non-empty `output_path`, `output_size`, `output_mime`,
  `output_sha256`.
- `failed` requires `error_code` and a safe `error_message`.

## Retention

- On terminal state, set `expires_at = finished_at + JOB_OUTPUT_RETENTION_HOURS`.
- Cleanup ticker deletes output files when `expires_at < now` and clears `output_path`.
- Rows are deleted when `finished_at < now - JOB_ROW_RETENTION_DAYS`.
- `DELETE /jobs/{id}` deletes files and the row immediately.
- Queued jobs older than 24 hours are canceled by cleanup with `error_code = 'queue_expired'`.

## Security and resource limits

- **Authentication** — Bearer API keys, SHA-256 hashed at rest, per-key revocation
- **Upload size** — Nginx `client_max_body_size` + Go `MaxBytesReader` + per-key `max_upload_bytes`
- **File validation** — Extension allowlist + ffprobe + duration/dimension/stream checks
- **Command injection** — No shell; argv arrays; allowlisted profiles; validated enums/numbers only
- **Path traversal** — Server-generated job IDs and paths; client filename used only for a safe extension
- **SSRF** — No URL/remote input in the MVP; `-protocol_whitelist file`
- **CPU** — Worker concurrency 1 by default; systemd `CPUQuota`; per-job timeout
- **Memory** — systemd `MemoryMax`; one heavy job at a time
- **Disk** — Disk guard, upload cap, retention cleanup, queue cap
- **Network** — Go binds `127.0.0.1`; only Nginx exposes 443
- **Isolation** — Dedicated `ffmpegapi` user; systemd hardening; no root
- **Rate limiting** — Per-key token bucket + Nginx IP limit
- **Abuse** — Queue limits, max duration/dimensions, max 5 thumbnails, output retention
- **Secrets** — API keys hashed; env file mode `0640`; no secrets in logs
- **Errors** — Generic messages in production; details only in logs
- **Dependencies** — Minimal; `go vet`, tests, and periodic updates

## Observability

- **Structured logs** — `log/slog` with JSON output in production; include request/job IDs
- **Request IDs** — `req_` + 16 hex chars; echoed in response header and error envelope; included in all logs
- **Health and readiness** — `/health` liveness only; `/ready` DB/FFmpeg/dir/disk checks (boolean/ok only)
- **Doctor** — prints versions, encoders, paths, permissions, DB status, disk free, a sample FFmpeg run
- **Metrics (post-MVP optional)** — Prometheus endpoint (not in MVP)

## Local development (WSL2 Ubuntu + Postman on Windows)

- Install FFmpeg, Go 1.23+, sqlite3 in WSL
- Clone project inside WSL filesystem (not `/mnt/c`)
- `cp .env.example .env.local`; `mkdir -p var/database var/uploads var/outputs var/temp`
- `./scripts/dev.sh` starts API + worker
- Create a local key: `go run ./cmd/ffmpeg-api key create --name dev`
- Postman: import `postman/FFmpeg API.postman_collection.json`; set `baseUrl` =
  `http://127.0.0.1:8080`; set `apiKey` = the `ffk_...` key

## VPS deployment

- OS: Ubuntu 24.04 LTS
- `sudo apt install -y ffmpeg nginx certbot python3-certbot-nginx sqlite3 curl ufw`
- Go 1.23+ from official tarball
- `useradd --system --home /var/lib/ffmpeg-api --shell /usr/sbin/nologin ffmpegapi`
- Directory structure (see §6 of the plan)
- Build: `CGO_ENABLED=0 go build -trimpath -o /opt/ffmpeg-api/bin/ffmpeg-api ./cmd/ffmpeg-api`
- systemd unit: `/etc/systemd/system/ffmpeg-api.service`
- Nginx: reverse proxy to `127.0.0.1:8080`; TLS via certbot; DNS-only (grey cloud) for large uploads
- Firewall: ufw allow 22/tcp, 80/tcp, 443/tcp; deny incoming
- Verify: `systemctl is-active ffmpeg-api`; `curl -fsS https://ffmpeg.example.com/api/v1/health`
- Reboot test: service starts on boot and survives a reboot

## Post-MVP roadmap (brief)

- `audio.hls` + `audio.waveform` + `audio.loudness` + `audio.package` (Musix profiles)
- Laravel `RemoteAudioProcessor` (replace local FFmpeg on app host)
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