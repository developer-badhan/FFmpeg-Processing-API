package storage

import (
	"context"
	"fmt"
	"io"
	"log/slog"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
)

// ObjectMeta describes a stored object returned by Head.
type ObjectMeta struct {
	Key         string
	Size        int64
	ContentType string
	ETag        string
}

// ObjectStore is the storage adapter that decouples the processing pipeline from
// any concrete backend. Two implementations ship today:
//
//   - LocalStore: the local filesystem (default, zero dependencies).
//   - S3Store:    any S3-compatible service (Cloudflare R2, AWS S3, MinIO, ...).
//
// Adding a new backend (for example Azure Blob) means implementing this
// interface and registering it in NewObjectStore — no other package changes.
type ObjectStore interface {
	// Download streams the object stored at key into w and returns the number of
	// bytes written. Implementations must not buffer the whole object in memory.
	Download(ctx context.Context, key string, w io.Writer) (int64, error)

	// Upload writes r to key. size is the exact byte length when known (pass -1
	// if unknown). contentType may be empty.
	Upload(ctx context.Context, key string, r io.Reader, size int64, contentType string) error

	// Delete removes the object at key. Deleting a missing object is not an error.
	Delete(ctx context.Context, key string) error

	// Head returns metadata for key without transferring the body.
	Head(ctx context.Context, key string) (ObjectMeta, error)

	// String returns a short backend identifier for logs (e.g. "local", "s3").
	String() string
}

// NewObjectStore selects the storage adapter from configuration. When
// R2_BUCKET is set the S3-compatible adapter is used (works with Cloudflare R2,
// AWS S3 and any S3-compatible endpoint); otherwise the local filesystem adapter
// is used. The returned store is safe for concurrent use.
func NewObjectStore(cfg *config.Config, logger *slog.Logger) (ObjectStore, error) {
	if cfg.R2Bucket != "" {
		store, err := NewS3Store(cfg, logger)
		if err != nil {
			return nil, fmt.Errorf("s3 store: %w", err)
		}
		logger.Info("storage_backend_selected",
			"backend", store.String(), "bucket", cfg.R2Bucket,
			"input_prefix", cfg.InputPrefix, "output_prefix", cfg.OutputPrefix)
		return store, nil
	}
	store := NewLocalStore(cfg.UploadDir, cfg.OutputDir)
	logger.Info("storage_backend_selected",
		"backend", store.String(), "input_root", cfg.UploadDir, "output_root", cfg.OutputDir)
	return store, nil
}
