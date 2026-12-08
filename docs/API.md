# FFmpeg Processing API — Complete API Reference

## 1. Overview

The FFmpeg Processing API is an HTTP/JSON + `multipart/form-data` media processing service.

- **Base URL (local dev):** `http://127.0.0.1:8080`
- **Request Tracing:** Every response includes an `X-Request-ID` header (and `request_id` in error bodies). Clients may supply `X-Request-ID` on requests.

### Standard Response Envelopes

**Success (`2xx`):**
```json
{
  "success": true,
  "data": { ... }
}
```

**Error (`4xx` / `5xx`):**
```json
{
  "success": false,
  "error": {
    "code": "invalid_options",
    "message": "One or more options are invalid",
    "details": {
      "crf": "must be between 18 and 32"
    }
  },
  "request_id": "req_3a8718bd92130ce5"
}
```
*(The `details` field is omitted when there are no field-level details.)*

---

## 2. Authentication & Authorization

### A. API Key Authentication (All `/api/v1/*`, `/probe`, and `GET`/`DELETE /v1/jobs/*` endpoints)

Pass an active API key (`ffk_<64 hex chars>`) using either header:
- `Authorization: Bearer ffk_...`
- `X-API-Key: ffk_...`

**Scopes:**
| Scope | Required By |
|---|---|
| `probe` | `POST /api/v1/probe`, `POST /v1/probe`, `POST /probe` |
| `jobs:write` | `POST /api/v1/jobs`, `DELETE /v1/jobs/{id}`, `DELETE /api/v1/jobs/{id}` |
| `jobs:read` | `GET /v1/jobs/{id}`, `GET /api/v1/jobs/{id}`, `GET /v1/jobs/{id}/download`, `GET /api/v1/jobs/{id}/download` |

Newly created keys receive all three scopes (`probe,jobs:write,jobs:read`) by default.

**Rate Limiting:**
- Enforced per API key (`rate_limit_per_min`, default `60`, burst = `max(1, rate_limit_per_min / 4)`).
- Exceeding the limit returns `429 Too Many Requests` (`code: "rate_limited"`) with a `Retry-After` header (in seconds).

### B. HMAC-SHA256 Signature Authentication (`POST /v1/jobs` only)

Used for server-to-server cloud/R2 job submission without an API key:
- `X-Timestamp`: Current Unix epoch timestamp in seconds (must be within `±300` seconds / 5 minutes of server time).
- `X-Signature`: Lowercase hex `HMAC-SHA256(JOB_SIGNING_SECRET, "<X-Timestamp>.<raw_json_body>")` (64 hex characters).
- **Replay Protection:** Duplicate `(X-Timestamp, X-Signature)` pairs are rejected for 10 minutes.
- **Body Limit:** Maximum `64 KiB` (`65536` bytes).

---

## 3. Global Media & Upload Limits

### Allowed Input File Extensions
`mp4`, `m4v`, `mov`, `mkv`, `webm`, `avi`, `mp3`, `wav`, `flac`, `aac`, `m4a`, `ogg`, `opus`

### Default Resource Limits (configurable via environment variables)
| Limit | Env Var | Default |
|---|---|---|
| Max upload size | `MAX_UPLOAD_BYTES` | `2147483648` (2 GiB; overridable per API key) |
| Max `options` JSON size | `MAX_OPTIONS_BYTES` | `16384` (16 KiB) |
| Max multipart parts | — | `16` parts |
| Max video duration | `MAX_VIDEO_DURATION_SECONDS` | `7200` (2 hours) |
| Max audio duration | `MAX_AUDIO_DURATION_SECONDS` | `3600` (1 hour) |
| Max video resolution | `MAX_VIDEO_WIDTH` × `MAX_VIDEO_HEIGHT` | `3840` × `2160` (4K) |
| Min free disk guard | `MIN_FREE_DISK_MB` | `128` MiB |

---

## 4. Endpoints

### 4.1 Liveness Check
`GET /healthz` *(alias: `GET /api/v1/health`)*  
**Auth:** None

**Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "status": "ok",
    "version": "0.1.0",
    "uptime_seconds": 42
  }
}
```

---

### 4.2 Readiness Check
`GET /readyz` *(alias: `GET /api/v1/ready`)*  
**Auth:** None

Verifies database connectivity, `ffmpeg` and `ffprobe` binaries, writable directories, free disk space (`>= MIN_FREE_DISK_MB`), and S3/R2 connectivity (when configured).

**Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "status": "ready",
    "checks": {
      "database": "ok",
      "ffmpeg": "ok",
      "ffprobe": "ok",
      "disk": "ok"
    }
  }
}
```
*(When S3/R2 is enabled, `"storage": "ok"` is also included. Returns `503 Service Unavailable` with `code: "service_unavailable"` if any check reports `"error"`.)*

