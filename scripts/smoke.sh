#!/usr/bin/env bash
# Manual acceptance check against a running service.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

BASE="${BASE:-http://127.0.0.1:8080}"
KEY="${FFMPEG_API_KEY:-}"

json_field() {
  local field="$1"
  if command -v jq >/dev/null 2>&1; then
    jq -r "$field"
  else
    python3 -c 'import json, sys; d = json.load(sys.stdin)
for k in sys.argv[1].lstrip(".").split("."):
    d = d.get(k) if isinstance(d, dict) else None
print("" if d is None else d)' "$field"
  fi
}

if [ -z "$KEY" ]; then
  echo "==> FFMPEG_API_KEY not set; creating a temporary 'smoke' API key..."
  KEY="$(go run ./cmd/ffmpeg-api key create --name smoke --rate-limit 600 --max-concurrent 2 | awk -F': ' '/Key \(shown once/{print $2}')"
  if [ -z "$KEY" ]; then
    echo "Error: failed to create API key. Set FFMPEG_API_KEY manually." >&2
    exit 1
  fi
  echo "==> Created smoke key: ${KEY:0:12}..."
fi

if [ ! -f testdata/sample.mp4 ]; then
  echo "==> testdata/sample.mp4 missing; generating fixtures..."
  ./scripts/gen-fixtures.sh
fi

echo "==> Checking health & readiness..."
curl -fsS "$BASE/healthz" && echo
curl -fsS "$BASE/readyz" && echo

echo "==> Probing testdata/sample.mp4..."
curl -fsS -X POST "$BASE/api/v1/probe" \
  -H "Authorization: Bearer $KEY" \
  -F "file=@testdata/sample.mp4" && echo

echo "==> Submitting video.compress job..."
JOB=$(curl -fsS -X POST "$BASE/api/v1/jobs" \
  -H "Authorization: Bearer $KEY" \
  -F "file=@testdata/sample.mp4" \
  -F "profile=video.compress" \
  -F 'options={"crf":28,"resolution":"480p"}' | json_field '.data.job_id')

echo "Job: $JOB"

for _ in $(seq 1 120); do
  STATUS=$(curl -fsS "$BASE/api/v1/jobs/$JOB" -H "Authorization: Bearer $KEY")
  STATE=$(echo "$STATUS" | json_field '.data.status')
  echo "$STATE $(echo "$STATUS" | json_field '.data.progress')%"
  [ "$STATE" = "completed" ] && break
  [ "$STATE" = "failed" ] && { echo "$STATUS"; exit 1; }
  sleep 2
done

echo "==> Downloading output..."
curl -fsS "$BASE/api/v1/jobs/$JOB/download" \
  -H "Authorization: Bearer $KEY" -o /tmp/ffmpeg-api-output.mp4
ffprobe -v error -show_entries format=duration,size -of json /tmp/ffmpeg-api-output.mp4

echo "==> Deleting job..."
curl -fsS -X DELETE "$BASE/api/v1/jobs/$JOB" \
  -H "Authorization: Bearer $KEY" -o /dev/null -w 'delete: %{http_code}\n'

echo "==> Submitting audio.hls job (multi-quality, one call)..."
if [ ! -f testdata/sample.mp3 ]; then
  ./scripts/gen-fixtures.sh
fi
HLS_JOB=$(curl -fsS -X POST "$BASE/api/v1/jobs" \
  -H "Authorization: Bearer $KEY" \
  -F "file=@testdata/sample.mp3" \
  -F "profile=audio.hls" \
  -F 'options={"qualities":["64k","128k"],"segment_seconds":6,"include_waveform":true,"include_loudness":true}' | json_field '.data.job_id')
echo "HLS Job: $HLS_JOB"

for _ in $(seq 1 120); do
  HLS_STATUS=$(curl -fsS "$BASE/api/v1/jobs/$HLS_JOB" -H "Authorization: Bearer $KEY")
  HLS_STATE=$(echo "$HLS_STATUS" | json_field '.data.status')
  echo "$HLS_STATE $(echo "$HLS_STATUS" | json_field '.data.progress')%"
  [ "$HLS_STATE" = "completed" ] && break
  [ "$HLS_STATE" = "failed" ] && { echo "$HLS_STATUS"; exit 1; }
  sleep 2
done

echo "==> Verifying HLS tree outputs..."
echo "$HLS_STATUS" | grep -q "master.m3u8" || { echo "master.m3u8 missing from outputs"; exit 1; }
echo "$HLS_STATUS" | grep -q "waveform.json" || { echo "waveform.json missing from outputs"; exit 1; }

echo "==> Downloading master playlist and one segment..."
curl -fsS "$BASE/api/v1/jobs/$HLS_JOB/download" \
  -H "Authorization: Bearer $KEY" | tee /tmp/ffmpeg-api-master.m3u8
grep -q "BANDWIDTH=64000" /tmp/ffmpeg-api-master.m3u8 || { echo "64k rendition missing from master"; exit 1; }
curl -fsS "$BASE/api/v1/jobs/$HLS_JOB/download?path=64k/segment_000.ts" \
  -H "Authorization: Bearer $KEY" -o /tmp/ffmpeg-api-segment.ts
test -s /tmp/ffmpeg-api-segment.ts || { echo "segment download empty"; exit 1; }

echo "==> Deleting HLS job..."
curl -fsS -X DELETE "$BASE/api/v1/jobs/$HLS_JOB" \
  -H "Authorization: Bearer $KEY" -o /dev/null -w 'delete: %{http_code}\n'

echo "Smoke test passed."
