package main

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/logging"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

func runCleanup(args []string) error {
	fs := flag.NewFlagSet("cleanup", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "list work without deleting anything")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer database.Close()

	repo := db.NewJobs(database)
	if *dryRun {
		now := time.Now().UTC()
		expired, err := repo.ListExpired(context.Background(), now)
		if err != nil {
			return err
		}
		old, err := repo.ListForCleanup(context.Background(),
			now.Add(-time.Duration(cfg.JobRowRetentionDays)*24*time.Hour))
		if err != nil {
			return err
		}
		fmt.Printf("dry-run: %d expired job(s), %d row(s) past retention\n", len(expired), len(old))
		for _, job := range expired {
			fmt.Printf("  expired  %s (%s)\n", job.ID, job.Status)
		}
		for _, job := range old {
			fmt.Printf("  old row  %s (%s)\n", job.ID, job.Status)
		}
		return nil
	}

	logger := logging.New(cfg)
	store, err := storage.NewObjectStore(cfg, logger)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	summary := storage.NewCleanup(cfg, repo, logger, store).Run(context.Background())
	fmt.Printf("cleanup: %d rows deleted, %d files deleted, %d bytes reclaimed, %d errors\n",
		summary.RowsDeleted, summary.FilesDeleted, summary.BytesReclaimed, summary.Errors)
	return nil
}
