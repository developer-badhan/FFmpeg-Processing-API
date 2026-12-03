// Package config loads and validates all runtime configuration from environment
// variables. There are no config files by design — production uses a systemd
// EnvironmentFile and local development sources .env.local.
package config

import (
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

	DatabasePath string
	UploadDir    string
	OutputDir    string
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
}

// Load reads configuration from the environment, applies defaults, validates
// it and creates the runtime directories. It never reads secrets such as API
// keys — those are stored only in the database as hashes.
func Load() (*Config, error) {
	c := &Config{
		AppEnv:        env("APP_ENV", "production"),
		HTTPAddr:      env("HTTP_ADDR", "127.0.0.1:8080"),
		PublicBaseURL: strings.TrimRight(env("PUBLIC_BASE_URL", "https://ffmpeg.example.com"), "/"),
		TrustProxy:    envBool("TRUST_PROXY", true),

		DatabasePath: env("DATABASE_PATH", "/var/lib/ffmpeg-api/database/ffmpeg.db"),
		UploadDir:    env("UPLOAD_DIR", "/var/lib/ffmpeg-api/uploads"),
		OutputDir:    env("OUTPUT_DIR", "/var/lib/ffmpeg-api/outputs"),
		TempDir:      env("TEMP_DIR", "/var/lib/ffmpeg-api/temp"),

		FFMPEGBinary:  env("FFMPEG_BINARY", "ffmpeg"),
		FFPROBEBinary: env("FFPROBE_BINARY", "ffprobe"),

		MaxUploadBytes:          envInt64("MAX_UPLOAD_BYTES", 2147483648),
		MaxOptionsBytes:         envInt64("MAX_OPTIONS_BYTES", 16384),
		MaxVideoDurationSeconds: envFloat("MAX_VIDEO_DURATION_SECONDS", 7200),
		MaxAudioDurationSeconds: envFloat("MAX_AUDIO_DURATION_SECONDS", 3600),
		MaxVideoWidth:           envInt("MAX_VIDEO_WIDTH", 3840),
		MaxVideoHeight:          envInt("MAX_VIDEO_HEIGHT", 2160),

		WorkerConcurrency:    envInt("WORKER_CONCURRENCY", 1),
		MaxConcurrentUploads: envInt("MAX_CONCURRENT_UPLOADS", 2),

		JobTimeoutVideoSeconds:     envInt("JOB_TIMEOUT_VIDEO_SECONDS", 3600),
		JobTimeoutAudioSeconds:     envInt("JOB_TIMEOUT_AUDIO_SECONDS", 1800),
		JobTimeoutThumbnailSeconds: envInt("JOB_TIMEOUT_THUMBNAIL_SECONDS", 300),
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
	return nil
}

// EnsureDirs creates the database, upload, output and temp directories with
// restrictive permissions and verifies they are writable.
func (c *Config) EnsureDirs() error {
	dirs := []string{
		filepath.Dir(c.DatabasePath),
		c.UploadDir,
		c.OutputDir,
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
