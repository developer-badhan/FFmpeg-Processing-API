# Running the FFmpeg Processing API Locally

This document explains how to run the application locally, install dependencies,
and test it via Postman or curl.

## Prerequisites

### Ubuntu (WSL2 or native)

```bash
# Install FFmpeg
sudo apt update
sudo apt install -y ffmpeg sqlite3 curl git make

# Install Go 1.23+ from official tarball
GO_VERSION=1.26.5
curl -LO "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz"
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf "go${GO_VERSION}.linux-amd64.tar.gz"
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.bashrc
source ~/.bashrc
go version

# Verify FFmpeg
ffmpeg -version | head -1
```

### Windows

1. Install [FFmpeg for Windows](https://ffmpeg.org/download.html) and add `bin` to PATH
2. Install [Go](https://go.dev/dl/) 1.23+ and add `bin` to PATH
3. Install [Postman for Windows](https://www.postman.com/downloads/)

### Postman (any OS)

1. Download and install Postman from https://www.postman.com/downloads/
2. Import the collection (see Postman usage below)
3. Create an environment with the required variables

## Local Development Setup

### 1. Clone and configure

```bash
# Clone the repository
git clone <repo-url> ffmpeg-processing-api
cd ffmpeg-processing-api

# Copy config and create directories
cp .env.example .env.local
mkdir -p var/database var/uploads var/outputs var/temp
chmod +x scripts/dev.sh
```

### 2. Edit `.env.local`

```bash
# Required for the signed job API (Stages 2+):
# Generate secrets with: openssl rand -hex 32
JOB_SIGNING_SECRET=
CALLBACK_SIGNING_SECRET=

# R2 configuration (for local development, use MinIO or the included mock)
R2_ENDPOINT=http://localhost:9000
R2_ACCESS_KEY_ID=minio
R2_SECRET_ACCESS_KEY=minio123
R2_INPUT_BUCKET=incoming
R2_OUTPUT_BUCKET=processed
OUTPUT_PREFIX=processed

# Optional overrides
WORKER_CONCURRENCY=2
MAX_INPUT_BYTES=1073741824   # 1 GiB
TEMP_ROOT=/var/lib/ffmpeg-api/temp
CALLBACK_HOST_ALLOWLIST=localhost,127.0.0.1
QUEUE_SIZE=100
```

### 3. Start the API

```bash
./scripts/dev.sh
```

This sources `.env.local`, creates the directory tree, runs migrations, and starts
the API + in-process worker.

You should see output like:
```
INFO starting command serve version "0.1.0" addr "127.0.0.1:8080" env "development" no_worker "false"
INFO http_listening addr "127.0.0.1:8080"
```

### 3. Verify the service is running

```bash
# Health check (public endpoint, no auth)
curl -fsS http://127.0.0.1:8080/healthz
# {"status":"ok","version":"...","uptime_seconds":2}

# Readiness check (public endpoint, no auth)
curl -fsS http://127.0.0.1:8080/readyz
# {"status":"ready","checks":{"database":"ok","ffmpeg":"ok","ffprobe":"ok","disk":"ok"}}
```

## Testing via Postman

### 1. Create a Postman environment

1. Open Postman and click the "Environment" dropdown
2. Click "Manage Environments" → "Add"
3. Name: `ffmpeg-local`
4. Add the following variables:

| Variable | Value |
|---|---|
| `baseUrl` | `http://127.0.0.1:8080` |
| `apiKey` | `<your-key-here>` (shown once when creating a key) |
| `jobId` | `` (empty, set by create request) |

### 2. Postman collection requests

The collection is at `postman/FFmpeg API.postman_collection.json` (import it first).

| # | Method | URL | Headers | Body | Description |
|---|---|---|---|---|---|
| 1 | GET | `{{baseUrl}}/healthz` | None | None | Liveness probe |
| 2 | GET | `{{baseUrl}}/readyz` | None | None | Readiness probe |
| 3 | POST | `{{baseUrl}}/api/v1/probe` | `Authorization: Bearer {{apiKey}}` | `form-data`: `file` (select `testdata/sample.mp4`) | Extract metadata; no job created |
| 4 | POST | `{{baseUrl}}/v1/jobs` | `Authorization: Bearer {{apiKey}}` <br> `X-Signature: {{signature}}` <br> `X-Timestamp: {{timestamp}}` | `raw`: JSON with `job_id`, `r2_bucket`, `r2_object_key`, `operation`, `config`, `callback_url_or_id` | **Signed job creation** → returns `202` |
| 5 | GET | `{{baseUrl}}/v1/jobs/{{jobId}}` | `Authorization: Bearer {{apiKey}}` | None | Poll job status |
| 6 | GET | `{{baseUrl}}/v1/jobs/{{jobId}}/download` | `Authorization: Bearer {{apiKey}}` | None | Download output |
| 7 | DELETE | `{{baseUrl}}/v1/jobs/{{jobId}}` | `Authorization: Bearer {{apiKey}}` | None | Cancel/delete job |

### 3. Computing the HMAC signature (client side)

**Python example** (save as `sign_job.py`):

```python
import hmac, hashlib, time, json, requests

secret = b"YOUR_JOB_SIGNING_SECRET"
payload = {
    "job_id": "job-abc123",
    "r2_bucket": "my-bucket",
    "r2_object_key": "input-videos/sample.mp4",
    "operation": "video.compress",
    "config": {"codec": "h264", "crf": 28, "resolution": "480p"},
    "callback_url_or_id": "https://example.com/api/callback"
}
body = json.dumps(payload, separators=(',', ':')).encode()
ts = int(time.time())
signature = hmac.new(secret, f"{ts}.{body}".encode(), hashlib.sha256).hexdigest()

print(f"X-Signature: {signature}")
print(f"X-Timestamp: {ts}")

resp = requests.post(
    "http://127.0.0.1:8080/v1/jobs",
    headers={
        "X-Signature": signature,
        "X-Timestamp": str(ts),
        "Content-Type": "application/json",
    },
    json=payload,
)
print(resp.status_code)
print(resp.json())
```

**Bash example** (using `openssl` and `jq`):

```bash
#!/bin/bash
SECRET=$(openssl rand -hex 32)
PAYLOAD='{"job_id":"job-abc123","r2_bucket":"my-bucket","r2_object_key":"input-videos/sample.mp4","operation":"video.compress","config":{"codec":"h264","crf":28,"resolution":"480p"}}'
TIMESTAMP=$(date +%s)
SIGNATURE=$(echo -n "${TIMESTAMP}.${PAYLOAD}" | openssl dgst -sha256 -hmac "$SECRET" | awk '{print $2}')

curl -fsS -X POST http://127.0.0.1:8080/v1/jobs \
  -H "X-Signature: $SIGNATURE" \
  -H "X-Timestamp: $TIMESTAMP" \
  -H "Content-Type: application/json" \
  -d "$PAYLOAD"
```

### 4. Running the full workflow in Postman

1. **Create a key** (outside Postman): `go run ./cmd/ffmpeg-api key create --name dev --rate-limit 600 --max-concurrent 1`
   - Copy the `ffk_...` key and set it as `apiKey` in the Postman environment

2. **Probe a file** (request #3):
   - Select `testdata/sample.mp4`
   - Should return format, duration, codecs, streams

3. **Submit a signed job** (request #4):
   - Compute the signature using the Python or bash example above
   - Set `X-Signature` and `X-Timestamp` headers
   - The response will include `jobId` — save it to the `jobId` environment variable

4. **Poll for completion** (request #5):
   - Repeat every 2-3 seconds
   - Watch for `status: completed` or `status: failed`

5. **Download the output** (request #6):
   - When status is `completed`, hit the download endpoint
   - Save the file to disk

6. **Delete the job** (request #7):
   - Clean up the remote job

## SQLite for local testing

The application uses SQLite with WAL mode. The database is at `var/database/ffmpeg.db`.

### Viewing the database

```bash
# Install sqlite3 if not already installed
sudo apt install -y sqlite3

# View all tables
sqlite3 var/database/ffmpeg.db ".tables"

# View job schema
sqlite3 var/database/ffmpeg.db ".schema jobs"

# View a specific job
sqlite3 var/database/ffmpeg.db "SELECT * FROM jobs WHERE id = 'job-abc123';"

# View job status history
sqlite3 var/database/ffmpeg.db "SELECT id, status, created_at, finished_at, error_code FROM jobs ORDER BY created_at;"
```

### Common SQLite queries

```bash
# Count jobs by status
sqlite3 var/database/ffmpeg.db "SELECT status, COUNT(*) FROM jobs GROUP BY status;"

# Find expired jobs
sqlite3 var/database/ffmpeg.db "SELECT * FROM jobs WHERE expires_at < datetime('now');"

# Find jobs older than 24 hours (for queue expiration)
sqlite3 var/database/ffmpeg.db "SELECT * FROM jobs WHERE created_at < datetime('now', '-1 day');"
```

## Development commands

| Command | Description |
|---|---|
| `./scripts/dev.sh` | Start API + worker (local dev) |
| `./scripts/gen-fixtures.sh` | Generate test data files (`testdata/`) |
| `./scripts/smoke.sh` | Quick acceptance check against local service |
| `./ffmpeg-api migrate` | Run database migrations |
| `./ffmpeg-api doctor` | Diagnose: versions, encoders, paths, permissions, DB status, disk free |
| `./ffmpeg-api key create --name dev --rate-limit 600 --max-concurrent 1` | Create an API key (shown once) |
| `./ffmpeg-api key list` | List all keys |
| `./ffmpeg-api key revoke --prefix ffk_ab12cd34` | Revoke a key by prefix |

## Production deployment (VPS)

```bash
# Prepare the VPS (Ubuntu 24.04)
sudo bash scripts/install.sh

# Build and install the binary
REPO_DIR=/opt/ffmpeg-api scripts/deploy.sh

# Configure the service
cp deploy/ffmpeg-api.env.example /etc/ffmpeg-api/ffmpeg-api.env
# Edit as needed: HTTP_ADDR, directories, R2 credentials, signing secrets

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
curl -fsS https://ffmpeg.example.com/healthz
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

## License

MIT-licensed. See the `LICENSE` file for details.