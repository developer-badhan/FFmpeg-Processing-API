package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/jobs"
	"github.com/developer-badhan/ffmpeg-api/internal/logging"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
	"github.com/developer-badhan/ffmpeg-api/internal/version"
)

// runWorker starts the worker pool without an HTTP server. Both processes
// share the same SQLite database and directories.
func runWorker(args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("worker takes no arguments")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := logging.New(cfg)
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer database.Close()
	if cfg.AutoMigrate {
		if err := db.Migrate(context.Background(), database); err != nil {
			return err
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := storage.NewObjectStore(cfg, logger)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	claimCtx, claimCancel := context.WithCancel(context.Background())
	defer claimCancel()
	manager := jobs.NewManager(cfg, logger, db.NewJobs(database), jobs.NewRegistry(), store)
	logger.Info("starting", "command", "worker", "version", version.String())
	manager.Start(claimCtx)

	<-ctx.Done()
	claimCancel()
	graceCtx, cancel := context.WithTimeout(context.Background(),
		time.Duration(cfg.ShutdownGraceSeconds)*time.Second)
	defer cancel()
	if !manager.Wait(graceCtx) {
		logger.Warn("shutdown_grace_expired")
	}
	if err := manager.RequeueOwned(context.Background()); err != nil {
		return err
	}
	logger.Info("worker_stopped")
	return nil
}
