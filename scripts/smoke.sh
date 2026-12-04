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