---

### 4.3 Probe Media File
`POST /api/v1/probe` *(aliases: `POST /v1/probe`, `POST /probe`)*  
**Auth:** API Key (`probe` scope)  
**Content-Type:** `multipart/form-data`

Streams the file to temporary storage, inspects it with `ffprobe` (15s timeout), validates media limits, and deletes the temporary file immediately. No job is created.

**Form Fields:**
| Field | Type | Required | Description |
|---|---|---|---|
| `file` | File | Yes | Media file with an allowlisted extension |

**Example:**
```bash
curl -X POST "http://127.0.0.1:8080/api/v1/probe" \
  -H "Authorization: Bearer ffk_your_key" \
  -F "file=@testdata/sample.mp4"
```

**Response `200 OK`:**
```json
{
  "success": true,
  "data": {
    "format": "mov,mp4,m4a,3gp,3g2,mj2",
    "duration_seconds": 10.02,
    "size_bytes": 524288,
    "bit_rate": 418500,
    "streams": {
      "video": 1,
      "audio": 1
    },
    "video": {
      "codec": "h264",
      "width": 1280,
      "height": 720,
      "fps": 30,
      "pixel_format": "yuv420p",
      "bit_rate": 350000
    },
    "audio": {
      "codec": "aac",
      "sample_rate": 48000,
      "channels": 2,
      "bit_rate": 128000
    }
  }
}
```

---

### 4.4 Create Job (Multipart Upload)
`POST /api/v1/jobs`  
**Auth:** API Key (`jobs:write` scope)  
**Content-Type:** `multipart/form-data`

Uploads a media file, probes & validates it synchronously, and enqueues an asynchronous processing job.

**Form Fields:**
| Field | Type | Required | Description |
|---|---|---|---|
| `file` | File | Yes | Media file with an allowlisted extension |
| `profile` | Text | Yes | One of: `video.compress`, `audio.convert`, `thumbnail`, `video.trim` |
| `options` | Text (JSON) | No | JSON object matching the selected profile's schema (defaults to `{}`; max `MAX_OPTIONS_BYTES`) |

**Example:**
```bash
curl -X POST "http://127.0.0.1:8080/api/v1/jobs" \
  -H "Authorization: Bearer ffk_your_key" \
  -F "file=@testdata/sample.mp4" \
  -F "profile=video.compress" \
  -F 'options={"codec":"h264","crf":28,"resolution":"480p"}'
```

**Response `202 Accepted`:**  
Headers: `Location: /api/v1/jobs/<job_id>`, `Retry-After: 3`
```json
{
  "success": true,
  "data": {
    "job_id": "job_8f12a9c4d1e04b7a9f3c2d10",
    "status": "queued",
    "profile": "video.compress",
    "created_at": "2026-12-07T08:00:00.123456789Z",
    "status_url": "http://127.0.0.1:8080/api/v1/jobs/job_8f12a9c4d1e04b7a9f3c2d10"
  }
}
```

---

### 4.5 Create Signed Cloud Job (R2 / S3)
`POST /v1/jobs`  
**Auth:** HMAC-SHA256 (`X-Signature`, `X-Timestamp`) — requires `JOB_SIGNING_SECRET` configured  
**Content-Type:** `application/json` (max `64 KiB`)

Enqueues an asynchronous job whose input resides in S3/R2 object storage.

**Request JSON Fields:**
| Field | Type | Required | Allowed / Constraints |
|---|---|---|---|
| `job_id` | string | Yes | `^[A-Za-z0-9_-]{1,64}$` |
| `r2_bucket` | string | Yes | Non-empty bucket name |
| `r2_object_key` | string | Yes | Relative object key (no `..`, no leading `/`) |
| `operation` | string | Yes | `video.compress`, `audio.convert`, `thumbnail`, `video.trim` |
| `config` | object or JSON string | No | Profile options JSON (defaults to `{}`) |
| `callback_url` | string | Conditional | Required if `r2_bucket` is set and `callback_id` is omitted; `http`/`https` URL whose host is in `CALLBACK_HOST_ALLOWLIST` |
| `callback_id` | string | Conditional | Alternative callback identifier when `callback_url` is omitted |

