# FFmpeg Processing API — Workflows

This document describes the typical workflows for operating the API, from local
development to production deployment, and for integrating consumers (Laravel/PHP,
Postman, curl).

The API now implements the **R2-Async Pipeline** architecture: Laravel (shared
hosting) uploads media to Cloudflare R2, then calls the Go API over HTTPS with a
signed job payload. The Go API fetches the original from the `input/` prefix of a
single R2 bucket, processes it with FFmpeg, uploads outputs to the `output/` prefix
of the same bucket, and sends a signed callback to Laravel when complete.

## Local development workflow (WSL2 Ubuntu + Postman)

### 1. Prerequisites (in WSL)

```bash
sudo apt update
sudo apt install -y ffmpeg sqlite3 curl git make

# Install Go from official tarball (do not rely on apt's old version)
GO_VERSION=1.26.5
curl -LO "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz"
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf "go${GO_VERSION}.linux-amd64.tar.gz"
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.bashrc
source ~/.bashrc
go version
ffmpeg -version | head -1
```

### 2. Clone project inside WSL filesystem

```bash
mkdir -p ~/projects
cd ~/projects
git clone <repo> ffmpeg-api
cd ffmpeg-api
```

### 3. Local configuration

```bash
cp .env.example .env.local
mkdir -p storage/database storage/app/private/originals storage/app/private/outputs storage/app/private/streams storage/app/temp
chmod +x scripts/dev.sh
```

### 3. Start the API

```bash
./scripts/dev.sh
```

This sources `.env.local`, creates the directory tree, runs migrations, and starts
the API + in-process worker.

### 4. Create a key (shown once; store it immediately)

```bash
go run ./cmd/ffmpeg-api key create --name dev --rate-limit 600 --max-concurrent 1
```

The output will show something like:

```
Created API key "dev" (prefix ffk_ab12cd34)
Key (shown once; store it now): ffk_...
Scopes: probe,jobs:write,jobs:read
Rate limit: 60/min
Max concurrent jobs: 1
```

### 5. Probe a test file (no job created)

```bash
curl -fsS -X POST http://127.0.0.1:8080/api/v1/probe \
  -H "Authorization: Bearer ffk_..." \
  -F "file=@testdata/sample.mp4"
```

Response (200):

```json
{
  "success": true,
  "data": {
    "format": "mov,mp4,m4a,3gp,3g2,mj2",
    "container": "mp4",
    "duration_seconds": 120.5,
    "size_bytes": 20480000,
    "bit_rate": 1358000,
    "video": {
      "codec": "h264",
      "width": 1920,
      "height": 1080,
      "fps": 29.97,
      "pix_fmt": "yuv420p"
    },
    "audio": {
      "codec": "aac",
      "sample_rate": 44100,
      "channels": 2,
      "bit_rate": 128000
    }
  }
}
```

### 6. Submit a signed compression job

Laravel (or any HTTP client) sends a POST to `/v1/jobs` with:

- **Headers**: `X-Signature: <hmac-sha256 hex>`, `X-Timestamp: <unix seconds>`
- **Body (JSON)**: `{ "job_id": "job-abc123", "r2_bucket": "my-bucket", "r2_object_key": "input-videos/sample.mp4", "operation": "video.compress", "config": {"codec":"h264","crf":28,"resolution":"480p"}, "callback_url": "https://example.com/api/callback" }`

```bash
# Using curl (must compute signature on client side)
curl -fsS -X POST http://127.0.0.1:8080/v1/jobs \
  -H "X-Signature: <computed-hash>" \
  -H "X-Timestamp: <unix-epoch>" \
  -H "Content-Type: application/json" \
  -d '{"job_id":"job-abc123","r2_bucket":"my-bucket","r2_object_key":"input-videos/sample.mp4","operation":"video.compress","config":{"codec":"h264","crf":28,"resolution":"480p"},"callback_url":"https://example.com/api/callback"}'
```

