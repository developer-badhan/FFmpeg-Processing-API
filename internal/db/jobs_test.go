package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/domain"
)

func setupJobs(t *testing.T) (*Jobs, *auth.Store, int64) {
	t.Helper()
	database, err := Open(filepath.Join(t.TempDir(), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := Migrate(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	store := auth.NewStore(database)
	key, _, err := store.Create(context.Background(), "worker-key", 60, 1, 1<<30)
	if err != nil {
		t.Fatal(err)
	}
	return NewJobs(database), store, key.ID
}

func newJob(id string, keyID int64) *domain.Job {
	now := time.Now().UTC()
	return &domain.Job{
		ID: id, APIKeyID: keyID, Profile: "audio.convert",
		Status: domain.StatusQueued, OptionsJSON: `{}`,
		InputPath: filepath.Join(id, "input.mp3"), InputSize: 1024,
		CreatedAt: now.Format(time.RFC3339Nano),
		ExpiresAt: now.Add(24 * time.Hour).Format(time.RFC3339Nano),
	}
}

func TestClaimOneRespectsPerKeyConcurrency(t *testing.T) {
	ctx := context.Background()
	repo, _, keyID := setupJobs(t)
	for _, id := range []string{"job_1", "job_2"} {
		if err := repo.Insert(ctx, newJob(id, keyID)); err != nil {
			t.Fatal(err)
		}
	}

	first, err := repo.ClaimOne(ctx, "worker_1")
	if err != nil || first == nil {
		t.Fatalf("first claim: job=%v err=%v", first, err)
	}
	if first.Status != domain.StatusProcessing || first.Attempts != 1 || first.WorkerID != "worker_1" {
		t.Fatalf("bad claimed job: %+v", first)
	}
	second, err := repo.ClaimOne(ctx, "worker_2")
	if err != nil {
		t.Fatal(err)
	}
	if second != nil {
		t.Fatalf("second job must not be claimed while first is processing (%+v)", second)
	}

	if n, err := repo.CountForKey(ctx, keyID); err != nil || n != 2 {
		t.Fatalf("CountForKey = %d, %v; want 2", n, err)
	}
	if n, err := repo.CountGlobal(ctx); err != nil || n != 2 {
		t.Fatalf("CountGlobal = %d, %v; want 2", n, err)
	}
}

func TestMarkCompletedSetsExpiresAt(t *testing.T) {
	ctx := context.Background()
	repo, _, keyID := setupJobs(t)
	job := newJob("job_done", keyID)
	if err := repo.Insert(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ClaimOne(ctx, "worker_1"); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkCompleted(ctx, "job_done", "worker_1",
		[]domain.Output{{Key: "job_done/output.mp3", SizeBytes: 512, ContentType: "audio/mpeg", ChecksumSHA256: "abc"}}, nil, time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, "job_done")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusCompleted || got.Progress != 100 || got.OutputSize != 512 {
		t.Fatalf("bad completed job: %+v", got)
	}
	if got.ExpiresAt == job.ExpiresAt {
		t.Fatal("expires_at must be reset on terminal state")
	}
}

func TestMarkCompletedStoresLoudnessAndProbeAudio(t *testing.T) {
	ctx := context.Background()
	repo, _, keyID := setupJobs(t)
	job := newJob("job_loud", keyID)
	job.OutputRelPrefix = "song-uuid-1"
	if err := repo.Insert(ctx, job); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ClaimOne(ctx, "worker_1"); err != nil {
		t.Fatal(err)
	}
	loud := -14.25
	probe := &domain.ProbeResult{DurationSeconds: 12.5, Audio: &domain.AudioStream{Codec: "mp3", SampleRate: 44100, Channels: 2}}
	if err := repo.MarkCompleted(ctx, "job_loud", "worker_1",
		[]domain.Output{{Key: "song-uuid-1/master.m3u8"}}, probe, time.Hour, &loud); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, "job_loud")
	if err != nil {
		t.Fatal(err)
	}
	if got.LoudnessLUFS == nil || *got.LoudnessLUFS != loud {
		t.Fatalf("loudness = %v, want %v", got.LoudnessLUFS, loud)
	}
	if got.ProbeSampleRate != 44100 || got.ProbeChannels != 2 {
		t.Fatalf("probe audio = %d/%d, want 44100/2", got.ProbeSampleRate, got.ProbeChannels)
	}
	if got.OutputRelPrefix != "song-uuid-1" || got.EffectiveOutputPrefix() != "song-uuid-1" {
		t.Fatalf("output prefix = %q/%q", got.OutputRelPrefix, got.EffectiveOutputPrefix())
	}
	if ok, err := repo.ExistsOutputPrefix(ctx, "song-uuid-1"); err != nil || !ok {
		t.Fatalf("ExistsOutputPrefix = %v, %v; want true", ok, err)
	}
}

func TestRecoverStaleRequeuesEligibleJob(t *testing.T) {
	ctx := context.Background()
	repo, _, keyID := setupJobs(t)
	if err := repo.Insert(ctx, newJob("job_stale", keyID)); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ClaimOne(ctx, "worker_1"); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecoverStale(ctx, time.Now().Add(time.Hour), 2, time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, "job_stale")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != domain.StatusQueued || got.WorkerID != "" {
		t.Fatalf("stale job was not requeued: %+v", got)
	}
}
