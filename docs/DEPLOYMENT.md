# Production Deployment Guide (Static Binary on Ubuntu 24.04 VPS)

This guide explains how to build the **static `ffmpeg-api` Go binary** (`CGO_ENABLED=0`) and deploy it to a production Linux VPS behind **Nginx (TLS)** and **systemd**.

Because this project uses pure-Go SQLite (`modernc.org/sqlite`), the compiled binary has **zero C/CGO runtime library dependencies** and only relies on `ffmpeg` and `ffprobe` being installed on the host.

---

## 1. Architecture & Directory Layout in Production

| Path | Owner / Mode | Purpose |
|---|---|---|
| `/opt/ffmpeg-api/bin/ffmpeg-api` | `ffmpegapi:ffmpegapi` (`0750`) | Compiled static Go binary |
| `/opt/ffmpeg-api/src` | `root:root` | Git checkout (when building directly on the VPS) |
| `/etc/ffmpeg-api/ffmpeg-api.env` | `root:ffmpegapi` (`0640`) | Production environment file (`EnvironmentFile` for systemd) |
| `/var/lib/ffmpeg-api/storage/database/ffmpeg.db` | `ffmpegapi:ffmpegapi` (`0750` dir) | SQLite database (WAL mode) |
| `/var/lib/ffmpeg-api/storage/app/private/originals` | `ffmpegapi:ffmpegapi` (`0750`) | Incoming uploads (`source.{ext}` per job) |
| `/var/lib/ffmpeg-api/storage/app/private/outputs` | `ffmpegapi:ffmpegapi` (`0750`) | Processed single-file job outputs |
| `/var/lib/ffmpeg-api/storage/app/private/streams` | `ffmpegapi:ffmpegapi` (`0750`) | HLS trees from `audio.hls` jobs |
| `/var/lib/ffmpeg-api/storage/app/temp` | `ffmpegapi:ffmpegapi` (`0750`) | Per-job FFmpeg working directories |

All paths derive from `STORAGE_ROOT` (`/var/lib/ffmpeg-api/storage`); legacy per-path env vars (`DATABASE_PATH`, `UPLOAD_DIR`, `OUTPUT_DIR`, `STREAMS_DIR`, `TEMP_DIR`) still override when set, so existing deployments can keep the old layout.
| `/etc/systemd/system/ffmpeg-api.service` | `root:root` (`0644`) | Hardened systemd unit |
| `/etc/nginx/sites-available/ffmpeg-api` | `root:root` (`0644`) | Nginx TLS reverse proxy config |

Traffic flow in production:

```text
Client (HTTPS) ──▶ Nginx (:443 TLS) ──▶ 127.0.0.1:8080 (ffmpeg-api serve) ──▶ FFmpeg/FFprobe + SQLite
```

---

## 2. Step 1 — Prepare the Production VPS

SSH into your Ubuntu 24.04 server as `root` (or with `sudo`) and run [`deploy/install.sh`](../deploy/install.sh).

### Option A: Using the included `deploy/install.sh` script

Clone the repo to `/opt/ffmpeg-api/src` first, then run the install script:

```bash
sudo mkdir -p /opt/ffmpeg-api
sudo git clone https://github.com/developer-badhan/FFmpeg-Processing-API.git /opt/ffmpeg-api/src
cd /opt/ffmpeg-api/src
sudo bash deploy/install.sh
```

What `deploy/install.sh` does:
1. Updates `apt` and installs `ffmpeg`, `nginx`, `certbot`, `python3-certbot-nginx`, `sqlite3`, `curl`, and `ufw`.
2. Creates the unprivileged system user `ffmpegapi` (`--home /var/lib/ffmpeg-api --shell /usr/sbin/nologin`).
3. Creates `/opt/ffmpeg-api`, `/var/lib/ffmpeg-api/storage/{database,app/private/originals,app/private/outputs,app/private/streams,app/temp}`, and `/etc/ffmpeg-api` with secure ownership and permissions (`0750`).

### Option B: Manual Go installation (required only if building directly on the VPS)

Do **not** rely on `apt install golang`, which may install an older Go version. Install Go 1.23+ (e.g., 1.26.x) from the official tarball:

```bash
GO_VERSION=1.26.5
curl -LO "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz"
sudo rm -rf /usr/local/go
sudo tar -C /usr/local -xzf "go${GO_VERSION}.linux-amd64.tar.gz"
rm "go${GO_VERSION}.linux-amd64.tar.gz"
echo 'export PATH=$PATH:/usr/local/go/bin' | sudo tee /etc/profile.d/go.sh
source /etc/profile.d/go.sh
go version
```

> **Note:** If you cross-compile the binary on your CI server or local machine (Option B in Step 3), you do **not** need Go installed on the production VPS at all.

---

## 3. Step 2 — Build and Install the Static Binary

You can build and install the binary either **directly on the VPS** or **locally/CI and upload the single binary**.

### Method 1: Build & Install on the VPS with `scripts/deploy.sh` (Recommended)

`scripts/deploy.sh` compiles a stripped, static binary (`CGO_ENABLED=0`) with the git tag/commit injected into `version.Version` and installs it atomically:

```bash
cd /opt/ffmpeg-api/src
sudo REPO_DIR=/opt/ffmpeg-api/src bash scripts/deploy.sh
```

What `scripts/deploy.sh` runs under the hood:
```bash
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X github.com/developer-badhan/ffmpeg-api/internal/version.Version=${VERSION}" \
  -o /tmp/ffmpeg-api.new ./cmd/ffmpeg-api
install -d -o ffmpegapi -g ffmpegapi -m 0750 /opt/ffmpeg-api/bin
install -m 0750 -o ffmpegapi -g ffmpegapi /tmp/ffmpeg-api.new /opt/ffmpeg-api/bin/ffmpeg-api.new
mv /opt/ffmpeg-api/bin/ffmpeg-api.new /opt/ffmpeg-api/bin/ffmpeg-api
```

Verify the installed binary:

```bash
/opt/ffmpeg-api/bin/ffmpeg-api version
```

### Method 2: Build Locally (or in CI) and Upload the Binary

If you want to keep source code and Go off the production VPS:

1. **On your local Linux/macOS/WSL machine** (inside the repo):

   ```bash
   # Build using Makefile (for Linux x86_64 host)
   make build
   # Output: bin/ffmpeg-api

   # Or cross-compile explicitly for Linux amd64 / arm64 with stripped symbols:
   VERSION=$(git describe --tags --always 2>/dev/null || echo dev)
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath \
     -ldflags "-s -w -X github.com/developer-badhan/ffmpeg-api/internal/version.Version=${VERSION}" \
     -o bin/ffmpeg-api ./cmd/ffmpeg-api
   ```

2. **Upload to the VPS and install atomically**:

   ```bash
   scp bin/ffmpeg-api root@your-vps-ip:/tmp/ffmpeg-api.new
   ```

   Then on the VPS:

   ```bash
   sudo install -d -o ffmpegapi -g ffmpegapi -m 0750 /opt/ffmpeg-api/bin
   sudo install -m 0750 -o ffmpegapi -g ffmpegapi /tmp/ffmpeg-api.new /opt/ffmpeg-api/bin/ffmpeg-api.new
   sudo mv /opt/ffmpeg-api/bin/ffmpeg-api.new /opt/ffmpeg-api/bin/ffmpeg-api
   sudo rm -f /tmp/ffmpeg-api.new
   ```

---

## 4. Step 3 — Configure Production Environment (`/etc/ffmpeg-api/ffmpeg-api.env`)

Copy `deploy/ffmpeg-api.env.example` to `/etc/ffmpeg-api/ffmpeg-api.env` and lock down permissions so only `root` and the `ffmpegapi` group can read it:

```bash
sudo cp /opt/ffmpeg-api/src/deploy/ffmpeg-api.env.example /etc/ffmpeg-api/ffmpeg-api.env
sudo chown root:ffmpegapi /etc/ffmpeg-api/ffmpeg-api.env
sudo chmod 0640 /etc/ffmpeg-api/ffmpeg-api.env
```

Generate strong random signing secrets (run twice for two distinct secrets):

```bash
openssl rand -hex 32
```