**Client-side signature computation** (example in Python):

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
print(resp.json())
```

Response (202):

```json
{
  "job_id": "job-abc123",
  "status": "queued",
  "operation": "video.compress",
  "status_url": "http://127.0.0.1:8080/v1/jobs/job-abc123"
}
```

### 7. Poll until completed

```bash
for i in $(seq 1 120); do
  STATUS=$(curl -fsS "$BASE/v1/jobs/$JOB" -H "Authorization: Bearer ffk_...")
  STATE=$(echo "$STATUS" | jq -r '.data.status')
  echo "$STATE $(echo "$STATUS" | jq -r '.data.progress')%"
  [ "$STATE" = "completed" ] && break
  [ "$STATE" = "failed" ] && { echo "$STATUS"; exit 1; }
  sleep 2
done
```

### 8. Download the output

```bash
curl -fsS "$BASE/v1/jobs/$JOB/download" \
  -H "Authorization: Bearer ffk_..." -o output.mp4
```

### 9. Delete the job

```bash
curl -fsS -X DELETE "$BASE/v1/jobs/$JOB" \
  -H "Authorization: Bearer ffk_..." -o /dev/null -w 'delete: %{http_code}\n'
```

### 10. Smoke test

```bash
./scripts/smoke.sh
```

This runs a quick acceptance check against a local running service.

## Production workflow (VPS deployment)

### 1. OS preparation (Ubuntu 24.04 LTS)

```bash
sudo apt update && sudo apt upgrade -y
sudo apt install -y ffmpeg nginx certbot python3-certbot-nginx sqlite3 curl ufw

# Go (official tarball)
GO_VERSION=1.26.5
curl -LO "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz"
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf "go${GO_VERSION}.linux-amd64.tar.gz"
echo 'export PATH=$PATH:/usr/local/go/bin' | sudo tee /etc/profile.d/go.sh
source /etc/profile.d/go.sh
go version
ffmpeg -version | head -1

# Service user and directories
sudo useradd --system --home /var/lib/ffmpeg-api \
  --shell /usr/sbin/nologin ffmpegapi

sudo install -d -o ffmpegapi -g ffmpegapi -m 0750 /opt/ffmpeg-api
sudo install -d -o ffmpegapi -g ffmpegapi -m 0750 /var/lib/ffmpeg-api
sudo install -d -o ffmpegapi -g ffmpegapi -m 0750 \
  /var/lib/ffmpeg-api/storage/app/private/originals \
  /var/lib/ffmpeg-api/storage/app/private/outputs \
  /var/lib/ffmpeg-api/storage/app/private/streams \
  /var/lib/ffmpeg-api/storage/app/temp \
  /var/lib/ffmpeg-api/storage/database
sudo install -d -o root -g ffmpegapi -m 0750 /etc/ffmpeg-api
```

### 2. Build and install the binary

```bash
REPO_DIR=/opt/ffmpeg-api scripts/deploy.sh
```

This builds `CGO_ENABLED=0` and installs the static binary to
`/opt/ffmpeg-api/bin/ffmpeg-api`.

### 3. Configure the service

```bash
cp deploy/ffmpeg-api.env.example /etc/ffmpeg-api/ffmpeg-api.env
# Edit as needed (HTTP_ADDR, directories, limits, R2_ENDPOINT, R2_BUCKET, INPUT_PREFIX, OUTPUT_PREFIX, JOB_SIGNING_SECRET, CALLBACK_SIGNING_SECRET)
```

Key new env vars for the R2-async pipeline:

- `R2_ENDPOINT` — e.g., `https://r2.cloudflarestorage.com`
- `R2_ACCESS_KEY_ID` — Cloudflare R2 account ID
- `R2_SECRET_ACCESS_KEY` — Cloudflare R2 secret key
- `R2_BUCKET` — single bucket name holding all objects
- `INPUT_PREFIX` — folder prefix for original media (private objects), e.g. `input`
- `OUTPUT_PREFIX` — folder prefix for processed outputs, e.g. `output`
- `OUTPUT_PREFIX` — prefix for output objects, e.g., `processed/`
- `JOB_SIGNING_SECRET` — secret for HMAC-signing job requests from Laravel; generate with `openssl rand -hex 32`
- `CALLBACK_SIGNING_SECRET` — separate secret for Go→Laravel callbacks; generate with `openssl rand -hex 32`
- `CALLBACK_HOST_ALLOWLIST` — comma-separated list of allowed callback hostnames (e.g., `localhost,127.0.0.1,example.com`)

