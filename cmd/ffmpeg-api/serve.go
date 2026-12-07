package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/api"
	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/jobs"
	"github.com/developer-badhan/ffmpeg-api/internal/logging"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
	"github.com/developer-badhan/ffmpeg-api/internal/version"
)

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	noWorker := fs.Bool("no-worker", false, "start the API without an in-process worker")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("configuration: %w", err)
	}
	logger := logging.New(cfg)
	logger.Info("starting", "command", "serve", "version", version.String(),
		"addr", cfg.HTTPAddr, "env", cfg.AppEnv, "no_worker", *noWorker)

	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer database.Close()

	if cfg.AutoMigrate {
		if err := db.Migrate(context.Background(), database); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
		logger.Info("migrations_applied")
	}

	limiter := auth.NewLimiter()
	store, err := storage.NewObjectStore(cfg, logger)
	if err != nil {
		return fmt.Errorf("storage: %w", err)
	}
	app := &api.App{
		Config: cfg, Logger: logger, StartedAt: time.Now(),
		DB: database, Keys: auth.NewStore(database), Limiter: limiter,
		Storage:   storage.New(cfg),
		Store:     store,
		Jobs:      db.NewJobs(database),
		UploadSem: make(chan struct{}, cfg.MaxConcurrentUploads),
	}

	workerCtx, workerCancel := context.WithCancel(context.Background())
	defer workerCancel()
	if !*noWorker {
		app.Manager = jobs.NewManager(cfg, logger, app.Jobs, jobs.NewRegistry(), store)
		app.Manager.Start(workerCtx)
	}

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           app.NewRouter(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       300 * time.Second,
		WriteTimeout:      3600 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var bgWG sync.WaitGroup
	bgWG.Add(2)
	go func() {
		defer bgWG.Done()
		limiter.StartJanitor(ctx)
	}()
	go func() {
		defer bgWG.Done()
		storage.NewCleanup(cfg, app.Jobs, logger, store).StartTicker(ctx)
	}()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("http_listening", "addr", cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown_signal_received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	if err := srv.Shutdown(shutdownCtx); err != nil {
		cancel()
		return fmt.Errorf("graceful shutdown: %w", err)
	}
	cancel()

	// Stop claiming new jobs, then give running jobs a bounded grace period.
	stop()
	workerCancel()
	bgWG.Wait()
	if app.Manager != nil {
		graceCtx, graceCancel := context.WithTimeout(context.Background(),
			time.Duration(cfg.ShutdownGraceSeconds)*time.Second)
		if !app.Manager.Wait(graceCtx) {
			logger.Warn("shutdown_grace_expired")
		}
		graceCancel()
		if err := app.Manager.RequeueOwned(context.Background()); err != nil {
			logger.Warn("requeue_owned_failed", "error", err)
		}
	}
	logger.Info("stopped")
	return nil
}
