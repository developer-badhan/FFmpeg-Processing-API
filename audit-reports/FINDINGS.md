# Prioritized Findings List

| ID | Severity | Category | Title | Primary Location |
|---|---|---|---|---|
| **CRIT-01** | Critical | Security (DoS) | Unauthenticated 1 GiB memory exhaustion on `POST /v1/jobs` before HMAC check | `internal/api/jobs_signed_create.go:34-79` |
| **CRIT-02** | Critical | Security (IDOR) | Cross-tenant IDOR on all signed jobs (`api_key_id IS NULL`) & unscoped `Delete` | `internal/db/jobs.go:165-170,323-339,392` |
| **HIGH-01** | High | Data Integrity | Variable-length `RFC3339Nano` timestamps break SQLite `<` & `ORDER BY` comparisons | `internal/db/jobs.go:180,238,360,404` |
| **HIGH-02** | High | Reliability | Graceful shutdown kills active FFmpeg jobs immediately & races `sync.WaitGroup` | `cmd/ffmpeg-api/serve.go:111-122`, `internal/jobs/manager.go:69-99` |
| **HIGH-03** | High | Broken Feature | `GET /jobs/{id}` `output` metadata always `nil` in S3/R2 mode (`os.Stat` on local disk) | `internal/api/jobs_status.go:51-61` |
| **HIGH-04** | High | Broken Feature / SSRF | Webhook callback delivery, signing, and dial-time SSRF protection missing | `internal/jobs/runner.go`, `internal/api/jobs_signed_create.go:236-249` |
| **HIGH-05** | High | Data Integrity | `MarkCanceled` ignores `workerID`, allowing stale workers to overwrite reclaimed jobs | `internal/db/jobs.go:312-320` |
| **HIGH-06** | High | Bug / Availability | Cloud job fail/cancel calls `os.Remove(filepath.Join(UploadDir, ""))` on `UploadDir` | `internal/jobs/runner.go:326,332` |
| **HIGH-07** | High | Scalability | Signed jobs globally serialized to concurrency `1` in `ClaimOne` | `internal/db/jobs.go:190-197` |
| **HIGH-08** | High | Infra Security | Predictable `/tmp/ffmpeg-api.new` build path & service-owned binary in `deploy.sh` | `scripts/deploy.sh:10-17` |
| **MED-01** | Medium | Security (Path Traversal) | Unvalidated `job_id` in `handleSignedJobCreate` allows `../` in `os.RemoveAll` | `internal/api/jobs_signed_create.go:98-101` |
| **MED-02** | Medium | Security (Replay) | 10-minute HMAC replay window with no nonce/signature deduplication | `internal/api/jobs_signed_create.go:42-54,138-151` |
| **MED-03** | Medium | Security (Rate Limit) | Rate limiter bypassed when `RateLimitPerMin < 1` | `internal/auth/limiter.go:28-37,45-48` |
| **MED-04** | Medium | Security (DoS / Quota) | `POST /probe` bypasses `UploadSem` and per-key `MaxUploadBytes` | `internal/api/probe.go:16-28` |
| **MED-05** | Medium | Security (SSRF) | `ffprobe` missing `-protocol_whitelist file` | `internal/media/ffprobe.go:42-51` |
| **MED-06** | Medium | Privacy / Data Leak | `StripMetadataAndQueue` unused; EXIF/GPS/author metadata leaks into outputs | `internal/media/args.go:21-23`, `internal/media/profiles/*.go` |
| **MED-07** | Medium | Validation Bypass | `NaN` / `Inf` float bypass in `ffprobe.parseFloat` & `media.Validate` | `internal/media/ffprobe.go:121-127`, `internal/media/validate.go:20` |
| **MED-08** | Medium | Security (Path Traversal) | `LocalStore.resolve` never errors; empty/`.`/`..` keys target `root` itself | `internal/storage/local.go:30-35,96-107` |
| **MED-09** | Medium | Concurrency / DoS | TOCTOU on queue limits & `CheckDisk`; unbounded multipart non-file parts | `internal/api/jobs_create.go:42-51`, `internal/storage/upload.go:81-165` |
| **MED-10** | Medium | Broken Feature | Silent `200 OK` 0-byte response on S3 download error; no S3 `Range` support | `internal/api/jobs_download.go:53-65` |
| **MED-11** | Medium | Concurrency / Cost | `handleDeleteJob` vs `ClaimOne` TOCTOU; `removeJobFiles` leaves S3 objects orphaned | `internal/api/jobs_delete.go:20-40,80-84` |
| **MED-12** | Medium | Reliability / Disk | Cloud download/upload ignore cancellation; `S3Store.Download` spools to `/tmp` | `internal/jobs/runner.go:82,260`, `internal/storage/s3.go:86-91` |
| **MED-13** | Medium | Reliability / Code Quality | Unawaited background tickers; `doctor` mutates DB; `idempotency_key` unused; broken `StatusMachine`; `RecoverStale` leaks inputs | `cmd/ffmpeg-api/serve.go:43,85`, `doctor.go:93`, `jobs.go:150,370`, `domain/job.go:97` |
| **LOW-01** | Low | Security / Logging | `TrustProxy` unused; `X-Request-ID` trusted unconditionally; `AccessLog` omits IP | `internal/config/config.go:22`, `middleware/requestid.go`, `accesslog.go` |
| **LOW-02** | Low | Security Config | `CALLBACK_HOST_ALLOWLIST` defaults to `localhost,127.0.0.1` | `internal/config/config.go:149` |
| **LOW-03** | Low | API Contract | `handleDeleteJob` hardcodes `"status": "processing"` on active cancel | `internal/api/jobs_delete.go:60` |
| **LOW-04** | Low | Availability | Unauthenticated `/readyz` performs disk writes & S3 `Head` per request | `internal/api/health.go:39-99` |
| **LOW-05** | Low | Validation | `handleSignedJobCreate` skips profile option validation at submission | `internal/api/jobs_signed_create.go:122-137` |
| **LOW-06** | Low | Reliability | `Runner.Run` stdout pipe deadlock if `onLine == nil`; non-Linux kills direct PID only | `internal/media/ffmpeg.go:71-89`, `process_other.go:7-20` |
| **LOW-07** | Low | Code Quality | `RequiredEncoders` omits `aac` for `h265`; `MoveOutput` omits `name` validation; `Cleanup` misses S3 old-row objects; nil `r.store` deref | `profiles/registry.go:48`, `storage/output.go:32`, `cleanup.go:88`, `runner.go:250` |
| **LOW-08** | Low | Infra Hygiene | `install.sh` leaves `ufw` unconfigured & cites Go 1.23+; `nginx.conf` `$host` redirect; `.env.example` `0.0.0.0`; `dev.sh` `air@latest`; `smoke.sh` `/tmp` file | `deploy/install.sh`, `nginx.conf`, `.env.example`, `scripts/dev.sh`, `smoke.sh` |
