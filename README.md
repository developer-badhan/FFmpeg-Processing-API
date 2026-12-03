# FFmpeg Processing API

A standalone Go + FFmpeg service that accepts media over HTTP, queues processing
jobs, and returns results. The service is **framework-independent**: any HTTP client
(Laravel/PHP, Postman, curl, custom apps) can call it, but this repository
contains only the Go binary — no PHP code is included.

> **Build status:** MVP complete (Stages 0–6 committed). Stages 7+ are post-MVP.
> See the staged commit history for what is implemented at each point.

## What is built (Stages 0–6)

| Stage | Feature |
|-------|---------|
| 0 | Go module, env config, initial HTTP server, `/health`, `/ready`, `doctor` |
| 1 | SQLite with WAL mode, migrations, API-key creation/listing/revocation, Bearer auth, per-key rate limiting |
| 2 | Streaming multipart uploads (`multipart/form-data`) with SHA-256, `POST /api/v1/probe` metadata extraction |
| 3 | Five processing profiles with strict option validation and safe argv builders: `video.compress`, `audio.convert`, `thumbnail`, `video.trim` |
| 4 | SQLite job queue with atomic claim, single-worker pool, progress tracking, heartbeat-based stale recovery, `DELETE` cancellation |
| 5 | `GET /api/v1/jobs/{id}/download` with Range/ETag support, retention cleanup, disk guard against full-disk failures |
| 6 | VPS deployment scripts, systemd unit, Nginx reverse proxy with TLS, hardening checklist |

**Explicitly skipped (PHP only):** the implementation plan's §17 and Stage 7 describe a Laravel/PHP client (`FfmpegApiClient`, `config/media.php`,
`RemoteAudioProcessor`, Musix jobs). None of that is built here by design. This
repository serves the Go API only; Laravel integration is documented as a
consumer-use case but is not part of this codebase.

## Quick start (local dev)

```bash
# 1. Copy config and create directories
cp .env.example .env.local
mkdir -p var/database var/uploads var/outputs var/temp
chmod +x scripts/dev.sh

# 2. Start the API (migrations + serve in one process)
./scripts/dev.sh

# 3. Verify health
curl -fsS http://127.0.0.1:8080/api/v1/health
# {"status":"ok","version":"...","uptime_seconds":2}

# 4. Create a key (shown once, store it immediately)
go run ./cmd/ffmpeg-api key create --name dev --rate-limit 600 --max-concurrent 1

# 5. Probe a test file (no job created)
go run ./cmd/ffmpeg-api doctor   # confirms binaries and paths
curl -fsS -X POST http://127.0.0.1:8080/api/v1/probe \
  -H "Authorization: Bearer <ffk_...>" \
  -F "file=@testdata/sample.mp4"

# 6. Submit a compression job
JOB=$(curl -fsS -X POST http://127.0.0.1:8080/api/v1/jobs \
  -H "Authorization: Bearer <ffk_...>" \
  -F "file=@testdata/sample.mp4" \
  -F "profile=video.compress" \
  -F 'options={"crf":28,"resolution":"480p"}' | jq -r '.data.job_id')

# 7. Poll until completed
for i in $(seq 1 120); do
  STATUS=$(curl -fsS "$BASE/api/v1/jobs/$JOB" -H "Authorization: Bearer <ffk_...>")
  STATE=$(echo "$STATUS" | jq -r '.data.status')
  echo "$STATE $(echo "$STATUS" | jq -r '.data.progress')%"
  [ "$STATE" = "completed" ] && break
  [ "$STATE" = "failed" ] && { echo "$STATUS"; exit 1; }
  sleep 2
done

# 8. Download the output
curl -L "$BASE/api/v1/jobs/$JOB/download" \
  -H "Authorization: Bearer <ffk_...>" -o output.mp4

# 9. Delete the job
curl -X DELETE "$BASE/api/v1/jobs/$JOB" -H "Authorization: Bearer <ffk_...>"
```

## API contract

### Endpoints (all under `/api/v1`)

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| GET | `/health` | No | Liveness: process alive |
| GET | `/ready` | No | Readiness: DB, binaries, disk usable |
| POST | `/probe` | `probe` | Upload once, get metadata; no job created |
| POST | `/jobs` | `jobs:write` | Upload + enqueue processing job → `202` |
| GET | `/jobs/{id}` | `jobs:read` | Job status, progress, error, output metadata |
| GET | `/jobs/{id}/download` | `jobs:read` | Download output (Range/ETag supported) |
| DELETE | `/jobs/{id}` | `jobs:write` | Cancel or delete a job |

All responses use the envelope `{"success":true,data:{...}}` or
`{"success":false,error:{code,message}}`. A per-request `X-Request-ID` header
is echoed in every response.

### Bearer authentication

Every route except `/health` and `/ready` requires:

```
Authorization: Bearer ffk_<64 hex chars>
```

The full key is shown only once at creation; the database stores only a
SHA-256 hash. Revocation is immediate (`active = 0`). Scopes control access:

- `probe` → `POST /api/v1/probe`
- `jobs:write` → `POST /api/v1/jobs`, `DELETE /api/v1/jobs/{id}`
- `jobs:read` → `GET /api/v1/jobs/{id}`, `GET /api/v1/jobs/{id}/download`

### Profile reference

