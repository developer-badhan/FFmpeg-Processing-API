#!/usr/bin/env bash
# Manual acceptance check against a running service.
set -euo pipefail

BASE="${BASE:-http://127.0.0.1:8080}"
KEY="${FFMPEG_API_KEY:?set FFMPEG_API_KEY}"

curl -fsS "$BASE/api/v1/health"
curl -fsS "$BASE/api/v1/ready"

curl -fsS -X POST "$BASE/api/v1/probe" \
  -H "Authorization: Bearer $KEY" \
  -F "file=@testdata/sample.mp4"

JOB=$(curl -fsS -X POST "$BASE/api/v1/jobs" \
  -H "Authorization: Bearer $KEY" \
  -F "file=@testdata/sample.mp4" \
  -F "profile=video.compress" \
  -F 'options={"crf":28,"resolution":"480p"}' | jq -r '.data.job_id')

echo "Job: $JOB"

for _ in $(seq 1 120); do
  STATUS=$(curl -fsS "$BASE/api/v1/jobs/$JOB" -H "Authorization: Bearer $KEY")
  STATE=$(echo "$STATUS" | jq -r '.data.status')
  echo "$STATE $(echo "$STATUS" | jq -r '.data.progress')%"
  [ "$STATE" = "completed" ] && break
  [ "$STATE" = "failed" ] && { echo "$STATUS" | jq .; exit 1; }
  sleep 2
done

curl -fsS "$BASE/api/v1/jobs/$JOB/download" \
  -H "Authorization: Bearer $KEY" -o /tmp/ffmpeg-api-output.mp4
ffprobe -v error -show_entries format=duration,size -of json /tmp/ffmpeg-api-output.mp4

curl -fsS -X DELETE "$BASE/api/v1/jobs/$JOB" \
  -H "Authorization: Bearer $KEY" -o /dev/null -w 'delete: %{http_code}\n'