### 4. Install the systemd unit

```bash
sudo cp deploy/ffmpeg-api.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now ffmpeg-api
```

### 5. TLS via Let's Encrypt

```bash
sudo ln -s /etc/nginx/sites-available/ffmpeg-api /etc/nginx/sites-enabled/
sudo nginx -t && sudo systemctl reload nginx
sudo certbot --nginx -d ffmpeg.example.com
```

**Important:** Set the API hostname DNS record to **DNS-only (grey cloud)** in
Cloudflare to avoid the ~100 MB request-body limit on free plans. Large media
uploads must bypass the proxy.

### 6. Firewall

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw enable
```

Do **not** open port 8080; the Go binary binds `127.0.0.1:8080` only.

### 7. Verify

```bash
systemctl is-active ffmpeg-api
curl -fsS https://ffmpeg.example.com/healthz
curl -fsS https://ffmpeg.example.com/readyz
```

### 8. Reboot test

```bash
sudo reboot
# after reconnect
systemctl is-active ffmpeg-api
curl -fsS https://ffmpeg.example.com/readyz
```

The service should start on boot and survive a reboot.

## Integration workflows

### Laravel / PHP consumer (framework-independent API)

The Go service can be called from any HTTP client. A typical Laravel integration:

```php
// config/media.php
'api' => [
    'base_url' => env('FFMPEG_API_URL', 'https://ffmpeg.example.com'),
    'key' => env('FFMPEG_API_KEY'),
    'timeout' => (int) env('FFMPEG_API_TIMEOUT', 600),
    'poll_interval' => (int) env('FFMPEG_API_POLL_INTERVAL', 5),
    'max_wait' => (int) env('FFMPEG_API_MAX_WAIT', 3600),
    'fallback_to_local' => (bool) env('FFMPEG_API_FALLBACK', true),
],
```

```php
// app/Services/Media/FfmpegApiClient.php
final class FfmpegApiClient
{
    public function __construct(
        private readonly string $baseUrl,
        private readonly string $apiKey,
        private readonly int $timeout = 600,
    ) {}

    // 1. Probe the uploaded file
    public function probe(string $path): array
    {
        $response = $this->request()
            ->attach('file', fopen($path, 'rb'), basename($path))
            ->post('/api/v1/probe');

        return $this->data($response->json(), $response->status());
    }

    // 2. Submit a signed job
    public function submit(string $path, string $profile, array $options = []): string
    {
        // a. Compute HMAC signature (client side)
        $body = json_encode([
            'job_id' => unique_id(),
            'r2_bucket' => env('R2_BUCKET'),
            'r2_object_key' => basename($path),
            'operation' => $profile,
            'config' => $options,
            'callback_url' => env('CALLBACK_URL'), // optional
        ], JSON_THROW_ON_ERROR);

        $ts = time();
        $signature = hash_hmac('sha256', "{$ts}.{$body}", env('JOB_SIGNING_SECRET'));

        // b. POST with signature
        $response = $this->request()
            ->headers([
                'X-Signature' => $signature,
                'X-Timestamp' => (string) $ts,
            ])
            ->post('/v1/jobs', $body);

        $data = $this->data($response->json(), $response->status());

        return $data['job_id'];
    }

    // 3. Poll job status
    public function status(string $jobId): array
    {
        $response = $this->request()->get("/v1/jobs/{$jobId}");

        return $this->data($response->json(), $response->status());
    }

    // 4. Download the result
    public function download(string $jobId, string $destination): void
    {
        $response = $this->request()->get("/v1/jobs/{$jobId}/download");

        if (! $response->successful()) {
            throw new RuntimeException("Download failed: HTTP {$response->status()}");
        }

        // Stream to disk instead of buffering in memory for large files
        $handle = fopen($destination, 'wb');
        fwrite($handle, $response->body());
        fclose($handle);
    }