**Example (bash):**
```bash
TS=$(date +%s)
BODY='{"job_id":"clip_001","r2_bucket":"incoming","r2_object_key":"uploads/clip.mp4","operation":"video.compress","config":{"crf":26,"resolution":"720p"},"callback_url":"http://127.0.0.1:9000/webhook"}'
SIG=$(printf '%s.%s' "$TS" "$BODY" | openssl dgst -sha256 -hmac "$JOB_SIGNING_SECRET" | awk '{print $NF}')

curl -X POST "http://127.0.0.1:8080/v1/jobs" \
  -H "Content-Type: application/json" \
  -H "X-Timestamp: $TS" \
  -H "X-Signature: $SIG" \
  -d "$BODY"
```

**Response `202 Accepted` (or `200 OK` on idempotent retry with matching payload; `409 Conflict` if `job_id` exists with a different payload):**
```json
{
  "success": true,
  "data": {
    "job_id": "clip_001",
    "status": "queued",
    "operation": "video.compress",
    "created_at": "2026-12-07T08:00:00.123456789Z",
    "status_url": "http://127.0.0.1:8080/v1/jobs/clip_001"
  }
}
```

---

### 4.6 Get Job Status
`GET /v1/jobs/{id}` *(alias: `GET /api/v1/jobs/{id}`)*  
**Auth:** API Key (`jobs:read` scope)

**Job Status Lifecycle:**
`queued` → `downloading` *(cloud only)* → `probing` → `processing` → `uploading` *(cloud only)* → `completed` | `failed` | `canceled`

*(Note: A `failed` job still returns HTTP `200 OK` with the failure details inside `data.error`.)*

**Response `200 OK` (Completed):**
```json
{
  "success": true,
  "data": {
    "job_id": "job_8f12a9c4d1e04b7a9f3c2d10",
    "profile": "video.compress",
    "operation": "",
    "status": "completed",
    "progress": 100,
    "created_at": "2026-12-07T08:00:00.123456789Z",
    "started_at": "2026-12-07T08:00:01.000000000Z",
    "finished_at": "2026-12-07T08:00:05.500000000Z",
    "expires_at": "2026-12-08T08:00:05.500000000Z",
    "error": null,
    "outputs": [
      {
        "key": "job_8f12a9c4d1e04b7a9f3c2d10/output.mp4",
        "size_bytes": 245760,
        "content_type": "video/mp4",
        "checksum_sha256": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
      }
    ],
    "output": {
      "filename": "output.mp4",
      "size_bytes": 245760,
      "mime": "video/mp4",
      "sha256": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
      "download_url": "http://127.0.0.1:8080/api/v1/jobs/job_8f12a9c4d1e04b7a9f3c2d10/download"
    }
  }
}
```

---

### 4.7 Download Job Output
`GET /v1/jobs/{id}/download` *(alias: `GET /api/v1/jobs/{id}/download`)*  
**Auth:** API Key (`jobs:read` scope)

Streams the processed output file (or `.zip` archive when `thumbnail` produces multiple frames).
- **Local storage:** Supports HTTP `Range` requests (`206 Partial Content`) and `ETag`.
- **S3/R2 storage:** Streams object directly with `ETag` and `Content-Disposition`.
- Returns `409 Conflict` (`code: "job_not_ready"`) if the job is not `completed`, or `404 Not Found` if expired/deleted.

**Example:**
```bash
curl -X GET "http://127.0.0.1:8080/v1/jobs/job_8f12a9c4d1e04b7a9f3c2d10/download" \
  -H "Authorization: Bearer ffk_your_key" \
  -o output.mp4
```

---

### 4.8 Cancel or Delete Job
`DELETE /v1/jobs/{id}` *(alias: `DELETE /api/v1/jobs/{id}`)*  
**Auth:** API Key (`jobs:write` scope)

Behavior depends on current job state:
- **`queued`:** Cancels immediately, deletes uploaded files, returns `200 OK` (`"status": "canceled"`).
- **`downloading` / `probing` / `processing` / `uploading`:** Signals cancellation to the worker, returns `202 Accepted`.
- **`completed` / `failed` / `canceled`:** Deletes local/S3 files and database row immediately, returns `200 OK` (`"status": "deleted"`).

**Example:**
```bash
curl -X DELETE "http://127.0.0.1:8080/v1/jobs/job_8f12a9c4d1e04b7a9f3c2d10" \
  -H "Authorization: Bearer ffk_your_key"
```

---

## 5. Processing Profiles & Allowed Options

Unknown JSON keys in `options` / `config` are strictly rejected (`422 invalid_options`). All profiles automatically strip source metadata (`-map_metadata -1`).

### 5.1 `video.compress`
Produces a web-friendly MP4 (`+faststart`, `yuv420p`). Requires a video stream.