| Profile | Purpose | Key options |
|---------|---------|-------------|
| `video.compress` | Re-encode video to MP4 | `codec`, `crf`, `preset`, `resolution`, `audio`, `audio_bitrate` |
| `audio.convert` | Convert audio format | `format`, `bitrate`, `sample_rate`, `channels` |
| `thumbnail` | Extract frame(s) as image | `timestamps`, `width`, `format`, `quality` |
| `video.trim` | Cut a clip | `start`, `duration`, `mode` (`reencode`/`copy`) |

### Error codes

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
| `rate_limited` | 429 | Per-key token bucket exceeded |
| `queue_full` | 429/503 | Per-key or global queue limit |
| `insufficient_storage` | 507 | Disk guard rejected upload |

### Upload flow

1. `POST /api/v1/jobs` with `multipart/form-data`
2. Fields: `file` (required), `profile` (required), `options` (optional JSON)
3. Server streams the file to `uploads/<job_id>/input.<ext>` while computing SHA-256
4. ffprobe validates the file; duration/dimension limits are checked
5. Options are canonicalized and validated against the profile and probe result
6. Job row inserted with status `queued`; `202` returned immediately
7. Worker claims the job, runs FFmpeg with argv-only (no shell), tracks progress
8. On completion, output is atomically moved to `outputs/<job_id>/`; SHA-256 computed
9. Client polls `GET /api/v1/jobs/{id}` until `status=completed`
10. Download via `GET /api/v1/jobs/{id}/download` or `curl -L`

### Download

- Returns the output file with `Content-Disposition: attachment; filename="name"`
- `ETag: "sha256:<hex>"`; `Cache-Control: private, no-store`
- HTTP `Range` header supported (`bytes=0-1023`)
- Returns `409` if the job is not yet `completed`; `404` if missing/expired

### Retention

- Output files live for `JOB_OUTPUT_RETENTION_HOURS` (default 24) after job completion
- Database rows live for `JOB_ROW_RETENTION_DAYS` (default 7)
- A cleanup ticker (every 10 min) removes expired outputs, old rows, orphan directories
- Expired queued jobs (>24h old) are automatically canceled

### Security

- Service runs as unprivileged user `ffmpegapi` behind systemd hardening
- Nginx terminates TLS; Go binds `127.0.0.1:8080` only
- `-nostdin`, `-protocol_whitelist file` on every FFmpeg invocation
- No absolute paths, no stack traces, no full API keys in logs or client errors
- Nginx `client_max_body_size`, per-key `max_upload_bytes`, and a disk guard
- API keys hashed at rest; full keys shown once only at creation

## Deployment (VPS)

### One-liner (root)

```bash
# Prepare the VPS (Ubuntu 24.04)
sudo bash scripts/install.sh

# Build and install the binary
REPO_DIR=/opt/ffmpeg-api scripts/deploy.sh

# Configure the service
cp deploy/ffmpeg-api.env.example /etc/ffmpeg-api/ffmpeg-api.env
# Edit /etc/ffmpeg-api/ffmpeg-api.env as needed (HTTP_ADDR, directories, etc.)

# Install the systemd unit
sudo cp deploy/ffmpeg-api.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now ffmpeg-api

# TLS via Let's Encrypt
sudo ln -s /etc/nginx/sites-available/ffmpeg-api /etc/nginx/sites-enabled/
sudo nginx -t && sudo systemctl reload nginx
sudo certbot --nginx -d ffmpeg.example.com

# Verify
systemctl is-active ffmpeg-api
curl -fsS https://ffmpeg.example.com/api/v1/health
```

### Firewall

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw enable
```

**Important:** Set the API hostname DNS record to **DNS-only (grey cloud)** in
Cloudflare to avoid the ~100 MB request-body limit on free plans. Large media
uploads must bypass the proxy.

### Permissions

Directories are owned `ffmpegapi:ffmpegapi` with mode `0750`; files are `0640`
or `0600`. The service user must be able to read/write upload, output and temp
directories; the database directory must be writable by the same user.

## Development

Run locally with:

```bash
./scripts/dev.sh
```

This sets `.env.local` (sourced from the env), creates the directory tree, runs
migrations, and starts the API + worker.

### Test fixtures

```bash
./scripts/gen-fixtures.sh
```

Generates `testdata/sample.mp4`, `testdata/sample.mp3`, `testdata/sample-video.mp4`,
`testdata/sample.flac` and a corrupt `testdata/corrupt.bin`.

### Smoke test

```bash
./scripts/smoke.sh
```

Runs a quick acceptance check against a local running service.

## CI

The repository uses GitHub Actions (`.github/workflows/ci.yml`). On every push
and PR:

```yaml
- uses: actions/setup-go@v5
  with: { go-version: '1.26.x' }
- run: sudo apt-get update && sudo apt-get install -y ffmpeg
- run: gofmt -w .
- run: go vet ./...
- run: go test -race ./...
```

## Musix integration (consumer-side, Go only)

The Go API can be called from a Laravel/PHP app or any HTTP client. A typical
integration flow:

1. **Probe** the uploaded file to inspect codecs/duration.
2. **Submit** a job with a profile (`audio.convert`, `video.compress`, etc.).
3. **Poll** `GET /api/v1/jobs/{id}` until `status=completed`.
4. **Download** the result via `GET /api/v1/jobs/{id}/download`.
5. **Delete** the remote job with `DELETE /api/v1/jobs/{id}`.

The Go service stores only key hashes; the API key itself is managed by the
client in environment variables or a secret manager. A `fallback_to_local`
flag can switch to on-host FFmpeg if the remote API is unreachable.

## License

MIT-licensed. See the `LICENSE` file for details.