    // 5. Delete the job
    public function delete(string $jobId): void
    {
        $this->request()->delete("/v1/jobs/{$jobId}");
    }

    private function request(): PendingRequest
    {
        return Http::baseUrl($this->baseUrl)
            ->withToken($this->apiKey)
            ->acceptJson()
            ->timeout($this->timeout);
    }

    private function data(?array $json, int $status): array
    {
        if (! is_array($json) || ($json['success'] ?? false) !== true) {
            $message = $json['error']['message'] ?? "FFmpeg API request failed (HTTP {$status})";
            throw new RuntimeException($message);
        }

        return $json['data'];
    }
}
```

#### Polling job (Laravel queue)

```php
final class PollRemoteMediaJob implements ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public int $tries = 120;
    public int $timeout = 60;

    public function handle(FfmpegApiClient $client): void
    {
        $status = $client->status($this->remoteJobId);

        if ($status['status'] === 'completed') {
            $client->download($this->remoteJobId, $this->destinationPath);
            $client->delete($this->remoteJobId);

            return;
        }

        if (in_array($status['status'], ['queued', 'processing'], true)) {
            $this->release(now()->addSeconds(10));
            return;
        }

        $this->fail(new \RuntimeException(
            $status['error']['message'] ?? 'Remote media job failed'
        ));
    }
}
```

For shared hosting without queue workers, add an Artisan command scheduled every minute:

```php
Schedule::command('media:poll-remote')->everyMinute();
```

The command finds pending jobs in your database and updates their state. This avoids
long-running PHP processes.

### Postman workflow (Windows)

1. Install Postman for Windows.
2. Import `postman/FFmpeg API.postman_collection.json` (included in the repo).
3. Create an environment:
   - `baseUrl` = `http://127.0.0.1:8080` (WSL forwards localhost to Windows) or
     `http://<wsl-ip>:8080`
   - `apiKey` = the `ffk_...` key from `go run ./cmd/ffmpeg-api key create --name dev`
   - `jobId` = empty (set by the create request test script)
4. If `127.0.0.1:8080` does not work, find the WSL IP:

```bash
hostname -I
```

Then set `baseUrl` to `http://<wsl-ip>:8080` and ensure `HTTP_ADDR=0.0.0.0:8080` in `.env.local`.
Windows Firewall may prompt; allow private networks only.

5. Postman requests (in order):
   1. `GET /healthz` (no auth)
   2. `POST /api/v1/probe` (select `testdata/sample.mp4`, no auth for basic probe or use Bearer key)
   3. `POST /v1/jobs` signed request (headers: `X-Signature`, `X-Timestamp`, body JSON)
   4. `GET /v1/jobs/{{jobId}}` (poll, Bearer token `ffk_...`)
   5. `GET /v1/jobs/{{jobId}}/download` (use "Send and Download"; Bearer token)
   6. `DELETE /v1/jobs/{{jobId}}` (Bearer token)

Add a test script to the create request:

```js
pm.test("202 Accepted", () => pm.response.to.have.status(202));
pm.environment.set("jobId", pm.response.json().data.job_id);
```

## CLI workflows

```bash
# Build the binary (on the VPS)
CGO_ENABLED=0 go build -trimpath -o bin/ffmpeg-api ./cmd/ffmpeg-api

# Run the API (local dev)
./scripts/dev.sh

# Health check
./ffmpeg-api serve & curl -fsS http://127.0.0.1:8080/healthz

# Migrate the database
./ffmpeg-api migrate

# Doctor diagnosis
./ffmpeg-api doctor

# Create a key (shown once)
./ffmpeg-api key create --name musix --rate-limit 60 --max-concurrent 1

# List keys
./ffmpeg-api key list

# Revoke a key
./ffmpeg-api key revoke --prefix ffk_ab12cd34

# Run the worker only
./ffmpeg-api worker

# Run cleanup (remove expired outputs/rows)
./ffmpeg-api cleanup
./ffmpeg-api cleanup --dry-run   # list without deleting

# Version
./ffmpeg-api version
```

## Development workflow (contributing)

