#!/usr/bin/env bash
set -euo pipefail
set -a
source .env.local
set +a
mkdir -p "$(dirname "$DATABASE_PATH")" "$UPLOAD_DIR" "$OUTPUT_DIR" "$TEMP_DIR"
go run ./cmd/ffmpeg-api migrate
go run ./cmd/ffmpeg-api serve
