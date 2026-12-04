# FFmpeg Processing API — R2-Async Pipeline

A standalone Go + FFmpeg + FFprobe + SQLite + Nginx media-processing API that
implements the **R2-Async Pipeline** architecture. The service receives **signed
job requests** from Laravel (shared hosting) over HTTPS, fetches the original
media from Cloudflare R2 input bucket, processes it with FFmpeg, uploads
processed outputs to a **separate R2 output prefix**, and sends a signed callback
to Laravel when complete.

The service is **framework-independent**: any HTTP client (Laravel/PHP, Postman,
curl, custom apps) can call it, but this repository contains only the Go binary
— no PHP code is included.

> **Build status:** Stages 0–8 implemented. Stages 9+ are post-MVP.
> See the staged commit history for what is implemented at each point.

## Table: Implemented Stages

| Stage | Description |
|-------|-------------|
| 0 | Go module, env config, initial HTTP server, `/healthz`, `/readyz`, `doctor` |
| 1 | SQLite with WAL mode, migrations, API-key creation/listing/revocation, Bearer auth, per-key rate limiting, HMAC job signing (Laravel→Go) |
| 2 | Signed job creation endpoint `POST /v1/jobs` with HMAC-SHA256 verification, replay protection (5 min), payload validation, idempotency |
| 3 | R2-async pipeline: download original from R2 input bucket, FFprobe metadata extraction, FFmpeg processing with whitelisted operations, upload outputs to separate R2 output prefix |
| 4 | Signed callback to Laravel with exponential backoff retry (1s, 5s, 30s, 2m, 10m, max 6 attempts); `callback_failed` flag if all attempts fail |
| 5 | Per-job temp directory (permissions 0700, auto-removed with defer on error/panic/cancellation); disk guard checking free space before download |
| 6 | VPS deployment scripts, systemd unit, Nginx reverse proxy with TLS, hardening checklist |
| 7 | Unit tests, integration tests, Go vet/race, gofmt (post-MVP, ongoing) |
| 8 | OpenAPI documentation, CI pipeline, performance benchmarks (post-MVP) |

## What is built (Stages 0–8)

- **Request-driven architecture**: Laravel uploads to R2 first; Go API fetches from R2
- **HMAC-SHA256 signing** both directions: `JOB_SIGNING_SECRET` (Laravel→Go) and `CALLBACK_SIGNING_SECRET` (Go→Laravel)
- **Status machine** with valid transitions only: `queued→downloading→probing→processing→uploading→completed|failed`
- **Bounded worker pool**: Default `WORKER_CONCURRENCY=2`; channel-backed; no long-running HTTP requests
- **R2 integration**: S3-compatible client; input as private objects; output to separate bucket/prefix
- **Signed callback** with exponential backoff; `callback_failed` flag if all attempts fail
- **Structured logging** with `log/slog`; `job_id` and `request_id` on every line
- **OpenAPI documentation** in `docs/openapi.yaml`
- **10-step workflow** from job creation through cleanup

## Quick start (local dev with R2 mock)

