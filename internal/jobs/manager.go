package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"math/big"
	"sync"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

const (
	staleThreshold     = 120 * time.Second
	staleCheckInterval = 60 * time.Second
)

// Manager owns the worker pool, stale-job recovery and the cancellation
// registry. One binary can run a manager in-process (serve) or alone (worker).
type Manager struct {
	cfg       *config.Config
	logger    *slog.Logger
	repo      *db.Jobs
	registry  *registry
	runner    *runner
	workerID  string
	wg        sync.WaitGroup
	bgWG      sync.WaitGroup
	jobCtx    context.Context
	jobCancel context.CancelFunc
}

// NewManager builds a manager with a unique worker identity.
func NewManager(cfg *config.Config, logger *slog.Logger, repo *db.Jobs, reg *registry, store storage.ObjectStore) *Manager {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return &Manager{
		cfg: cfg, logger: logger, repo: repo, registry: reg,
		runner:   &runner{cfg: cfg, logger: logger, repo: repo, registry: reg, store: store},
		workerID: "worker_" + hex.EncodeToString(b),
	}
}

// Start launches concurrency workers and the stale-recovery ticker. It
// returns immediately; callers should wait for ctx cancellation.
func (m *Manager) Start(ctx context.Context) {
	m.logger.Info("worker_pool_starting",
		"worker_id", m.workerID, "concurrency", m.cfg.WorkerConcurrency)

	m.jobCtx, m.jobCancel = context.WithCancel(context.Background())

	if err := m.recoverStale(ctx); err != nil {
		m.logger.Warn("initial_stale_recovery_failed", "error", err)
	}
	m.bgWG.Add(1)
	go func() {
		defer m.bgWG.Done()
		ticker := time.NewTicker(staleCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := m.recoverStale(ctx); err != nil {
					m.logger.Warn("stale_recovery_failed", "error", err)
				}
			}
		}
	}()

	for i := 0; i < m.cfg.WorkerConcurrency; i++ {
		go m.loop(ctx, i)
	}
}

func (m *Manager) loop(ctx context.Context, index int) {
	for {
		if ctx.Err() != nil {
			return
		}
		m.wg.Add(1)
		job, err := m.repo.ClaimOne(ctx, m.workerID, m.cfg.WorkerConcurrency)
		if err != nil {
			m.wg.Done()
			if ctx.Err() != nil {
				return
			}
			m.logger.Warn("claim_failed", "worker", index, "error", err)
			m.sleep(ctx)
			continue
		}
		if job == nil {
			m.wg.Done()
			m.sleep(ctx)
			continue
		}
		m.logger.Info("job_claimed", "job_id", job.ID, "profile", job.Profile,
			"attempt", job.Attempts)
		outcome := m.runner.run(m.jobCtx, job)
		m.wg.Done()
		m.logger.Info("job_finished", "job_id", job.ID, "outcome", outcome)
	}
}

func (m *Manager) sleep(ctx context.Context) {
	jitter, err := rand.Int(rand.Reader, big.NewInt(500))
	delay := time.Second
	if err == nil {
		delay += time.Duration(jitter.Int64()) * time.Millisecond
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

func (m *Manager) recoverStale(ctx context.Context) error {
	cutoff := time.Now().Add(-staleThreshold)
	retention := time.Duration(m.cfg.JobOutputRetentionHours) * time.Hour
	return m.repo.RecoverStale(ctx, cutoff, m.cfg.JobMaxAttempts, retention)
}

// Cancel stops an in-process job by ID. It returns false if the job is not
// owned by this process (it may be running in another worker).
func (m *Manager) Cancel(jobID string) bool {
	return m.registry.cancel(jobID)
}

// Wait blocks until all running jobs finish or ctx is canceled. If ctx expires
// first, active job contexts are canceled and Wait waits briefly for cleanup.
func (m *Manager) Wait(ctx context.Context) bool {
	m.bgWG.Wait()
	done := make(chan struct{})
	go func() {
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		if m.jobCancel != nil {
			m.jobCancel()
		}
		return true
	case <-ctx.Done():
		if m.jobCancel != nil {
			m.jobCancel()
		}
		<-done
		return false
	}
}

// RequeueOwned returns all jobs owned by this worker to the queue during a
// graceful shutdown so they resume after a restart.
func (m *Manager) RequeueOwned(ctx context.Context) error {
	return m.repo.RequeueOwned(ctx, m.workerID)
}
