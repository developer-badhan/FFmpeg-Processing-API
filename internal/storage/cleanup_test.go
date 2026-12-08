package storage

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

func TestCleanupRemovesExpiredOutputsAndOldRows(t *testing.T) {
	root := t.TempDir()
	cfg := &config.Config{
		DatabasePath:            filepath.Join(root, "db", "ffmpeg.db"),
		UploadDir:               filepath.Join(root, "uploads"),
		OutputDir:               filepath.Join(root, "outputs"),
		StreamsDir:              filepath.Join(root, "streams"),
		TempDir:                 filepath.Join(root, "temp"),
		JobOutputRetentionHours: 24,
		JobRowRetentionDays:     7,
		JobMaxAttempts:          2,
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if err := db.Migrate(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	key, _, err := auth.NewStore(database).Create(context.Background(), "cleanup", 60, 1, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	repo := db.NewJobs(database)

	past := time.Now().UTC().Add(-48 * time.Hour)
	job := &domain.Job{
		ID: "job_expired", APIKeyID: key.ID, Profile: "audio.convert",
		Status: domain.StatusCompleted, OptionsJSON: `{}`,
		InputPath: "job_expired/input.mp3", InputSize: 10,
		OutputPath: "job_expired/output.mp3", OutputName: "output.mp3",
		CreatedAt:  past.Format(time.RFC3339Nano),
		StartedAt:  past.Format(time.RFC3339Nano),
		FinishedAt: past.Format(time.RFC3339Nano),
		ExpiresAt:  past.Add(time.Hour).Format(time.RFC3339Nano),
	}
	if err := repo.Insert(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	// Insert initialises status=queued, so force the terminal state directly.
	if _, err := database.Exec(`UPDATE jobs SET status='completed', output_path=?,
		output_name=?, output_size=10, finished_at=?, expires_at=? WHERE id=?`,
		job.OutputPath, job.OutputName, job.FinishedAt, job.ExpiresAt, job.ID); err != nil {
		t.Fatal(err)
	}

	outputDir := filepath.Join(cfg.OutputDir, job.ID)
	if err := os.MkdirAll(outputDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outputDir, "output.mp3"), []byte("audio bytes"), 0o600); err != nil {
		t.Fatal(err)
	}

	summary := NewCleanup(cfg, repo, slog.Default(), NewLocalStore(cfg.UploadDir, cfg.OutputDir)).Run(context.Background())
	if summary.FilesDeleted == 0 || summary.BytesReclaimed <= 0 {
		t.Fatalf("expired output was not removed: %+v", summary)
	}
	if _, err := os.Stat(outputDir); !os.IsNotExist(err) {
		t.Fatalf("output directory still exists: %v", err)
	}
	got, err := repo.Get(context.Background(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.OutputPath != "" {
		t.Fatalf("output fields were not cleared: %+v", got)
	}
}
