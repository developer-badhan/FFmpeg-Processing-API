#!/usr/bin/env bash
# One-time VPS preparation for Ubuntu 24.04. Run as root.
set -euo pipefail

SERVICE_USER=ffmpegapi
apt update && apt upgrade -y
apt install -y ffmpeg nginx certbot python3-certbot-nginx sqlite3 curl ufw

if ! id "$SERVICE_USER" >/dev/null 2>&1; then
  useradd --system --home /var/lib/ffmpeg-api --shell /usr/sbin/nologin "$SERVICE_USER"
fi

install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0750 /opt/ffmpeg-api
install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0750 /var/lib/ffmpeg-api
install -d -o "$SERVICE_USER" -g "$SERVICE_USER" -m 0750 \
  /var/lib/ffmpeg-api/storage/app/private/originals \
  /var/lib/ffmpeg-api/storage/app/private/outputs \
  /var/lib/ffmpeg-api/storage/app/private/streams \
  /var/lib/ffmpeg-api/storage/app/temp \
  /var/lib/ffmpeg-api/storage/database
install -d -o root -g "$SERVICE_USER" -m 0750 /etc/ffmpeg-api

echo "Prepared directories and service user. Next:"
echo "  1. Install Go 1.23+ from https://go.dev/dl/"
echo "  2. Build with scripts/deploy.sh"
echo "  3. Copy deploy/ffmpeg-api.env.example to /etc/ffmpeg-api/ffmpeg-api.env"
echo "  4. Copy deploy/ffmpeg-api.service to /etc/systemd/system/"
echo "  5. Run ffmpeg-api migrate, doctor and key create"
echo "  6. Run certbot, reload nginx and enable the service"
