# FFmpeg Processing API

A standalone Go service that accepts media over HTTP, queues it, and processes
it with FFmpeg/FFprobe. It is framework-independent: any HTTP client (including
Laravel/PHP) can call it, but **this repository contains only the Go service** —
no PHP code is included.

> Build status: in progress. See the staged commit history for what is
> implemented at each point. Full documentation is added in the final stage.

## Current status

- [x] Stage 0 — Go module, config, initial HTTP server, `/health`, `/ready`, `doctor`
- [ ] Stage 1 — SQLite, migrations, API keys, auth, rate limiting
- [ ] Stage 2 — Streaming upload and probe
- [ ] Stage 3 — Profiles and FFmpeg runner
- [ ] Stage 4 — Job queue, worker, progress, cancellation
- [ ] Stage 5 — Download, delete, cleanup, disk guard
- [ ] Stage 6 — Deployment configuration
- [ ] Stage 8 — Docs, OpenAPI, Postman, CI
- [ ] Stage 9 — Musix audio profiles (Go only)

**Explicitly skipped (PHP only):** the implementation plan's §17 and Stage 7
describe a Laravel/PHP client (`FfmpegApiClient`, `config/media.php`,
`RemoteAudioProcessor`, Musix jobs). None of that is built here by design.

## Quick start (Stage 0)

```bash
cp .env.example .env.local
mkdir -p var/database var/uploads var/outputs var/temp
chmod +x scripts/dev.sh
./scripts/dev.sh
curl -fsS http://127.0.0.1:8080/api/v1/health
```
