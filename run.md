# Local Development & Testing Guide

This beginner-friendly guide walks you through **every step** to set up, run, and test the **FFmpeg Processing API** locally using **Postman**, **`curl`**, and the sample files in **`testdata/`**.

> For production VPS deployment using a compiled binary, see [`docs/DEPLOYMENT.md`](docs/DEPLOYMENT.md).

---

## 1. Prerequisites

### Ubuntu / WSL2 (Recommended)

Open your Ubuntu or WSL2 terminal and install the required tools:

```bash
sudo apt update
sudo apt install -y ffmpeg curl git make openssl python3
```

Install **Go 1.23+** (example: `1.26.5`) from the official tarball:

```bash
GO_VERSION=1.26.5
curl -LO "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz"
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf "go${GO_VERSION}.linux-amd64.tar.gz"
rm "go${GO_VERSION}.linux-amd64.tar.gz"
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.bashrc
source ~/.bashrc
```

Verify both Go and FFmpeg work:

```bash
go version
ffmpeg -version | head -n 1
ffprobe -version | head -n 1
```

### Windows (for Postman)

1. Download and install **Postman** from https://www.postman.com/downloads/
2. (If running the Go server in WSL2) Postman on Windows can call `http://127.0.0.1:8080` directly, or `http://<wsl-ip>:8080` (see Section 5.1 if `127.0.0.1` doesn't connect).

---

## 2. Clone & Configure the Project

### Step 1: Clone the repository

```bash
git clone https://github.com/developer-badhan/FFmpeg-Processing-API.git
cd FFmpeg-Processing-API
```

### Step 2: Create your local `.env.local` file

Copy the template:

```bash
cp .env.example .env.local
```

Generate two random secrets (you only need this once, for testing `POST /v1/jobs` HMAC signing):

```bash
openssl rand -hex 32
```

Open `.env.local` and paste a hex string into `JOB_SIGNING_SECRET` and `CALLBACK_SIGNING_SECRET`:

```ini
APP_ENV=development
HTTP_ADDR=0.0.0.0:8080
PUBLIC_BASE_URL=http://127.0.0.1:8080

DATABASE_PATH=./var/database/ffmpeg.db
UPLOAD_DIR=./var/uploads
OUTPUT_DIR=./var/outputs
TEMP_DIR=./var/temp
TEMP_ROOT=./var/temp

# Leave R2_* blank for local file processing mode.
# A single bucket holds everything; inputs live under INPUT_PREFIX and outputs under OUTPUT_PREFIX.
R2_ENDPOINT=
R2_ACCESS_KEY_ID=
R2_SECRET_ACCESS_KEY=
R2_BUCKET=
INPUT_PREFIX=input
OUTPUT_PREFIX=output

# Paste generated 64-char hex secrets here:
JOB_SIGNING_SECRET=<your-hex-secret>
CALLBACK_SIGNING_SECRET=<your-hex-secret>
```

> **Tip:** Leaving `R2_*` blank enables **local-file mode**, which is everything you need to test media probing, conversion, compression, thumbnails, trimming, downloads, and deletion locally!

### Step 3: Generate local test media files (`testdata/`)

Run the fixture generator so all test files exist in `testdata/`:

```bash
make fixtures
# or: ./scripts/gen-fixtures.sh
```

Verify `testdata/` now contains these 5 files:

| File | Description | Used to test |
|---|---|---|
| `testdata/sample.mp4` | 6s 1280×720 H.264 + AAC video | `probe`, `video.compress`, `video.trim`, `smoke.sh` |
| `testdata/sample-video.mp4` | 4s 640×360 H.264 video (no audio) | `thumbnail` extraction |
| `testdata/sample.flac` | 4s lossless FLAC audio | `audio.convert` (e.g. FLAC → MP3) |
| `testdata/sample.mp3` | 8s MP3 audio | `probe`, `audio.convert` (e.g. MP3 → WAV/OGG) |
| `testdata/corrupt.bin` | 1 KB random bytes | Error handling (`415 unsupported_media`) |

---

## 3. Start the Local Server & Get Your API Key

### Step 1: Start the API server

```bash
./scripts/dev.sh
# or: make run
# or: make dev   (hot reload — edit any .go file and the server auto-rebuilds/restarts)
```

> **Hot reload with `make dev`:** runs the server under [Air](https://github.com/air-verse/air)
> via `go run github.com/air-verse/air@latest` (the `npx` equivalent — **no global install**).
> Every `.go` change rebuilds and gracefully restarts the server, so you see edits
> immediately. Air is configured by `.air.toml`.

What `./scripts/dev.sh` automatically does for you:
1. Loads `.env.local` safely (no manual `source` needed).
2. Creates `./var/database`, `./var/uploads`, `./var/outputs`, and `./var/temp`.
3. Runs idempotent SQLite migrations (`./var/database/ffmpeg.db`).
4. Checks if any API keys exist yet — **if this is your first run, it automatically creates a `dev` key and prints it once!**
5. Starts the HTTP API and background worker on `0.0.0.0:8080`.

Look for lines like this in the terminal:

```text
==> Running database migrations (./var/database/ffmpeg.db)...
migrations applied
==> Checking API keys...
Created API key "dev" (prefix ffk_ab12cd34)
Key (shown once; store it now): ffk_1234567890abcdef...
...
time=... level=INFO msg=http_listening addr=0.0.0.0:8080
```

> **Keep this terminal tab open!** The server stays running here. Open a **second terminal tab** for running `make key`, `curl`, or `./scripts/smoke.sh`.

### Step 2: Create another API key (if you already had keys or lost your old one)

Remember: the full `ffk_...` key is **only shown once** when created (the database stores only a SHA-256 hash). If you don't have your key saved, open a second terminal in the project folder and generate a fresh one anytime:

```bash
make key
# or with custom name/rate limit:
go run ./cmd/ffmpeg-api key create --name postman --rate-limit 600 --max-concurrent 2
```

Copy the entire `ffk_...` string (from `ffk_` to the end, **no spaces, no quotes**).

### Step 3: Quick health check (before opening Postman)

In your second terminal:

```bash
curl -fsS http://127.0.0.1:8080/healthz
curl -fsS http://127.0.0.1:8080/readyz
```

Both should return `{"success":true,...}`. You can also run `make doctor` to verify FFmpeg, encoders, directories, and SQLite.

---

## 4. Testing Locally with Postman (Step-by-Step)

### Step 4.1: Create a Postman Environment

1. Open **Postman**.
2. In the left sidebar, click **Environments** → **+** (Create Environment).
3. Name it **`ffmpeg-local`**.
4. Add these 3 variables:

| Variable | Type | Initial / Current Value | Notes |
|---|---|---|---|
| `baseUrl` | default | `http://127.0.0.1:8080` | See WSL2 tip below if this doesn't connect |
| `apiKey` | secret | `ffk_...` (your copied key) | Paste exact key with **no quotes or spaces** |
| `jobId` | default | *(leave empty)* | Filled automatically after creating a job |

5. Click **Save**, and **select `ffmpeg-local`** in the top-right Environment dropdown!

> **WSL2 Connection Tip:** If Postman on Windows cannot reach `http://127.0.0.1:8080`, run `hostname -I` in WSL2 to get your WSL IP (e.g. `172.25.x.x`), and set `baseUrl` to `http://<wsl-ip>:8080`.

---

### Step 4.2: Request 1 — Health & Readiness Check (No Auth)

1. Click **New** → **HTTP**.
2. Method: **`GET`** | URL: **`{{baseUrl}}/healthz`**
3. Click **Send**.
4. Expected **`200 OK`**:
   ```json
   {
     "success": true,
     "data": {
       "status": "ok",
       "version": "0.1.0",
       "uptime_seconds": 12
     }
   }
   ```
5. Try **`GET {{baseUrl}}/readyz`** as well — expect `200 OK` with `"database": "ok"`, `"ffmpeg": "ok"`, `"ffprobe": "ok"`, `"disk": "ok"`.

---

### Step 4.3: Request 2 — Probe a Media File (`POST /api/v1/probe`)

This checks your API key and inspects a file with `ffprobe` without creating a job.

1. Method: **`POST`** | URL: **`{{baseUrl}}/api/v1/probe`**
2. Go to **Authorization** tab:
   - Auth Type: **`Bearer Token`**
   - Token: **`{{apiKey}}`**
   *(Alternatively, go to **Headers** and add `Authorization: Bearer {{apiKey}}` or `X-API-Key: {{apiKey}}`.)*
3. Go to **Body** tab:
   - Select **`form-data`**
   - Key: **`file`** → hover over the right side of the Key cell and change **`Text`** dropdown to **`File`**
   - Value: click **Select Files** and choose **`testdata/sample.mp4`** (or `testdata/sample.mp3` / `testdata/sample.flac`)
4. Click **Send**.
5. Expected **`200 OK`** with duration, container, video codec (`h264`, `1280x720`), and audio codec (`aac`).

> **Negative test:** Try uploading `testdata/corrupt.bin` — expect **`415 Unsupported Media Type`** (`unsupported_media`), because `.bin` is not an allowed media extension.

---

### Step 4.4: Request 3 — Create a Processing Job (`POST /api/v1/jobs`)

Let's test all 4 processing profiles using files from `testdata/`!

1. Method: **`POST`** | URL: **`{{baseUrl}}/api/v1/jobs`**
2. **Authorization** tab: **`Bearer Token`** → **`{{apiKey}}`**
3. **Scripts → Post-response** tab (optional, auto-saves `jobId` for you!):
   ```javascript
   if (pm.response.code === 202) {
       const json = pm.response.json();
       pm.environment.set("jobId", json.data.job_id);
   }
   ```
4. **Body** tab → select **`form-data`** and add these 3 rows:

| Key | Type | Value |
|---|---|---|
| `file` | **File** | Select one of the files from `testdata/` below |
| `profile` | **Text** | Profile name (see examples below) |
| `options` | **Text** | JSON string of options (see examples below) |

#### Example A — Video Compression (`testdata/sample.mp4`)
- `file`: `testdata/sample.mp4`
- `profile`: `video.compress`
- `options`:
  ```json
  {"codec":"h264","crf":28,"resolution":"480p"}
  ```

#### Example B — Audio Conversion (`testdata/sample.flac`)
- `file`: `testdata/sample.flac`
- `profile`: `audio.convert`
- `options`:
  ```json
  {"format":"mp3","bitrate":"128k"}
  ```

#### Example C — Thumbnail Extraction (`testdata/sample-video.mp4`)
- `file`: `testdata/sample-video.mp4`
- `profile`: `thumbnail`
- `options`:
  ```json
  {"timestamps":[1,2,3],"width":320,"format":"jpg"}
  ```
*(Note: multiple timestamps return a `thumbnails.zip` output; a single timestamp `[1]` returns a single image!)*

#### Example D — Video Trim (`testdata/sample.mp4`)
- `file`: `testdata/sample.mp4`
- `profile`: `video.trim`
- `options`:
  ```json
  {"start":1,"duration":3,"mode":"reencode","format":"mp4"}
  ```

5. Click **Send**.
6. Expected **`202 Accepted`**:
   ```json
   {
     "success": true,
     "data": {
       "job_id": "job_...",
       "status": "queued",
       "profile": "video.compress",
       "created_at": "...",
       "status_url": "http://127.0.0.1:8080/v1/jobs/job_..."
     }
   }
   ```

---

### Step 4.5: Request 4 — Poll Job Status (`GET /v1/jobs/{{jobId}}`)

1. Method: **`GET`** | URL: **`{{baseUrl}}/v1/jobs/{{jobId}}`** (or `/api/v1/jobs/{{jobId}}`)
2. **Authorization**: **`Bearer Token`** → **`{{apiKey}}`**
3. Click **Send** every 1–2 seconds until `data.status` becomes **`"completed"`** and `data.progress` is **`100`**.

---

### Step 4.6: Request 5 — Download the Processed File (`GET /v1/jobs/{{jobId}}/download`)

1. Method: **`GET`** | URL: **`{{baseUrl}}/v1/jobs/{{jobId}}/download`**
2. **Authorization**: **`Bearer Token`** → **`{{apiKey}}`**
3. Click the arrow next to **Send** and choose **Send and Download** to save the output file (`.mp4`, `.mp3`, `.jpg`, or `.zip`) to your computer and open it in a media player!
4. *(Optional Range test)*: Add header `Range: bytes=0-1023` and click **Send** — expect **`206 Partial Content`** with `Content-Range` and `ETag` headers.

---

### Step 4.7: Request 6 — Delete / Cancel a Job (`DELETE /v1/jobs/{{jobId}}`)

1. Method: **`DELETE`** | URL: **`{{baseUrl}}/v1/jobs/{{jobId}}`**
2. **Authorization**: **`Bearer Token`** → **`{{apiKey}}`**
3. Click **Send**.
4. Expected:
   - **`204 No Content`** if the job was `queued`, `completed`, `failed`, or `canceled` (removes files and database row).
   - **`202 Accepted`** if the job is currently `processing` (cancels the running FFmpeg process).

---

### Step 4.8: Optional — Test HMAC-Signed Job Creation (`POST /v1/jobs`) in Postman

`POST /v1/jobs` uses **HMAC-SHA256 headers** (`X-Timestamp` and `X-Signature`) instead of an API key.

1. Add `jobSigningSecret` to your Postman environment with the exact `JOB_SIGNING_SECRET` value from `.env.local`.
2. Create a request: Method **`POST`**, URL **`{{baseUrl}}/v1/jobs`**.
3. **Body → raw → JSON**:
   ```json
   {
     "job_id": "postman-signed-001",
     "r2_bucket": "incoming",
     "r2_object_key": "videos/sample.mp4",
     "operation": "video.compress",
     "config": {"codec": "h264", "crf": 28},
     "callback_url": "http://127.0.0.1:9999/callback"
   }
   ```
4. **Headers**:
   - `Content-Type`: `application/json`
   - `X-Timestamp`: `{{timestamp}}`
   - `X-Signature`: `{{signature}}`
5. **Scripts → Pre-request**:
   ```javascript
   const ts = Math.floor(Date.now() / 1000).toString();
   const body = pm.request.body.raw;
   const secret = pm.environment.get("jobSigningSecret");
   const sig = CryptoJS.HmacSHA256(`${ts}.${body}`, secret).toString(CryptoJS.enc.Hex);

   pm.environment.set("timestamp", ts);
   pm.environment.set("signature", sig);
   pm.environment.set("jobId", JSON.parse(body).job_id);
   ```
6. Click **Send** → expect **`202 Accepted`** (sending again with the same `job_id` returns **`200 OK`** idempotently). You can then poll or delete it using `GET /v1/jobs/{{jobId}}` and `DELETE /v1/jobs/{{jobId}}` with your Bearer `{{apiKey}}`.

---

## 5. Testing Locally with `curl` & `smoke.sh`

### Automated end-to-end smoke test

With `./scripts/dev.sh` running in terminal 1, run in terminal 2:

```bash
./scripts/smoke.sh
# or reuse an existing key:
FFMPEG_API_KEY="ffk_..." ./scripts/smoke.sh
```

This tests `/healthz`, `/readyz`, `/api/v1/probe`, `POST /api/v1/jobs` with `testdata/sample.mp4`, polling until `completed`, downloading + inspecting with `ffprobe`, and `DELETE`.

### Manual `curl` commands with `testdata/`

```bash
BASE="http://127.0.0.1:8080"
KEY="ffk_paste_your_key_here"

# 1. Probe sample.mp4
curl -fsS -X POST "$BASE/api/v1/probe" \
  -H "Authorization: Bearer $KEY" \
  -F "file=@testdata/sample.mp4"

# 2. Convert sample.flac -> mp3
JOB=$(curl -fsS -X POST "$BASE/api/v1/jobs" \
  -H "Authorization: Bearer $KEY" \
  -F "file=@testdata/sample.flac" \
  -F "profile=audio.convert" \
  -F 'options={"format":"mp3","bitrate":"128k"}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["job_id"])')

echo "Job ID: $JOB"

# 3. Poll status
curl -fsS "$BASE/v1/jobs/$JOB" -H "Authorization: Bearer $KEY"

# 4. Download output
curl -fsS "$BASE/v1/jobs/$JOB/download" -H "Authorization: Bearer $KEY" -o /tmp/test-output.mp3

# 5. Delete job
curl -i -X DELETE "$BASE/v1/jobs/$JOB" -H "Authorization: Bearer $KEY"
```

---

## 6. Inspecting the Local SQLite Database

The local database lives at `var/database/ffmpeg.db`.

If `sqlite3` CLI is installed:

```bash
sqlite3 var/database/ffmpeg.db ".tables"
sqlite3 var/database/ffmpeg.db "SELECT id, name, key_prefix, active FROM api_keys;"
sqlite3 var/database/ffmpeg.db "SELECT id, profile, operation, status, progress, error_code FROM jobs ORDER BY created_at DESC LIMIT 10;"
```

Or using `python3` (works even without `sqlite3` CLI):

```bash
python3 -c '
import sqlite3
conn = sqlite3.connect("var/database/ffmpeg.db")
print("Keys:", conn.execute("SELECT id, name, key_prefix, active FROM api_keys").fetchall())
print("Jobs:", conn.execute("SELECT id, profile, status, progress FROM jobs ORDER BY created_at DESC LIMIT 10").fetchall())
'
```

---

## 7. Local Troubleshooting

| Symptom | Cause | Fix |
|---|---|---|
| `401 unauthorized` in Postman | Wrong/old key, missing `Bearer `, or extra quotes/spaces around key | Generate a fresh key with `make key`, ensure Postman **Authorization → Bearer Token** uses `{{apiKey}}` with no quotes |
| `404 page not found` | Typo in route path | Verify URL matches `/healthz`, `/readyz`, `/api/v1/probe`, `/api/v1/jobs`, `/v1/jobs/{id}`, `/v1/jobs/{id}/download` |
| `bind: address already in use` on `:8080` | Another process is using port 8080 | Stop the old process or run on another port: `HTTP_ADDR=127.0.0.1:8081 PUBLIC_BASE_URL=http://127.0.0.1:8081 ./scripts/dev.sh` |
| `415 unsupported_media` on `testdata/corrupt.bin` | Expected behavior | `.bin` is intentionally rejected by the extension allowlist (`mp4`, `mp3`, `flac`, `wav`, `mov`, etc.) |
| Postman on Windows can't reach `127.0.0.1:8080` | WSL2 localhost forwarding issue | Run `hostname -I` in WSL2 and set Postman `baseUrl` to `http://<wsl-ip>:8080` |
| Run unit & integration tests | — | `make test` or `make test-race` |