| Option | Type | Default | Allowed Values / Constraints |
|---|---|---|---|
| `codec` | string | `"h264"` | `"h264"` (`libx264`), `"h265"` (`libx265`, `hvc1` tag) |
| `crf` | integer | `23` (`h264`) / `28` (`h265`) | `18` to `32` (inclusive) |
| `preset` | string | `"medium"` | `"ultrafast"`, `"superfast"`, `"veryfast"`, `"faster"`, `"fast"`, `"medium"`, `"slow"`, `"slower"` |
| `resolution` | string | `"source"` | `"source"`, `"1080p"`, `"720p"`, `"480p"`, `"360p"` *(never upscales)* |
| `audio` | string | `"keep"` | `"keep"` (`aac`, stereo), `"drop"` (`-an`) |
| `audio_bitrate` | string | `"128k"` | `"64k"`, `"96k"`, `"128k"`, `"192k"`, `"256k"` |
| `format` | string | `"mp4"` | `"mp4"` only |

**Example:**
```json
{
  "codec": "h264",
  "crf": 24,
  "preset": "fast",
  "resolution": "720p",
  "audio": "keep",
  "audio_bitrate": "128k",
  "format": "mp4"
}
```

---

### 5.2 `audio.convert`
Transcodes audio into one of five formats (`-vn`). Requires an audio stream.

| Option | Type | Default | Allowed Values / Constraints |
|---|---|---|---|
| `format` | string | `"mp3"` | `"mp3"`, `"m4a"`, `"wav"`, `"flac"`, `"ogg"` |
| `bitrate` | string | `"192k"` | `"64k"`, `"96k"`, `"128k"`, `"192k"`, `"256k"`, `"320k"`. **Cannot be explicitly set** for `"wav"` or `"flac"`. |
| `sample_rate` | string | `"source"` | `"source"`, `"44100"`, `"48000"` |
| `channels` | string | `"source"` | `"source"`, `"1"`, `"2"` |

**Example:**
```json
{
  "format": "m4a",
  "bitrate": "192k",
  "sample_rate": "48000",
  "channels": "2"
}
```

---

### 5.3 `thumbnail`
Extracts 1 to 5 video frames. Returns a single image if 1 timestamp is given, or a `.zip` archive (`thumb_01.jpg`, ...) if 2–5 timestamps are given. Requires a video stream.

| Option | Type | Default | Allowed Values / Constraints |
|---|---|---|---|
| `timestamps` | float[] | `[1]` (or `[0]` if duration ≤ 1s) | `1` to `5` values; each must be `>= 0` and `< duration_seconds` |
| `width` | integer | `640` | `320`, `640`, `1280` *(height scaled proportionally)* |
| `format` | string | `"jpg"` | `"jpg"`, `"png"`, `"webp"` |
| `quality` | integer | `3` | `2` to `31` (for `"jpg"`, lower = higher quality; `"webp"` uses fixed quality `80`; `"png"` ignores) |

**Example:**
```json
{
  "timestamps": [1.5, 5.0, 10.0],
  "width": 640,
  "format": "jpg",
  "quality": 3
}
```

---

### 5.4 `video.trim`
Cuts a clip from a video/audio file into an MP4. Requires at least one video or audio stream.

| Option | Type | Default | Allowed Values / Constraints |
|---|---|---|---|
| `start` | float | `0` | `>= 0` and `< source duration_seconds` |
| `duration` | float | **Required** | `0.1` to `3600` seconds (and `<= MAX_VIDEO_DURATION_SECONDS`); `start + duration <= source duration + 0.5` |
| `mode` | string | `"reencode"` | `"reencode"` (`libx264`/`aac`), `"copy"` (stream copy `-c copy`) |
| `format` | string | `"mp4"` | `"mp4"` only |

**Example:**
```json
{
  "start": 5.0,
  "duration": 15.5,
  "mode": "reencode",
  "format": "mp4"
}
```

### 5.5 `audio.hls`

Transcodes audio into an adaptive HLS tree in **one job**: a master playlist, one
playlist + `segment_%03d.ts` set per quality, optionally `waveform.json` and a
loudness (LUFS) measurement. This is the profile Musix uses for its streaming
pipeline (64k/128k/256k AAC, 6s segments). Requires an audio stream.

| Option | Type | Default | Allowed Values / Constraints |
|---|---|---|---|
| `qualities` | string[] | `["64k","128k","256k"]` | 1–4 entries from `32k, 64k, 96k, 128k, 192k, 256k, 320k`; no duplicates; stored ascending |
| `segment_seconds` | integer | `6` (or `HLS_SEGMENT_SECONDS`) | `2` to `10` |
| `include_waveform` | boolean | `true` | Emits `waveform.json` (`{"peaks":[…]}` with 100 peaks) at the tree root |
| `include_loudness` | boolean | `false` | Measures integrated loudness; returned as `loudness_lufs` in status/callback |

