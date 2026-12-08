// Package config loads and validates all runtime configuration from environment
// variables. There are no config files by design — production uses a systemd
// EnvironmentFile and local development sources .env.local.
package config

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds every tunable knob of the service. All paths and limits are
// validated at startup; see Validate.
type Config struct {
	AppEnv        string
	HTTPAddr      string
	PublicBaseURL string
	TrustProxy    bool

	StorageRoot  string
	DatabasePath string
	UploadDir    string
	OutputDir    string
	StreamsDir   string
	TempDir      string

	FFMPEGBinary  string
	FFPROBEBinary string

	MaxUploadBytes          int64
	MaxOptionsBytes         int64
	MaxVideoDurationSeconds float64
	MaxAudioDurationSeconds float64
	MaxVideoWidth           int
	MaxVideoHeight          int

	WorkerConcurrency    int
	MaxConcurrentUploads int

	JobTimeoutVideoSeconds     int
	JobTimeoutAudioSeconds     int
	JobTimeoutThumbnailSeconds int
	JobTimeoutHLSSeconds       int
	HLSSegmentSeconds          int
	JobMaxAttempts             int

	JobOutputRetentionHours int
	JobRowRetentionDays     int

	MaxQueuedPerKey        int
	MaxQueuedGlobal        int
	MinFreeDiskMB          int64
	DefaultRateLimitPerMin int

	LogLevel    string
	LogFormat   string
	AutoMigrate bool

	ShutdownGraceSeconds   int
	CleanupIntervalMinutes int

	// R2 / S3 compatible storage configuration (single bucket with folder prefixes)
	R2Endpoint        string
	R2AccessKeyID     string
	R2SecretAccessKey string
	R2Bucket          string // single bucket holding all objects
	InputPrefix       string // folder prefix for input objects (e.g. "input")
	OutputPrefix      string // folder prefix for output objects (e.g. "output")
	R2Region          string // S3 region; R2 expects "auto"
	R2PathStyle       bool   // path-style addressing (MinIO needs true; R2/S3 default false)

	// Signing secrets
	JobSigningSecret      string
	CallbackSigningSecret string

	// Worker / pipeline
	MaxInputBytes         int64
	TempRoot              string
	CallbackHostAllowlist string // comma-separated list of allowed callback hosts
	QueueSize             int
}

