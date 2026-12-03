package storage

import (
	"github.com/developer-badhan/ffmpeg-api/internal/config"
)

// Storage owns the configured filesystem roots and the disk guard.
type Storage struct {
	Config *config.Config
}

// New constructs a Storage from application configuration.
func New(cfg *config.Config) *Storage { return &Storage{Config: cfg} }

// CheckDisk refuses an upload when accepting maxBytes would leave less than
// MIN_FREE_DISK_MB free on the upload filesystem.
func (s *Storage) CheckDisk(maxBytes int64) *UploadError {
	if s.Config.MinFreeDiskMB <= 0 {
		return nil
	}
	free, err := FreeBytes(s.Config.UploadDir)
	if err != nil {
		return InsufficientStorage()
	}
	reserved := uint64(s.Config.MinFreeDiskMB) << 20
	need := uint64(max(0, maxBytes))
	if free < reserved+need {
		return InsufficientStorage()
	}
	return nil
}

func max(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