Edit `/etc/ffmpeg-api/ffmpeg-api.env`:

```ini
APP_ENV=production
HTTP_ADDR=127.0.0.1:8080
PUBLIC_BASE_URL=https://ffmpeg.example.com
TRUST_PROXY=true

STORAGE_ROOT=/var/lib/ffmpeg-api/storage
HLS_SEGMENT_SECONDS=6

FFMPEG_BINARY=/usr/bin/ffmpeg
FFPROBE_BINARY=/usr/bin/ffprobe

MAX_UPLOAD_BYTES=2147483648
MAX_INPUT_BYTES=1073741824
WORKER_CONCURRENCY=1
MAX_CONCURRENT_UPLOADS=2
MIN_FREE_DISK_MB=2048
JOB_OUTPUT_RETENTION_HOURS=24
JOB_ROW_RETENTION_DAYS=7
QUEUE_SIZE=100

LOG_LEVEL=info
LOG_FORMAT=json
AUTO_MIGRATE=true

JOB_SIGNING_SECRET=<paste-64-hex-secret-1>
CALLBACK_SIGNING_SECRET=<paste-64-hex-secret-2>
CALLBACK_HOST_ALLOWLIST=your-app.example.com
```

### Important production settings
- **`HTTP_ADDR=127.0.0.1:8080`**: Bind only to loopback so Nginx handles TLS and external traffic.
- **`PUBLIC_BASE_URL`**: Set to your real `https://` domain so `status_url` and `download_url` in API responses use HTTPS.
- **`WORKER_CONCURRENCY=1` (or `2`)**: On a 2 GB RAM VPS, a single 1080p `libx264` job can use 1–1.5 GB of RAM; start with `1`.
- **`LOG_FORMAT=json`**: Structured JSON logs captured cleanly by `journalctl`.

---

## 5. Step 4 — Run Migrations, Doctor Check & Create API Keys

Run CLI commands **as the `ffmpegapi` user** with the production env file loaded so SQLite files are owned by `ffmpegapi:ffmpegapi` (never `root`!):

```bash
# 1. Apply idempotent SQLite migrations
sudo -u ffmpegapi bash -c 'set -a; source /etc/ffmpeg-api/ffmpeg-api.env; set +a; /opt/ffmpeg-api/bin/ffmpeg-api migrate'

# 2. Verify binaries, encoders, directories, database, and disk space
sudo -u ffmpegapi bash -c 'set -a; source /etc/ffmpeg-api/ffmpeg-api.env; set +a; /opt/ffmpeg-api/bin/ffmpeg-api doctor'

# 3. Create a production API key (copy the printed ffk_... key immediately!)
sudo -u ffmpegapi bash -c 'set -a; source /etc/ffmpeg-api/ffmpeg-api.env; set +a; /opt/ffmpeg-api/bin/ffmpeg-api key create --name prod-client --rate-limit 120 --max-concurrent 2'
```

To inspect or revoke keys later:

```bash
sudo -u ffmpegapi bash -c 'set -a; source /etc/ffmpeg-api/ffmpeg-api.env; set +a; /opt/ffmpeg-api/bin/ffmpeg-api key list'
sudo -u ffmpegapi bash -c 'set -a; source /etc/ffmpeg-api/ffmpeg-api.env; set +a; /opt/ffmpeg-api/bin/ffmpeg-api key revoke --prefix ffk_ab12cd34'
```

---

## 6. Step 5 — Install and Enable the systemd Service

Copy [`deploy/ffmpeg-api.service`](../deploy/ffmpeg-api.service) and start the service:

```bash
sudo cp /opt/ffmpeg-api/src/deploy/ffmpeg-api.service /etc/systemd/system/ffmpeg-api.service
sudo systemctl daemon-reload
sudo systemctl enable --now ffmpeg-api
```

Check status and logs:

```bash
sudo systemctl status ffmpeg-api
sudo journalctl -u ffmpeg-api -f
```

