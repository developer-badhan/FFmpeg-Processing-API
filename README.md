# FFmpeg Processing API

A standalone Go + FFmpeg + FFprobe + SQLite media-processing API service. It supports both **direct multipart media uploads** (`POST /api/v1/jobs`, `POST /api/v1/probe`) and **HMAC-SHA256 signed job requests** (`POST /v1/jobs`), backed by an asynchronous SQLite job queue, bounded worker pool, strict option validation, and hardened systemd/Nginx deployment configs.

The service is framework-independent and can be called from any HTTP client (curl, Postman, Laravel/PHP, custom services).

---

## Features

- **Liveness & Readiness Probes**: Public `GET /healthz` (`/api/v1/health`) and `GET /readyz` (`/api/v1/ready`) verifying SQLite connectivity, `ffmpeg`/`ffprobe` binaries, writable runtime directories, and minimum free disk space.
- **Media Probing**: `POST /api/v1/probe` (also `/v1/probe` and `/probe`) streams an uploaded file to temporary storage, extracts format/duration/stream/codec metadata via `ffprobe`, and deletes the temp file immediately without creating a job.
- **Two Job Submission Modes**:
  - **Multipart Upload** (`POST /api/v1/jobs`, Bearer API key): Streams media directly to disk with SHA-256 hashing, validates media & options, enforces `MAX_UPLOAD_BYTES`, disk guard (`MIN_FREE_DISK_MB`), and per-key/global queue limits, and returns `202 Accepted`.
  - **HMAC-Signed Job Creation** (`POST /v1/jobs`, `X-Signature` + `X-Timestamp`): Verifies HMAC-SHA256 over `X-Timestamp + "." + raw_body` with a 5-minute replay window, callback URL host allowlist (`CALLBACK_HOST_ALLOWLIST`), and idempotent job IDs.
- **Whitelisted Processing Profiles** (argv-only `exec.CommandContext`, `-nostdin`, `-protocol_whitelist file`, no shell execution):
  - `video.compress`: H.264 / H.265 MP4 encoding (`crf`, `preset`, `resolution`, `audio`, `audio_bitrate`)
  - `audio.convert`: Convert to `mp3`, `m4a`, `wav`, `flac`, or `ogg` (`bitrate`, `sample_rate`, `channels`)
  - `thumbnail`: Extract 1–5 frame images (`timestamps`, `width`, `format` jpg/png/webp, `quality`) — single image or ZIP archive
  - `video.trim`: Cut clips (`start`, `duration`, `mode` reencode/copy, `format`)
  - `audio.hls`: Adaptive HLS tree in one job — master playlist + per-quality segments (`qualities` default `64k/128k/256k`, `segment_seconds`, `include_waveform`, `include_loudness`)
- **Durable SQLite Queue & Worker Pool**:
  - Pure-Go SQLite (`modernc.org/sqlite`) with WAL mode and idempotent schema migrations/reconciliation.
  - Atomic `ClaimOne` with per-key concurrency enforcement, `-progress pipe:1` progress tracking (0–100%), 5-second worker heartbeats, stale-job recovery, and graceful shutdown re-queuing.
- **Download & Lifecycle Management**:
  - `GET /v1/jobs/{id}` & `GET /api/v1/jobs/{id}` for status, progress, errors, and output metadata.
  - `GET /v1/jobs/{id}/download` & `GET /api/v1/jobs/{id}/download` with HTTP `Range` support (`206 Partial Content`), `ETag: "sha256:<hex>"`, and `Cache-Control: private, no-store`.
  - `DELETE /v1/jobs/{id}` & `DELETE /api/v1/jobs/{id}` to cancel queued/active jobs (killing the FFmpeg process group) or delete terminal jobs and files immediately.
- **API Key Auth & Rate Limiting**:
  - `ffk_<64 hex chars>` keys shown once at creation and stored as SHA-256 hashes in SQLite.
  - Supports `Authorization: Bearer <key>` (case-insensitive `Bearer`) and `X-API-Key: <key>`.
  - Scope enforcement (`probe`, `jobs:write`, `jobs:read`) and per-key token-bucket rate limiting (`429` with `Retry-After`).
- **Retention Cleanup & Diagnostics**:
  - Periodic cleanup ticker + `cleanup` CLI command for expired outputs, old DB rows, stale queued jobs, and orphan directories.
  - `doctor` CLI command checking binaries, encoders, directories, database migrations, and free disk space.

---

## Prerequisites