```bash
# 1. Copy config and create directories
cp .env.example .env.local
mkdir -p var/database var/uploads var/outputs var/temp

# 2. Edit .env.local — set R2_ENDPOINT, R2_INPUT_BUCKET, R2_OUTPUT_BUCKET, OUTPUT_PREFIX
#    and signing secrets (required for the signed job API):
#    JOB_SIGNING_SECRET=   # generate with: openssl rand -hex 32
#    CALLBACK_SIGNING_SECRET=   # generate with: openssl rand -hex 32

# 3. Start the API (migrations + serve in one process)
./scripts/dev.sh

# 3. Verify health (public endpoint, no auth)
curl -fsS http://127.0.0.1:8080/healthz
# {"status":"ok","version":"...","uptime_seconds":2}

# 4. Create a key (shown once, store it immediately)
go run ./cmd/ffmpeg-api key create --name dev --rate-limit 600 --max-concurrent 1

# 5. Probe a test file (no job created; probe endpoint still uses old /api/v1/probe)
go run ./cmd/ffmpeg-api doctor   # confirms binaries and paths
curl -fsS -X POST http://127.0.0.1:8080/api/v1/probe \
  -H "Authorization: Bearer <ffk_...>" \
  -F "file=@testdata/sample.mp4"

# 6. Submit a **signed** compression job
#    The client (Laravel) must compute HMAC-SHA256 over:  X-Timestamp . "." . raw_body
JOB=$(curl -fsS -X POST http://127.0.0.1:8080/v1/jobs \
  -H "X-Signature: <computed-hash>" \
  -H "X-Timestamp: <unix-epoch>" \
  -H "Content-Type: application/json" \
  -d '{"job_id":"job-abc123","r2_bucket":"my-bucket","r2_object_key":"input-videos/sample.mp4","operation":"video.compress","config":{"codec":"h264","crf":28,"resolution":"480p"},"callback_url":"https://example.com/api/callback"}' | jq -r '.data.job_id')

# 7. Poll until completed
for i in $(seq 1 120); do
  STATUS=$(curl -fsS "$BASE/v1/jobs/$JOB" -H "Authorization: Bearer ffk_...")
  STATE=$(echo "$STATUS" | jq -r '.data.status')
  echo "$STATE $(echo "$STATUS" | jq -r '.data.progress')%"
  [ "$STATE" = "completed" ] && break
  [ "$STATE" = "failed" ] && { echo "$STATUS"; exit 1; }
  sleep 2
done

# 8. Download the output
curl -fsS "$BASE/v1/jobs/$JOB/download" \
  -H "Authorization: Bearer ffk_..." -o output.mp4

# 9. Delete the job
curl -X DELETE "$BASE/v1/jobs/$JOB" -H "Authorization: Bearer ffk_..."
```

## R2-local setup for development

For local development without a real R2 account, you can use the included
development helpers:

```bash
# Start a minimal R2 mock (requires python3)
python3 -m http.server 9000 &   # MinIO or simple HTTP mock
# Or use the included docker-compose R2 mock if available:
# docker compose -f docker/r2-mock.yaml up -d
```

Edit `.env.local` to point to your local R2 mock:
```
R2_ENDPOINT=http://localhost:9000
R2_ACCESS_KEY_ID=minio
R2_SECRET_ACCESS_KEY=minio123
R2_INPUT_BUCKET=incoming
R2_OUTPUT_BUCKET=processed
OUTPUT_PREFIX=processed
```

## R2-local via MinIO (optional)

```bash
# Install MinIO MC client
wget https://dl.minio.io/server/minio/release/latest/linux-amd64/minio mc
chmod +x minio mc

# Start MinIO server
mkdir -p /data/minio
minio server /data/minio --console-address ":9001" &

# Create buckets and user
mc mb minio/incoming
mc mb minio/processed
mc rb minio/hello 2>/dev/null || true
mc admin user add minio minioadmin minioadmin123
mc pipe set-policy minio/incoming '{"Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:*"],"Resource":["arn:aws:s3:::incoming","arn:aws:s3:::incoming/*"]}]}'
mc pipe set-policy minio/processed '{"Statement":[{"Effect":"Allow","Principal":{"AWS":["*"]},"Action":["s3:*"],"Resource":["arn:aws:s3:::processed","arn:aws:s3:::processed/*"]}]}'
```

Edit `.env.local`:
```
R2_ENDPOINT=http://localhost:9000
R2_ACCESS_KEY_ID=minio
R2_SECRET_ACCESS_KEY=minioadmin123
R2_INPUT_BUCKET=incoming
R2_OUTPUT_BUCKET=processed
OUTPUT_PREFIX=processed
```

## API contract

### Endpoints (all under `/v1` prefix; `/api/v1` kept for backward compatibility)

| Method | Path | Auth | Description |
|--------|------|------|-------------|
| GET | `/healthz` | No | Liveness: process alive |
| GET | `/readyz` | No | Readiness: DB, R2 reachability, binaries, disk |
| POST | `/probe` | `probe` | Upload once, get metadata; no job created |
| POST | `/v1/jobs` | **HMAC signature** | Signed job creation → `202` immediately |
| GET | `/v1/jobs/{id}` | `jobs:read` | Job status, progress, error, output metadata |
| GET | `/v1/jobs/{id}/download` | `jobs:read` | Download output (Range/ETag supported) |
| DELETE | `/v1/jobs/{id}` | `jobs:write` | Cancel or delete a job |

All responses use the envelope `{"success":true,data:{...}}` or
`{"success":false,error:{code,message}}`. A per-request `X-Request-ID` header
is echoed in every response.

### Bearer authentication (for polling)

Every route except `/healthz` and `/readyz` requires:

```
Authorization: Bearer ffk_<64 hex chars>
```