```bash
# Lint
gofmt -w .

# Check
go build ./...
go vet ./...

# Test
go test -race ./...

# Run smoke test (against local service)
./scripts/smoke.sh

# Generate fixtures
./scripts/gen-fixtures.sh

# Add a new profile
# 1. Add profile type in internal/media/profiles/*.go
# 2. Register in internal/media/profiles/registry.go
# 3. Add golden argv test in internal/media/profiles/argv_test.go
# 4. Run go test ./... -count=1
```

## CI (GitHub Actions)

On every push and PR:

```yaml
- uses: actions/setup-go@v5
  with: { go-version: '1.26.x' }
- run: sudo apt-get update && sudo apt-get install -y ffmpeg
- run: gofmt -w .
- run: go vet ./...
- run: go test -race ./...
```

Optional: `staticcheck ./...` if the team accepts the extra tool.

## Error workflow

If a job fails:

1. `GET /v1/jobs/{id}` returns `200` with `status: "failed"` and
   `error: {code, message}` in the payload.
2. The full stderr tail is logged server-side only; clients never see it.
3. Clients can inspect `error.code` for one of the defined error codes
   (`timeout`, `processing_failed`, `download_failed`, `insufficient_storage`,
   `unsupported_media`, `invalid_options`, etc.).
4. A manual resubmit is possible; use an idempotency key (post-MVP) to avoid
   duplicate jobs.
5. If the same key repeatedly fails, check: FFmpeg version, encoder availability,
   input file validity, disk space, and `MAX_VIDEO_DURATION_SECONDS` /
   `MAX_VIDEO_WIDTH`/`MAX_VIDEO_HEIGHT` limits.

## Graceful shutdown workflow

When the service receives SIGTERM/SIGINT:

1. HTTP server stops accepting new requests after 15-second grace period (`srv.Shutdown`).
2. No new jobs are claimed.
3. Up to `SHUTDOWN_GRACE_SECONDS` (default 30) are waited for running jobs to finish.
4. Remaining running jobs are canceled (`cancel_requested=1`) and marked `queued`
   with `error_message = 'interrupted by shutdown'` so they can resume after restart.
5. Partial temp directories are deleted.
6. Database connections are closed.

After restart, the stale-job recovery query requeues any processing jobs that
had their heartbeat stall for >120 seconds without exceeding `JOB_MAX_ATTEMPTS`.

## Cleanup workflow

The cleanup ticker runs every `CLEANUP_INTERVAL_MINUTES` (default 10) and performs:

1. **Expired outputs** — terminal jobs with `expires_at < now` → delete from the `output/` prefix of the R2 bucket,
   clear output fields, set `files_deleted_at`.
2. **Old rows** — terminal jobs with `finished_at < now - JOB_ROW_RETENTION_DAYS` → delete row
   (output files should already be gone).
3. **Expired queue** — queued jobs older than 24h → canceled with `error_code = 'queue_expired'`.
4. **Orphan directories** — directories under `temp/` with no matching job row and mtime older
   than 1 hour → delete.
5. **Partial temp** — `temp/*` older than 6 hours → delete.
6. **Stale jobs** — call the recovery query (requeue eligible, fail exhausted).

Log a summary: rows deleted, files deleted, bytes reclaimed, errors.

## Rollback workflow

Deploy script outline:

```bash
#!/usr/bin/env bash
set -euo pipefail
cd /opt/ffmpeg-api/src
git fetch --tags
git checkout <tag>
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X main.version=$(git describe --tags --always)" \
  -o /tmp/ffmpeg-api ./cmd/ffmpeg-api
sudo -u ffmpegapi /tmp/ffmpeg-api migrate
sudo install -m 0750 -o ffmpegapi -g ffmpegapi /tmp/ffmpeg-api /opt/ffmpeg-api/bin/ffmpeg-api.new
sudo mv /opt/ffmpeg-api/bin/ffmpeg-api.new /opt/ffmpeg-api/bin/ffmpeg-api
sudo systemctl restart ffmpeg-api
curl -fsS https://ffmpeg.example.com/healthz
```

Keep the previous binary as `ffmpeg-api.prev` for rollback.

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