// Load reads configuration from the environment, applies defaults, validates
// it and creates the runtime directories. It never reads secrets such as API
// keys — those are stored only in the database as hashes.
func Load() (*Config, error) {
	loadEnvFile()
	// Storage layout (Musix-aligned): STORAGE_ROOT derives every runtime path,
	// but any explicit legacy env var (DATABASE_PATH, UPLOAD_DIR, OUTPUT_DIR,
	// STREAMS_DIR, TEMP_DIR) overrides the derived value for that path. This
	// keeps existing deployments on the old var/ layout working unchanged.
	storageRoot := env("STORAGE_ROOT", "/var/lib/ffmpeg-api/storage")
	tempDir := env("TEMP_DIR", filepath.Join(storageRoot, "app", "temp"))
	c := &Config{
		AppEnv:        env("APP_ENV", "production"),
		HTTPAddr:      env("HTTP_ADDR", "127.0.0.1:8080"),
		PublicBaseURL: strings.TrimRight(env("PUBLIC_BASE_URL", "https://ffmpeg.example.com"), "/"),
		TrustProxy:    envBool("TRUST_PROXY", true),

		StorageRoot:  storageRoot,
		DatabasePath: env("DATABASE_PATH", filepath.Join(storageRoot, "database", "ffmpeg.db")),
		UploadDir:    env("UPLOAD_DIR", filepath.Join(storageRoot, "app", "private", "originals")),
		OutputDir:    env("OUTPUT_DIR", filepath.Join(storageRoot, "app", "private", "outputs")),
		StreamsDir:   env("STREAMS_DIR", filepath.Join(storageRoot, "app", "private", "streams")),
		TempDir:      tempDir,

		FFMPEGBinary:  env("FFMPEG_BINARY", "ffmpeg"),
		FFPROBEBinary: env("FFPROBE_BINARY", "ffprobe"),

		MaxUploadBytes:          envInt64("MAX_UPLOAD_BYTES", 2147483648),
		MaxOptionsBytes:         envInt64("MAX_OPTIONS_BYTES", 16384),
		MaxVideoDurationSeconds: envFloat("MAX_VIDEO_DURATION_SECONDS", 7200),
		MaxAudioDurationSeconds: envFloat("MAX_AUDIO_DURATION_SECONDS", 3600),
		MaxVideoWidth:           envInt("MAX_VIDEO_WIDTH", 3840),
		MaxVideoHeight:          envInt("MAX_VIDEO_HEIGHT", 2160),

		WorkerConcurrency:    envInt("WORKER_CONCURRENCY", 2),
		MaxConcurrentUploads: envInt("MAX_CONCURRENT_UPLOADS", 2),

		JobTimeoutVideoSeconds:     envInt("JOB_TIMEOUT_VIDEO_SECONDS", 3600),
		JobTimeoutAudioSeconds:     envInt("JOB_TIMEOUT_AUDIO_SECONDS", 1800),
		JobTimeoutThumbnailSeconds: envInt("JOB_TIMEOUT_THUMBNAIL_SECONDS", 300),
		JobTimeoutHLSSeconds:       envInt("JOB_TIMEOUT_HLS_SECONDS", 0),
		HLSSegmentSeconds:          envInt("HLS_SEGMENT_SECONDS", 6),
		JobMaxAttempts:             envInt("JOB_MAX_ATTEMPTS", 2),

		JobOutputRetentionHours: envInt("JOB_OUTPUT_RETENTION_HOURS", 24),
		JobRowRetentionDays:     envInt("JOB_ROW_RETENTION_DAYS", 7),

		MaxQueuedPerKey:        envInt("MAX_QUEUED_PER_KEY", 5),
		MaxQueuedGlobal:        envInt("MAX_QUEUED_GLOBAL", 100),
		MinFreeDiskMB:          envInt64("MIN_FREE_DISK_MB", 2048),
		DefaultRateLimitPerMin: envInt("DEFAULT_RATE_LIMIT_PER_MIN", 60),

		LogLevel:    env("LOG_LEVEL", "info"),
		LogFormat:   env("LOG_FORMAT", "json"),
		AutoMigrate: envBool("AUTO_MIGRATE", true),

		ShutdownGraceSeconds:   envInt("SHUTDOWN_GRACE_SECONDS", 30),
		CleanupIntervalMinutes: envInt("CLEANUP_INTERVAL_MINUTES", 10),

		// R2 / S3 compatible storage configuration (single bucket with folder prefixes)
		R2Endpoint:        env("R2_ENDPOINT", ""),
		R2AccessKeyID:     env("R2_ACCESS_KEY_ID", ""),
		R2SecretAccessKey: env("R2_SECRET_ACCESS_KEY", ""),
		R2Bucket:          env("R2_BUCKET", ""),
		InputPrefix:       env("INPUT_PREFIX", "input"),
		OutputPrefix:      env("OUTPUT_PREFIX", "output"),
		R2Region:          env("R2_REGION", "auto"),
		R2PathStyle:       envBool("R2_PATH_STYLE", false),

		// Signing secrets
		JobSigningSecret:      env("JOB_SIGNING_SECRET", ""),
		CallbackSigningSecret: env("CALLBACK_SIGNING_SECRET", ""),

		// Worker / pipeline
		MaxInputBytes:         envInt64("MAX_INPUT_BYTES", 1073741824), // 1 GiB
		TempRoot:              env("TEMP_ROOT", tempDir),
		CallbackHostAllowlist: env("CALLBACK_HOST_ALLOWLIST", "localhost,127.0.0.1"),
		QueueSize:             envInt("QUEUE_SIZE", 100),
	}

	if err := c.Validate(); err != nil {
		return nil, err
	}
	if err := c.EnsureDirs(); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate fails fast on invalid configuration. Binary availability is checked
// separately by doctor and by serve so that developer tooling can still run
// without FFmpeg installed.
func (c *Config) Validate() error {
	if c.HTTPAddr == "" {
		return fmt.Errorf("HTTP_ADDR must not be empty")
	}
	if c.AppEnv == "production" && c.PublicBaseURL == "" {
		return fmt.Errorf("PUBLIC_BASE_URL is required in production")
	}
	if c.WorkerConcurrency < 1 {
		return fmt.Errorf("WORKER_CONCURRENCY must be >= 1")
	}
	if c.MaxUploadBytes < 1<<20 {
		return fmt.Errorf("MAX_UPLOAD_BYTES must be at least 1 MiB")
	}
	if c.MaxOptionsBytes < 1 {
		return fmt.Errorf("MAX_OPTIONS_BYTES must be positive")
	}
	if c.MaxVideoWidth < 1 || c.MaxVideoHeight < 1 {
		return fmt.Errorf("MAX_VIDEO_WIDTH and MAX_VIDEO_HEIGHT must be positive")
	}
	if c.JobMaxAttempts < 1 {
		return fmt.Errorf("JOB_MAX_ATTEMPTS must be >= 1")
	}
	if c.JobTimeoutHLSSeconds < 0 {
		return fmt.Errorf("JOB_TIMEOUT_HLS_SECONDS must be >= 0")
	}
	if c.HLSSegmentSeconds < 2 || c.HLSSegmentSeconds > 10 {
		return fmt.Errorf("HLS_SEGMENT_SECONDS must be between 2 and 10")
	}
	if c.StreamsDir == "" {
		return fmt.Errorf("STREAMS_DIR must not be empty")
	}
	if c.ShutdownGraceSeconds < 1 {
		return fmt.Errorf("SHUTDOWN_GRACE_SECONDS must be >= 1")
	}
	switch strings.ToLower(c.LogLevel) {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("LOG_LEVEL must be debug, info, warn or error")
	}
	switch strings.ToLower(c.LogFormat) {
	case "json", "text":
	default:
		return fmt.Errorf("LOG_FORMAT must be json or text")
	}
	// Require R2 configuration when the bucket is set (async pipeline mode)
	if c.R2Bucket != "" && c.R2Endpoint == "" {
		return fmt.Errorf("R2_ENDPOINT is required when R2_BUCKET is set")
	}
	if c.R2Bucket != "" && c.R2AccessKeyID == "" {
		return fmt.Errorf("R2_ACCESS_KEY_ID is required when R2_BUCKET is set")
	}
	if c.R2Bucket != "" && c.R2SecretAccessKey == "" {
		return fmt.Errorf("R2_SECRET_ACCESS_KEY is required when R2_BUCKET is set")
	}
	if c.R2Bucket != "" && c.InputPrefix == "" {
		return fmt.Errorf("INPUT_PREFIX is required when R2_BUCKET is set")
	}
	if c.R2Bucket != "" && c.OutputPrefix == "" {
		return fmt.Errorf("OUTPUT_PREFIX is required when R2_BUCKET is set")
	}
	// Require signing secrets when the bucket is set
	if c.R2Bucket != "" && c.JobSigningSecret == "" {
		return fmt.Errorf("JOB_SIGNING_SECRET is required when R2_BUCKET is set")
	}
	if c.R2Bucket != "" && c.CallbackSigningSecret == "" {
		return fmt.Errorf("CALLBACK_SIGNING_SECRET is required when R2_BUCKET is set")
	}
	if c.MaxInputBytes < 1 {
		return fmt.Errorf("MAX_INPUT_BYTES must be positive")
	}
	if c.TempRoot == "" {
		return fmt.Errorf("TEMP_ROOT must not be empty")
	}
	if c.QueueSize < 1 {
		return fmt.Errorf("QUEUE_SIZE must be >= 1")
	}
	return nil
}

// EnsureDirs creates the database, upload, output and temp directories with
// restrictive permissions and verifies they are writable.
func (c *Config) EnsureDirs() error {
	dirs := []string{
		filepath.Dir(c.DatabasePath),
		c.UploadDir,
		c.OutputDir,
		c.StreamsDir,
		c.TempDir,
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create directory %s: %w", dir, err)
		}
		f, err := os.CreateTemp(dir, ".write-test-*")
		if err != nil {
			return fmt.Errorf("directory %s is not writable: %w", dir, err)
		}
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
	}
	return nil
}