- **Go** 1.23+ (see `go.mod`)
- **FFmpeg & FFprobe** installed and on `PATH` (with encoders such as `libx264`, `aac`, `libmp3lame`, `flac`, `libvorbis`, `libwebp`)
- **Make**, **curl**, **jq**, **openssl** (optional for fixtures/smoke tests/HMAC signing)

On Ubuntu/Debian:

```bash
sudo apt update
sudo apt install -y ffmpeg curl jq git make openssl
```

---

## Clone & Local Setup

### 1. Clone the repository

```bash
git clone https://github.com/developer-badhan/FFmpeg-Processing-API.git
cd FFmpeg-Processing-API
```

### 2. Configure environment variables

Copy `.env.example` to `.env.local` (all CLI commands and `scripts/dev.sh` automatically load `.env.local`):

```bash
cp .env.example .env.local
```

Generate signing secrets if you plan to test `POST /v1/jobs`:

```bash
openssl rand -hex 32
```

Set `JOB_SIGNING_SECRET` and `CALLBACK_SIGNING_SECRET` in `.env.local` (leave `R2_*` blank for local-file mode).

### 3. Start the API + worker

```bash
./scripts/dev.sh
# or: make run
# or: make dev   (hot reload — edit any .go file and the server auto-restarts)
```