The full key is shown only once at creation; the database stores only a
SHA-256 hash. Revocation is immediate (`active = 0`). Scopes control access:

- `probe` → `POST /api/v1/probe`
- `jobs:write` → `POST /v1/jobs`, `DELETE /v1/jobs/{id}`
- `jobs:read` → `GET /v1/jobs/{id}`, `GET /v1/jobs/{id}/download`

### HMAC signature for job creation (Laravel→Go)

**Required headers:**
- `X-Signature`: HMAC-SHA256 hex of `X-Timestamp . "." . raw_body`
- `X-Timestamp`: Unix epoch seconds (must be within 5 minutes of server time)

**Client-side computation example** (Python):

```python
import hmac, hashlib, time, json, requests

secret = b"my-job-signing-secret"
body = json.dumps(payload, separators=(',', ':')).encode()
ts = int(time.time())
signature = hmac.new(secret, f"{ts}.{body}".encode(), hashlib.sha256).hexdigest()

resp = requests.post(
    "http://127.0.0.1:8080/v1/jobs",
    headers={
        "X-Signature": signature,
        "X-Timestamp": str(ts),
        "Content-Type": "application/json",
    },
    json=payload,
)
```

### Profile reference

| Profile | Purpose | Key options |
|---------|---------|-------------|
| `video.compress` | Re-encode video to MP4 | `codec` (h264/h265), `crf` (18-32), `preset`, `resolution` (source/1080p/720p/480p/360p), `audio` (keep/drop), `audio_bitrate` |
| `audio.convert` | Convert audio format | `format` (mp3/m4a/wav/flac/ogg), `bitrate`, `sample_rate`, `channels` |
| `thumbnail` | Extract frame(s) as image | `timestamps` (array, 1-5 items), `width` (320/640/1280), `format` (jpg/png/webp), `quality` (2-31 for jpg) |
| `video.trim` | Cut a clip | `start` (seconds), `duration` (seconds, required), `mode` (`reencode`/`copy`), `format` (mp4) |

### Error codes

| Code | HTTP | Meaning |
|------|------|---------|
| `invalid_request` | 400 | Missing/duplicate fields, bad format, object key with `..` or absolute path, SSRF callback URL |
| `unauthorized` | 401 | Missing/invalid/revoked HMAC signature on job creation; missing/invalid API key on polling |
| `forbidden` | 403 | Key lacks required scope (polling only) |
| `not_found` | 404 | Unknown or unowned job |
| `job_not_ready` | 409 | Download before completion |
| `file_too_large` | 413 | Body exceeds `MAX_INPUT_BYTES` |
| `unsupported_media` | 415 | Operation not whitelisted; or media has no usable streams |
| `invalid_media` | 422 | ffprobe failed, zero duration, or no usable audio/video streams |
| `invalid_options` | 422 | Option validation failure (e.g., codec not in allowed list, CRF out of range) |
| `rate_limited` | 429 | Per-key token bucket exceeded (polling only) |
| `queue_full` | 429/503 | Per-key or global queue limit exceeded |
| `insufficient_storage` | 507 | Disk guard rejected download; or insufficient space |
| `callback_failed` | 503 (job status) | All callback retry attempts failed; job stays completed but flagged |

### Upload / Job flow

1. Client POSTs to `POST /v1/jobs` with **headers** `X-Signature` + `X-Timestamp` and **JSON body**:
   - `job_id` (client-generated UUID or Laravel-generated)
   - `r2_bucket` (R2 input bucket name)
   - `r2_object_key` (object key, no `..`, no absolute paths)
   - `operation` (whitelisted: `convert`, `extract-audio`, `thumbnail`, `split`)
   - `config` (JSON string of operation-specific options, optional)
   - `callback_url_or_id` (optional identifier resolved through allowlist map)
2. Server verifies HMAC-SHA256 signature, replay protection (5 min), validates payload
3. Server persists job to SQLite with status `queued`; returns `202 Accepted` with `{job_id, status:"queued", operation, status_url}`
4. Worker claims job (atomic), downloads original from R2 input bucket (stream, size verification)
5. FFprobe extracts metadata; stored in job row; rejects corrupt/unusable media
6. FFmpeg runs for the whitelisted operation (argv-only, timeout `JOB_TIMEOUT`, progress parsed)
7. Every output uploaded to R2 output bucket under `OUTPUT_PREFIX/{job_id}/...`
   - SHA-256 checksum, size, Content-Type computed
   - Transient errors retried with exponential backoff + jitter