Output tree (job root = `outputs[0]` master playlist):

```
{job_id|output_path_prefix}/
├── master.m3u8            (#EXT-X-STREAM-INF:BANDWIDTH=64000,CODECS="mp4a.40.2" → 64k/playlist.m3u8, …)
├── waveform.json          (when include_waveform)
├── 64k/{playlist.m3u8, segment_000.ts, …}
├── 128k/{playlist.m3u8, segment_000.ts, …}
└── 256k/{playlist.m3u8, segment_000.ts, …}
```

On completion the status response lists every file in `outputs[]`
(`key`, `size_bytes`, `content_type`, `checksum_sha256`), the singular
`output` describes `master.m3u8`, and `loudness_lufs` / `probe` are included
when available. Download the master via `GET /jobs/{id}/download`, or any
single file via `GET /jobs/{id}/download?path=64k/segment_000.ts`.

Signed jobs may set **`output_path_prefix`** (e.g. a Musix song UUID) so
outputs are published under `{OUTPUT_PREFIX}/{output_path_prefix}/…` instead
of the job id — this makes re-processing stable (`job_id="{uuid}_r2"`,
`output_path_prefix="{uuid}"`).

**Example:**
```json
{
  "qualities": ["64k", "128k", "256k"],
  "segment_seconds": 6,
  "include_waveform": true,
  "include_loudness": true
}
```

---

## 6. Webhook Callbacks

When a job has `callback_url` set, the worker sends an HTTP `POST` request upon reaching a terminal state (`completed`, `failed`, or `canceled`) with up to 3 attempts (1s, 2s backoff). Redirects are disabled, and private/loopback IPs are blocked unless explicitly listed in `CALLBACK_HOST_ALLOWLIST`.

**Headers:**
- `Content-Type: application/json`
- `X-Timestamp`: Unix epoch seconds *(present when `CALLBACK_SIGNING_SECRET` is set)*
- `X-Signature`: Hex `HMAC-SHA256(CALLBACK_SIGNING_SECRET, "<X-Timestamp>.<raw_json_body>")` *(present when `CALLBACK_SIGNING_SECRET` is set)*

**Payload:**
```json
{
  "job_id": "clip_001",
  "callback_id": "cb_123",
  "status": "completed",
  "outputs": [
    {
      "key": "output/clip_001/output.mp4",
      "size_bytes": 245760,
      "content_type": "video/mp4",
      "checksum_sha256": "..."
    }
  ]
}
```
*(On failure, `error_code` and `error_message` are populated instead of `outputs`.)*

---

## 7. Error Codes Reference

| HTTP Status | `error.code` | Description |
|---|---|---|
| `400` | `invalid_request` | Malformed multipart/JSON body, missing required field, or invalid parameter |
| `401` | `unauthorized` | Missing, invalid, or revoked API key; missing/invalid/expired/replayed HMAC signature |
| `403` | `forbidden` | API key lacks the required scope (`probe`, `jobs:write`, `jobs:read`) |
| `404` | `not_found` | Job ID not found (or not owned by the caller), or output files deleted/expired |
| `409` | `job_not_ready` | Output download requested before job status reached `completed` |
| `409` | `conflict` | Duplicate `job_id` with a mismatched payload |
| `413` | `file_too_large` | Uploaded file exceeds `MAX_UPLOAD_BYTES` / key quota, or signed JSON exceeds 64 KiB |
| `415` | `unsupported_media` | File extension or `operation` is not on the allowlist |
| `422` | `invalid_media` | Unreadable/empty media, missing required stream, or exceeds duration/dimension limits |
| `422` | `invalid_profile` | Unknown `profile` name |
| `422` | `invalid_options` | Unknown option keys or invalid option values (see `error.details`) |
| `422` | `encoder_unavailable` | Required FFmpeg encoder (`libx264`, `libx265`, `aac`, etc.) is not installed |
| `429` | `rate_limited` | Per-key request rate limit or `MAX_CONCURRENT_UPLOADS` exceeded |
| `429` | `queue_full` | Per-key queue limit reached |
| `500` | `internal_error` | Unexpected server/database/filesystem error |
| `502` | `storage_error` | Failed to stream output from S3/R2 object storage |
| `503` | `queue_full` | Global service queue limit reached |
| `503` | `service_unavailable` | One or more `/readyz` checks failed |
| `507` | `insufficient_storage` | Free disk space below `MIN_FREE_DISK_MB` + upload size |