`scripts/dev.sh` automatically:
1. Resolves the repo root and safely loads `.env.local` (handling comments, quotes, and CRLF line endings).
2. Creates `./storage/database`, `./storage/app/private/{originals,outputs,streams}`, and `./storage/app/temp`.
3. Runs idempotent SQLite migrations (`go run ./cmd/ffmpeg-api migrate`).
4. Checks for existing API keys and creates an initial `dev` key automatically if none exist (printing the `ffk_...` secret once).
5. Starts `go run ./cmd/ffmpeg-api serve` (or, with `make dev`, runs it under [Air](https://github.com/air-verse/air) via `go run` for hot reload — nothing installed globally).

> **Hot reload (`make dev`):** Air is executed with `go run github.com/air-verse/air@latest` (the `npx` equivalent for Go), so no global install is needed. It rebuilds and gracefully restarts the server on every `.go` change. Config lives in `.air.toml`.

### 4. Generate an API key manually (any time)

```bash
make key
# or with custom limits:
go run ./cmd/ffmpeg-api key create --name postman --rate-limit 600 --max-concurrent 2
```

Save the printed `ffk_...` key immediately — only its SHA-256 hash is stored in SQLite.

### 5. Generate test fixtures (if `testdata/` is empty)

```bash
make fixtures
# or: ./scripts/gen-fixtures.sh
```

This creates `testdata/sample.mp4`, `testdata/sample.mp3`, `testdata/sample-video.mp4`, `testdata/sample.flac`, and `testdata/corrupt.bin`.

---

## Scripts Usage

| Script | Purpose | Usage |
|---|---|---|
| `scripts/dev.sh` | Load `.env.local`, create `storage/` dirs, run idempotent migrations, ensure a `dev` API key exists, and start the API + worker | `./scripts/dev.sh` |
| `scripts/gen-fixtures.sh` | Generate local audio/video/corrupt test files under `testdata/` using `ffmpeg` | `./scripts/gen-fixtures.sh` |
| `scripts/smoke.sh` | End-to-end acceptance test (`/healthz`, `/readyz`, `/api/v1/probe`, `POST /api/v1/jobs`, poll, download, `ffprobe`, delete). Auto-creates a `smoke` key if `FFMPEG_API_KEY` is unset | `FFMPEG_API_KEY=ffk_... ./scripts/smoke.sh` |
| `scripts/deploy.sh` | Build static `CGO_ENABLED=0` binary and atomically install to `/opt/ffmpeg-api/bin/ffmpeg-api` on VPS | `sudo REPO_DIR=/opt/ffmpeg-api scripts/deploy.sh` |
| `deploy/install.sh` | One-time Ubuntu 24.04 VPS setup (packages, `ffmpegapi` user, `/var/lib/ffmpeg-api`, `/etc/ffmpeg-api`) | `sudo bash deploy/install.sh` |

---

## Makefile Usage

| Target | Command | Description |
|---|---|---|
| `make run` | `./scripts/dev.sh` | Start local development server with `.env.local` |
| `make dev` | `AIR=1 ./scripts/dev.sh` | Start local server with **hot reload** (Air via `go run`, no global install — edit any `.go` file and the server auto-rebuilds/restarts) |
| `make build` | `CGO_ENABLED=0 go build ...` | Build static binary at `bin/ffmpeg-api` |
| `make test` | `go test ./...` | Run all unit and integration tests |
| `make test-race` | `go test -race ./...` | Run all tests with the Go race detector |
| `make fmt` | `gofmt -w .` | Format all Go source files |
| `make lint` | `gofmt -l . && go vet ./...` | Check formatting and run `go vet` |
| `make migrate` | `go run ./cmd/ffmpeg-api migrate` | Apply idempotent SQLite migrations |
| `make doctor` | `go run ./cmd/ffmpeg-api doctor` | Check FFmpeg/FFprobe, encoders, dirs, DB, disk |
| `make key` | `go run ./cmd/ffmpeg-api key create ...` | Create an API key (`KEY_NAME`, `RATE_LIMIT`, `MAX_CONCURRENT` overrides supported) |
| `make key-list` | `go run ./cmd/ffmpeg-api key list` | List API key prefixes, scopes, and usage |
| `make cleanup` | `go run ./cmd/ffmpeg-api cleanup` | Run one retention cleanup pass |
| `make fixtures` | `./scripts/gen-fixtures.sh` | Generate `testdata/` media fixtures |
| `make smoke` | `./scripts/smoke.sh` | Run live curl smoke test against running server |
| `make clean` | `rm -rf bin var testdata` | Remove built binary, local DB/media, and fixtures |
| `make help` | — | Print available Makefile targets |

---

## CLI Subcommands

```bash
go run ./cmd/ffmpeg-api serve [--no-worker]   # Start HTTP API + in-process worker pool
go run ./cmd/ffmpeg-api worker                # Start standalone worker pool only
go run ./cmd/ffmpeg-api migrate               # Apply embedded SQLite migrations & reconcile schema
go run ./cmd/ffmpeg-api doctor                # Diagnose binaries, encoders, dirs, DB, and disk space
go run ./cmd/ffmpeg-api cleanup [--dry-run]   # Run retention cleanup (or preview with --dry-run)
go run ./cmd/ffmpeg-api key create --name dev --rate-limit 600 --max-concurrent 2
go run ./cmd/ffmpeg-api key list
go run ./cmd/ffmpeg-api key revoke --prefix ffk_ab12cd34
go run ./cmd/ffmpeg-api version
```

---

## API Endpoints & Testing with Curl / Postman

### Endpoints

| Method | Path | Auth / Scope | Description |
|---|---|---|---|
| `GET` | `/healthz` (also `/api/v1/health`) | None | Liveness probe (`status`, `version`, `uptime_seconds`) |
| `GET` | `/readyz` (also `/api/v1/ready`) | None | Readiness probe (`database`, `ffmpeg`, `ffprobe`, `disk`) |
| `POST` | `/api/v1/probe` (also `/v1/probe`, `/probe`) | Bearer / `X-API-Key` (`probe`) | Inspect uploaded media via `ffprobe` (no job created) |
| `POST` | `/api/v1/jobs` | Bearer / `X-API-Key` (`jobs:write`) | Upload media via `multipart/form-data` (`file`, `profile`, `options`) → `202 Accepted` |
| `POST` | `/v1/jobs` | HMAC-SHA256 (`X-Signature`, `X-Timestamp`) | Submit signed R2 job JSON payload → `202 Accepted` (idempotent `200` on repeat `job_id`) |
| `GET` | `/v1/jobs/{id}` (also `/api/v1/jobs/{id}`) | Bearer / `X-API-Key` (`jobs:read`) | Poll job status, progress, errors, and output metadata |
| `GET` | `/v1/jobs/{id}/download` (also `/api/v1/jobs/{id}/download`) | Bearer / `X-API-Key` (`jobs:read`) | Download completed output (`Range` and `ETag` supported) |
| `DELETE` | `/v1/jobs/{id}` (also `/api/v1/jobs/{id}`) | Bearer / `X-API-Key` (`jobs:write`) | Cancel queued/active job or delete terminal job immediately |

All JSON responses follow the standard envelope:
- Success: `{"success":true,"data":{...}}`
- Error: `{"success":false,"error":{"code":"...","message":"..."},"request_id":"req_..."}`

### Quick Curl Examples

Each command below is self-contained (with literal URLs) so you can paste it directly into **Git Bash**, **macOS/Linux**, or **Bruno / Postman (Import cURL)**.

> If you don't have a sample file yet, run `./scripts/gen-fixtures.sh` to create `testdata/sample.mp4`.

```bash
# 1. Health & readiness
curl -X GET "http://127.0.0.1:8080/healthz"
curl -X GET "http://127.0.0.1:8080/readyz"

# 2. Probe a local file
curl -X POST "http://127.0.0.1:8080/api/v1/probe" \
  -H "Authorization: Bearer ffk_your_generated_key_here" \
  -F "file=@testdata/sample.mp4"

# 3. Submit a multipart compression job (copy data.job_id from the response)
curl -X POST "http://127.0.0.1:8080/api/v1/jobs" \
  -H "Authorization: Bearer ffk_your_generated_key_here" \
  -F "file=@testdata/sample.mp4" \
  -F "profile=video.compress" \
  -F 'options={"codec":"h264","crf":28,"resolution":"480p"}'

# 4. Poll job status
curl -X GET "http://127.0.0.1:8080/v1/jobs/job_your_job_id_here" \
  -H "Authorization: Bearer ffk_your_generated_key_here"

# 5. Download completed output (supports Range)
curl -X GET "http://127.0.0.1:8080/v1/jobs/job_your_job_id_here/download" \
  -H "Authorization: Bearer ffk_your_generated_key_here" \
  -o output.mp4

# 6. Delete job
curl -X DELETE "http://127.0.0.1:8080/v1/jobs/job_your_job_id_here" \
  -H "Authorization: Bearer ffk_your_generated_key_here"
```

### Postman Setup Tips

1. Set environment variable `baseUrl` = `http://127.0.0.1:8080` (or `http://<wsl-ip>:8080` from Windows).
2. Set `apiKey` = the `ffk_...` value printed by `make key` or `./scripts/dev.sh` (without surrounding quotes).
3. In request **Authorization**, choose **Bearer Token** with `{{apiKey}}` (or pass header `X-API-Key: {{apiKey}}`).
4. For `POST /api/v1/jobs`, use **Body → form-data** with keys `file` (File), `profile` (e.g. `video.compress`, `audio.convert`, `thumbnail`, `video.trim`), and `options` (JSON string).
5. For `POST /v1/jobs` (HMAC-signed), compute `HMAC-SHA256` hex over `"<unix_timestamp>.<raw_json_body>"` using `JOB_SIGNING_SECRET` and pass `X-Timestamp` and `X-Signature`.

---

## Project Structure & Files

```text
.
├── .env.example                          # Default environment variables template
├── .env.local                            # Local dev env overrides (gitignored)
├── .air.toml                             # Air hot-reload config for `make dev`
├── Makefile                              # Build, test, lint, migrate, key, and dev shortcuts
├── README.md                             # Project documentation (this file)
├── LICENSE                                 # MIT license text
├── run.md                                # Local WSL2/Windows/Postman runbook
├── go.mod / go.sum                       # Go module definition (modernc.org/sqlite, x/time)
├── cmd/ffmpeg-api/
│   ├── main.go                           # CLI entrypoint and subcommand dispatch
│   ├── serve.go                          # HTTP server, worker pool, cleanup ticker, graceful shutdown
│   ├── worker.go                         # Standalone worker pool process
│   ├── migrate.go                        # Database migration CLI command
│   ├── doctor.go                         # Installation diagnostics (binaries, encoders, dirs, DB, disk)
│   ├── cleanup.go                        # One-shot retention cleanup CLI command (--dry-run supported)
│   └── key.go                            # API key management (create, list, revoke)
├── internal/
│   ├── api/
│   │   ├── app.go                        # Shared handler dependencies
│   │   ├── router.go                     # Route registration (/v1, /api/v1, /healthz, /readyz)
│   │   ├── health.go                     # Liveness & readiness handlers
│   │   ├── probe.go                      # Multipart media probe handler
│   │   ├── jobs_create.go                # Multipart job submission handler (POST /api/v1/jobs)
│   │   ├── jobs_signed_create.go         # HMAC-SHA256 signed job creation handler (POST /v1/jobs)
│   │   ├── jobs_status.go                # Job status polling handler
│   │   ├── jobs_download.go              # Output download handler with Range & ETag
│   │   ├── jobs_delete.go                # Job cancellation & deletion handler
│   │   ├── errors.go                     # Error code → HTTP status mapping
│   │   └── middleware/
│   │       ├── auth.go                   # Bearer / X-API-Key authentication & scope check
│   │       ├── accesslog.go              # Structured HTTP access logging
│   │       ├── recover.go                # Panic recovery middleware
│   │       └── requestid.go              # X-Request-ID generation/propagation
│   ├── auth/
│   │   ├── keys.go                       # ffk_ key generation, SHA-256 hashing, constant-time verify
│   │   ├── store.go                      # SQLite API key CRUD + last_used_at updates
│   │   ├── scopes.go                     # Scope constants and checks
│   │   └── limiter.go                    # Per-key token-bucket rate limiter & idle janitor
│   ├── config/
│   │   └── config.go                     # Env & .env.local loader, validation, directory setup
│   ├── db/
│   │   ├── db.go                         # SQLite WAL connection pool setup
│   │   ├── migrate.go                    # Embedded SQL migration runner & idempotent schema reconciliation
│   │   ├── jobs.go                       # Job repository (insert, claim, progress, heartbeat, cleanup)
│   │   └── migrations/
│   │       ├── 0001_init.sql             # Initial api_keys and jobs schema
│   │       └── 0002_ensure_indexes.sql   # Idempotent index verification
│   ├── domain/
│   │   ├── job.go                        # Job, Output, Error, JobStatus & state machine types
│   │   ├── options.go                    # Strict JSON option decoding
│   │   ├── probe.go                      # Normalized FFprobe metadata types
│   │   └── profile.go                    # Processing profile interfaces
│   ├── httpx/
│   │   ├── context.go                    # Request ID & API key context helpers
│   │   └── response.go                   # Standard JSON success/error envelope writers
│   ├── jobs/
│   │   ├── manager.go                    # Worker pool, claim loop, stale-job recovery
│   │   ├── runner.go                     # Job execution pipeline (probe, validate, ffmpeg, store)
│   │   ├── progress.go                   # FFmpeg -progress line parser & percentage clamping
│   │   └── registry.go                   # In-process cancellation registry
│   ├── logging/
│   │   └── logging.go                    # log/slog text/JSON logger factory
│   ├── media/
│   │   ├── binary.go                     # FFmpeg/FFprobe binary & encoder availability checks
│   │   ├── ffprobe.go                    # FFprobe runner & metadata normalization
│   │   ├── ffmpeg.go                     # Argv-only FFmpeg runner with timeout & stderr tail
│   │   ├── validate.go                   # Media duration & dimension limit checks
│   │   ├── args.go                       # Safe argument helpers
│   │   ├── process_linux.go / process_other.go  # Process-group isolation & cleanup
│   │   └── profiles/
│   │       ├── registry.go               # Profile registry & required encoder lookup
│   │       ├── common.go                 # Shared profile validators
│   │       ├── videocompress.go          # video.compress profile
│   │       ├── audioconvert.go           # audio.convert profile
│       ├── audiohls.go               # audio.hls profile (multi-quality HLS tree)
│   │       ├── thumbnail.go              # thumbnail multi-step profile
│   │       └── videotrim.go              # video.trim profile
│   ├── storage/
│   │   ├── storage.go                    # Disk space guard (MIN_FREE_DISK_MB)
│   │   ├── upload.go                     # Streaming multipart upload reader
│   │   ├── output.go                     # Atomic output move, SHA-256 checksum, ZIP builder
│   │   ├── paths.go                      # Safe job IDs, extensions, and path helpers
│   │   ├── cleanup.go                    # Retention cleanup & orphan sweeper
│   │   └── disk_linux.go / disk_other.go # Filesystem free-bytes check
│   └── version/
│       └── version.go                    # Build version metadata
├── deploy/
│   ├── install.sh                        # Ubuntu 24.04 VPS preparation script
│   ├── ffmpeg-api.service                # Hardened systemd unit
│   ├── ffmpeg-api.env.example            # Production systemd EnvironmentFile template
│   └── nginx.conf                        # Nginx TLS reverse proxy config
├── docs/
│   ├── ARCHITECTURE.md                   # System architecture and design notes
│   ├── FEATURES.md                       # Feature checklist and error codes
│   └── WORKFLOW.md                       # End-to-end workflows and integration examples
├── scripts/
│   ├── dev.sh                            # Local dev bootstrap & server runner
│   ├── gen-fixtures.sh                   # Generate testdata/ media fixtures
│   ├── smoke.sh                          # End-to-end curl acceptance script
│   └── deploy.sh                         # Static binary build & VPS install script
└── testdata/                             # Local test media fixtures (gitignored)
```

---

## License

MIT-licensed. See [LICENSE](LICENSE) for the full license text.
