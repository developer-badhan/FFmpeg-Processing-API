#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

ENV_FILE="${ENV_FILE:-.env.local}"
if [ ! -f "$ENV_FILE" ]; then
  if [ -f .env.example ]; then
    echo "Creating $ENV_FILE from .env.example..."
    cp .env.example "$ENV_FILE"
  else
    echo "Error: $ENV_FILE not found and no .env.example available." >&2
    exit 1
  fi
fi

# Safely load env file (handles CRLF line endings, comments, and quoted values).
load_env_file() {
  local file="$1"
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line%$'\r'}"
    # Skip empty lines and comment lines
    [[ "$line" =~ ^[[:space:]]*$ || "$line" =~ ^[[:space:]]*# ]] && continue
    line="${line#export }"
    if [[ "$line" =~ ^([A-Za-z_][A-Za-z0-9_]*)=(.*)$ ]]; then
      local key="${BASH_REMATCH[1]}"
      local val="${BASH_REMATCH[2]}"
      # Trim leading/trailing whitespace
      val="${val#"${val%%[![:space:]]*}"}"
      val="${val%"${val##*[![:space:]]}"}"
      # Strip matching surrounding quotes or trailing inline comment
      if [[ "$val" =~ ^\"(.*)\"$ ]]; then
        val="${BASH_REMATCH[1]}"
      elif [[ "$val" =~ ^\'(.*)\'$ ]]; then
        val="${BASH_REMATCH[1]}"
      else
        val="${val%% #*}"
        val="${val%%$'\t'#*}"
        val="${val%"${val##*[![:space:]]}"}"
      fi
      if [ -z "${!key:-}" ]; then
        export "$key=$val"
      fi
    fi
  done < "$file"
}

load_env_file "$ENV_FILE"

export STORAGE_ROOT="${STORAGE_ROOT:-./storage}"
export DATABASE_PATH="${DATABASE_PATH:-$STORAGE_ROOT/database/ffmpeg.db}"
export UPLOAD_DIR="${UPLOAD_DIR:-$STORAGE_ROOT/app/private/originals}"
export OUTPUT_DIR="${OUTPUT_DIR:-$STORAGE_ROOT/app/private/outputs}"
export STREAMS_DIR="${STREAMS_DIR:-$STORAGE_ROOT/app/private/streams}"
export TEMP_DIR="${TEMP_DIR:-$STORAGE_ROOT/app/temp}"
export TEMP_ROOT="${TEMP_ROOT:-$TEMP_DIR}"

mkdir -p "$(dirname "$DATABASE_PATH")" "$UPLOAD_DIR" "$OUTPUT_DIR" "$STREAMS_DIR" "$TEMP_DIR" "$TEMP_ROOT"

echo "==> Running database migrations ($DATABASE_PATH)..."
go run ./cmd/ffmpeg-api migrate

echo "==> Checking API keys..."
KEY_LIST_OUTPUT="$(go run ./cmd/ffmpeg-api key list)"
if echo "$KEY_LIST_OUTPUT" | grep -q "No API keys yet"; then
  echo "==> No API keys found; creating initial 'dev' API key..."
  go run ./cmd/ffmpeg-api key create --name dev --rate-limit 600 --max-concurrent 2
else
  echo "$KEY_LIST_OUTPUT"
  echo "Tip: create another key anytime with: make key (or go run ./cmd/ffmpeg-api key create --name dev)"
fi

echo "==> Starting ffmpeg-api on ${HTTP_ADDR:-127.0.0.1:8080} (env=${APP_ENV:-development})..."

# AIR=1 runs the server under Air (hot reload) via `go run` — no global
# install required, exactly like `npx`. Any .go change rebuilds + restarts.
if [ "${AIR:-0}" = "1" ]; then
  echo "==> Hot-reload mode (air via go run). Edit any .go file to auto-reload."
  exec go run github.com/air-verse/air@latest -c .air.toml
fi

exec go run ./cmd/ffmpeg-api serve
