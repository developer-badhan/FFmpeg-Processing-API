package storage

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

// Cleanup enforces output and row retention and sweeps orphan directories.
type Cleanup struct {
	cfg    *config.Config
	repo   *db.Jobs
	logger *slog.Logger
	store  ObjectStore
}

// Summary reports the effect of one cleanup pass.
type Summary struct {
	RowsDeleted    int   `json:"rows_deleted"`
	FilesDeleted   int   `json:"files_deleted"`
	BytesReclaimed int64 `json:"bytes_reclaimed"`
	Errors         int   `json:"errors"`
}

// NewCleanup constructs a cleanup runner.
func NewCleanup(cfg *config.Config, repo *db.Jobs, logger *slog.Logger, store ObjectStore) *Cleanup {
	return &Cleanup{cfg: cfg, repo: repo, logger: logger, store: store}
}

// Run performs one full cleanup pass.
func (c *Cleanup) Run(ctx context.Context) Summary {
	var s Summary
	now := time.Now().UTC()
	retention := time.Duration(c.cfg.JobOutputRetentionHours) * time.Hour

	expired, err := c.repo.ListExpired(ctx, now)
	if err != nil {
		s.Errors++
		c.logger.Warn("cleanup_list_expired_failed", "error", err)
	}
	for _, job := range expired {
		if job.Status == domain.StatusQueued {
			if err := c.repo.CancelQueuedSystem(ctx, job.ID, retention); err != nil {
				s.Errors++
				c.logger.Warn("cleanup_cancel_queue_failed", "job_id", job.ID, "error", err)
			}
			continue
		}
		if c.store != nil && c.store.String() == "s3" {
			for _, out := range job.Outputs {
				if out.Key == "" {
					continue
				}
				if err := c.store.Delete(ctx, out.Key); err != nil {
					s.Errors++
					c.logger.Warn("cleanup_delete_object_failed", "job_id", job.ID, "key", out.Key, "error", err)
				} else {
					s.FilesDeleted++
					s.BytesReclaimed += out.SizeBytes
				}
			}
		} else {
			n, bytes := removeJobDir(c.cfg.OutputDir, job.ID)
			s.FilesDeleted += n
			s.BytesReclaimed += bytes
			if job.Profile == "audio.hls" {
				n, bytes := removeJobDir(c.cfg.StreamsDir, job.EffectiveOutputPrefix())
				s.FilesDeleted += n
				s.BytesReclaimed += bytes
			}
		}
		if err := c.repo.MarkFilesDeleted(ctx, job.ID); err != nil {
			s.Errors++
			c.logger.Warn("cleanup_mark_deleted_failed", "job_id", job.ID, "error", err)
		}
	}

	cutoff := now.Add(-time.Duration(c.cfg.JobRowRetentionDays) * 24 * time.Hour)
	oldRows, err := c.repo.ListForCleanup(ctx, cutoff)
	if err != nil {
		s.Errors++
		c.logger.Warn("cleanup_list_rows_failed", "error", err)
	}
	for _, job := range oldRows {
		for _, root := range []string{c.cfg.UploadDir, c.cfg.OutputDir, c.cfg.TempDir} {
			n, bytes := removeJobDir(root, job.ID)
			s.FilesDeleted += n
			s.BytesReclaimed += bytes
		}
		if job.Profile == "audio.hls" {
			n, bytes := removeJobDir(c.cfg.StreamsDir, job.EffectiveOutputPrefix())
			s.FilesDeleted += n
			s.BytesReclaimed += bytes
		}
		if err := c.repo.Delete(ctx, job.ID); err != nil {
			s.Errors++
			c.logger.Warn("cleanup_delete_row_failed", "job_id", job.ID, "error", err)
			continue
		}
		s.RowsDeleted++
	}

	c.sweepOrphans(ctx, &s)

	if err := c.repo.RecoverStale(ctx, now.Add(-120*time.Second),
		c.cfg.JobMaxAttempts, retention); err != nil {
		s.Errors++
		c.logger.Warn("cleanup_stale_recovery_failed", "error", err)
	}

	c.logger.Info("cleanup_summary",
		"rows_deleted", s.RowsDeleted,
		"files_deleted", s.FilesDeleted,
		"bytes_reclaimed", s.BytesReclaimed,
		"errors", s.Errors)
	return s
}

func (c *Cleanup) sweepOrphans(ctx context.Context, s *Summary) {
	roots := []struct {
		path     string
		maxAge   time.Duration
		byPrefix bool // streams dirs are named by output prefix, not job ID
	}{
		{c.cfg.UploadDir, time.Hour, false},
		{c.cfg.OutputDir, time.Hour, false},
		{c.cfg.StreamsDir, time.Hour, true},
		{c.cfg.TempDir, 6 * time.Hour, false},
	}
	for _, root := range roots {
		entries, err := os.ReadDir(root.path)
		if err != nil {
			s.Errors++
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			id := entry.Name()
			info, err := entry.Info()
			if err != nil || time.Since(info.ModTime()) < root.maxAge {
				continue
			}
			if root.byPrefix {
				exists, err := c.repo.ExistsOutputPrefix(ctx, id)
				if err != nil || exists {
					continue // referenced by a job row, or a transient DB error
				}
			} else {
				_, err = c.repo.Get(ctx, id)
				if err == nil || !errors.Is(err, sql.ErrNoRows) {
					continue // still has a job row, or a transient DB error
				}
			}
			n, bytes := removeJobDir(root.path, id)
			s.FilesDeleted += n
			s.BytesReclaimed += bytes
		}
	}
}

func removeJobDir(root, id string) (int, int64) {
	dir := filepath.Join(root, id)
	if _, err := os.Stat(dir); err != nil {
		return 0, 0
	}
	var files, bytes int64
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if st, e := d.Info(); e == nil {
				files++
				bytes += st.Size()
			}
		}
		return nil
	})
	if err := os.RemoveAll(dir); err != nil {
		return 0, 0
	}
	return int(files), bytes
}

// StartTicker runs cleanup periodically until ctx is canceled.
func (c *Cleanup) StartTicker(ctx context.Context) {
	interval := time.Duration(c.cfg.CleanupIntervalMinutes) * time.Minute
	if interval <= 0 {
		interval = 10 * time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.Run(ctx)
		}
	}
}