// Timeout is a convenience helper returning a profile timeout duration.
func (c *Config) Timeout(kind string) time.Duration {
	var seconds int
	switch kind {
	case "video":
		seconds = c.JobTimeoutVideoSeconds
	case "audio":
		seconds = c.JobTimeoutAudioSeconds
	case "thumbnail":
		seconds = c.JobTimeoutThumbnailSeconds
	case "hls":
		// 0 means "fall back to the audio timeout".
		seconds = c.JobTimeoutHLSSeconds
		if seconds <= 0 {
			seconds = c.JobTimeoutAudioSeconds
		}
	default:
		seconds = c.JobTimeoutVideoSeconds
	}
	return time.Duration(seconds) * time.Second
}

// IsDev reports whether development-only behaviour (verbose errors) is enabled.
func (c *Config) IsDev() bool { return strings.EqualFold(c.AppEnv, "development") }

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func envInt64(key string, def int64) int64 {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func envFloat(key string, def float64) float64 {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return def
	}
	return n
}

func envBool(key string, def bool) bool {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return def
	}
	return b
}

// loadEnvFile populates unset (or empty) environment variables from the
// appropriate dotenv file. Production (APP_ENV=production) loads ".env"; local
// development loads ".env.local". Existing environment variables always win, so
// systemd EnvironmentFile and CI settings are never overridden.
func loadEnvFile() {
	if strings.EqualFold(os.Getenv("APP_ENV"), "production") {
		loadDotEnvFile(findDotEnv(".env"))
		return
	}
	loadDotEnvFile(findDotEnv(".env.local"))
}

// loadDotEnvFile reads key=value pairs from path into the process environment
// without overriding variables that are already set to a non-empty value.
func loadDotEnvFile(path string) {
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(strings.TrimSuffix(scanner.Text(), "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		if k == "" {
			continue
		}
		if existing, exists := os.LookupEnv(k); exists && existing != "" {
			continue
		}
		v = parseDotEnvValue(v)
		_ = os.Setenv(k, v)
	}
}

// findDotEnv walks up from the working directory looking for the named dotenv
// file and returns its path, or "" when not found.
func findDotEnv(name string) string {
	dir, err := os.Getwd()
	if err != nil {
		return name
	}
	for {
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func parseDotEnvValue(raw string) string {
	v := strings.TrimSpace(raw)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') {
		q := v[0]
		if end := strings.IndexByte(v[1:], q); end >= 0 {
			return v[1 : 1+end]
		}
	}
	if idx := strings.Index(v, " #"); idx >= 0 {
		v = v[:idx]
	} else if idx := strings.Index(v, "\t#"); idx >= 0 {
		v = v[:idx]
	}
	return strings.TrimSpace(v)
}
