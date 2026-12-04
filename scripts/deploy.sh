#!/usr/bin/env bash
# Build a static binary and install it atomically. Run as root on the VPS.
set -euo pipefail

REPO_DIR="${REPO_DIR:-$(cd "$(dirname "$0")/.." && pwd)}"
BIN_DIR="${BIN_DIR:-/opt/ffmpeg-api/bin}"
VERSION="${VERSION:-$(cd "$REPO_DIR" && git describe --tags --always 2>/dev/null || echo dev)}"

cd "$REPO_DIR"
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/developer-badhan/ffmpeg-api/internal/version.Version=${VERSION}" \
  -o /tmp/ffmpeg-api.new ./cmd/ffmpeg-api

install -d -o ffmpegapi -g ffmpegapi -m 0750 "$BIN_DIR"
install -m 0750 -o ffmpegapi -g ffmpegapi /tmp/ffmpeg-api.new "$BIN_DIR/ffmpeg-api.new"
mv "$BIN_DIR/ffmpeg-api.new" "$BIN_DIR/ffmpeg-api"
rm -f /tmp/ffmpeg-api.new

echo "Installed $BIN_DIR/ffmpeg-api ($VERSION)"
echo "Restart with: systemctl restart ffmpeg-api"