8. On completion, signed callback posted to Laravel (or resolved through allowlist map)
   - Retry with exponential backoff (1s, 5s, 30s, 2m, 10m, max 6 attempts)
   - 2xx = success; all failures flag `callback_failed` so polling still works
9. Client polls `GET /v1/jobs/{id}` until `status=completed`
10. Download via `GET /v1/jobs/{id}/download` or `curl -L`
11. Temp directory removed on success and on failure

### Download

- Returns the output file with `Content-Disposition: attachment; filename="name"`
- `ETag: "sha256:<hex>"`; `Cache-Control: private, no-store`
- HTTP `Range` header supported (`bytes=0-1023`)
- Returns `409` if the job is not yet `completed`; `404` if missing/expired

### Retention

- On terminal state (`completed`/`failed`/`canceled`), set `expires_at = finished_at + JOB_OUTPUT_RETENTION_HOURS` (default 24h)
- Cleanup ticker deletes output files from R2 when `expires_at < now` and clears output fields
- Rows are deleted when `finished_at < now - JOB_ROW_RETENTION_DAYS` (default 7d)
- Queued jobs older than 24 hours are canceled with `error_code = 'queue_expired'`
- `DELETE /v1/jobs/{id}` deletes the temp directory and the SQLite row immediately

### Security

- Service runs as unprivileged user `ffmpegapi` behind systemd hardening
- Nginx terminates TLS; Go binds `127.0.0.1:8080` only
- `-nostdin`, `-protocol_whitelist file` on every FFmpeg invocation
- No absolute paths, no stack traces, no full API keys in logs or client errors
- Nginx `client_max_body_size`, per-key `max_upload_bytes`, and a disk guard
- API keys hashed at rest; full keys shown once only at creation
- HMAC signature includes timestamp replay protection (5-minute window)
- Callback allowlist (`CALLBACK_HOST_ALLOWLIST`) prevents SSRF

### Development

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

### CI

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

Optional: `staticcheck ./...` if the team accepts the extra tool.

## Musix integration (consumer-side, Go only)

The Go API can be called from a Laravel/PHP app or any HTTP client. A typical
integration flow:

1. **Probe** the uploaded file to inspect codecs/duration.
2. **Submit** a job with a profile (`audio.convert`, `video.compress`, etc.).
3. **Poll** `GET /v1/jobs/{id}` until `status=completed`.
4. **Download** the result via `GET /v1/jobs/{id}/download`.
5. **Delete** the remote job with `DELETE /v1/jobs/{id}`.

The Go service stores only key hashes; the API key itself is managed by the
client in environment variables or a secret manager. A `fallback_to_local`
flag can switch to on-host FFmpeg if the remote API is unreachable.

## License

MIT-licensed. See the `LICENSE` file for details.

## Files Summary

| File | Purpose |
|------|---------|
| `cmd/ffmpeg-api/serve.go` | HTTP server + worker pool |
| `internal/api/router.go` | Routing with signed + public routes |
| `internal/api/jobs_signed_create.go` | `POST /v1/jobs` HMAC verification |
| `internal/db/jobs.go` | Job repository with new columns/status machine |
| `internal/jobs/runner.go` | Worker: download→probe→FFmpeg→upload→callback |
| `internal/config/config.go` | Env config: R2, signing secrets, limits |
| `internal/media/ffprobe.go` | FFprobe metadata extraction |
| `internal/media/ffmpeg.go` | FFmpeg runner with timeout/process-group |
| `internal/storage/storage.go` | R2 S3-compatible client interface |
| `docs/openapi.yaml` | OpenAPI 3.1 specification |
| `.env.example` | All environment variables with defaults |
| `scripts/dev.sh` | Start API + worker for local dev |
| `scripts/gen-fixtures.sh` | Generate test data files |
| `scripts/smoke.sh` | Quick acceptance check |
| `deploy/ffmpeg-api.service` | systemd unit file |
| `deploy/ffmpeg-api.env.example` | Env vars for VPS deployment |
| `docs/ARCHITECTURE.md` | Architecture diagram and decisions |
| `docs/FEATURES.md` | Feature list with status markers |
| `docs/WORKFLOW.md` | 10-step workflow documentation |
| `docs/openapi.yaml` | OpenAPI 3.1 specification |