### systemd hardening included in `deploy/ffmpeg-api.service`
- Runs as `User=ffmpegapi`, `Group=ffmpegapi`, `UMask=0077`
- `NoNewPrivileges=true`, `PrivateTmp=true`, `PrivateDevices=true`, `ProtectSystem=strict`, `ProtectHome=true`, `MemoryDenyWriteExecute=true`
- `ReadWritePaths=/var/lib/ffmpeg-api` (only `/var/lib/ffmpeg-api` is writable)
- Resource caps: `MemoryMax=1500M`, `CPUQuota=180%`, `TasksMax=256`, `TimeoutStopSec=60`

> **Optional standalone worker:** If you later want to separate the HTTP server (`serve --no-worker`) and worker (`worker`), both share the same SQLite database safely via WAL mode.

---

## 7. Step 6 — Configure Nginx & Let's Encrypt TLS

Copy [`deploy/nginx.conf`](../deploy/nginx.conf) and replace `ffmpeg.example.com` with your real domain:

```bash
sudo cp /opt/ffmpeg-api/src/deploy/nginx.conf /etc/nginx/sites-available/ffmpeg-api
sudo sed -i 's/ffmpeg.example.com/ffmpeg.yourdomain.com/g' /etc/nginx/sites-available/ffmpeg-api
sudo ln -sf /etc/nginx/sites-available/ffmpeg-api /etc/nginx/sites-enabled/ffmpeg-api
sudo rm -f /etc/nginx/sites-enabled/default
```

Obtain a TLS certificate with Certbot (temporarily comment out the `443` server block first if certificates don't exist yet, or run `certbot --nginx` with a port-80 server block, then apply the full `deploy/nginx.conf`):

```bash
sudo certbot --nginx -d ffmpeg.yourdomain.com
sudo nginx -t && sudo systemctl reload nginx
```

> **Cloudflare DNS warning:** If you use Cloudflare DNS, set the API hostname record to **DNS-only (grey cloud)** so large media uploads bypass Cloudflare's ~100 MB free-plan body size limit.

---

## 8. Step 7 — Configure Firewall (`ufw`)

Allow SSH, HTTP, and HTTPS only — **do not expose port 8080**:

```bash
sudo ufw default deny incoming
sudo ufw default allow outgoing
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw enable
sudo ufw status
```

---

## 9. Step 8 — Verify Production Deployment & Reboot Survival

```bash
# 1. Service active check
systemctl is-active ffmpeg-api

# 2. Public health & readiness checks over HTTPS
curl -fsS https://ffmpeg.yourdomain.com/healthz
curl -fsS https://ffmpeg.yourdomain.com/readyz

# 3. Authenticated probe test (replace with your production key)
curl -fsS -X POST https://ffmpeg.yourdomain.com/api/v1/probe \
  -H "Authorization: Bearer ffk_your_prod_key" \
  -F "file=@testdata/sample.mp4"

# 4. Reboot survival check
sudo reboot
# After reconnecting:
systemctl is-active ffmpeg-api
curl -fsS https://ffmpeg.yourdomain.com/readyz
```

---

## 10. Upgrading & Rolling Back in Production

### Zero-hassle upgrade (with rollback backup)

```bash
# 1. Save previous binary for instant rollback
sudo cp /opt/ffmpeg-api/bin/ffmpeg-api /opt/ffmpeg-api/bin/ffmpeg-api.prev

# 2. Pull latest code and build new binary
cd /opt/ffmpeg-api/src
sudo git pull --ff-only origin main
sudo REPO_DIR=/opt/ffmpeg-api/src bash scripts/deploy.sh

# 3. Run idempotent migrations (also runs automatically if AUTO_MIGRATE=true)
sudo -u ffmpegapi bash -c 'set -a; source /etc/ffmpeg-api/ffmpeg-api.env; set +a; /opt/ffmpeg-api/bin/ffmpeg-api migrate'

# 4. Restart systemd service (gracefully waits for running jobs / requeues interrupted jobs)
sudo systemctl restart ffmpeg-api
curl -fsS https://ffmpeg.yourdomain.com/readyz
```

### Rollback to previous binary

```bash
sudo mv /opt/ffmpeg-api/bin/ffmpeg-api.prev /opt/ffmpeg-api/bin/ffmpeg-api
sudo systemctl restart ffmpeg-api
curl -fsS https://ffmpeg.yourdomain.com/healthz
```
