package storage

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func TestLocalStoreRoundTrip(t *testing.T) {
	inputRoot := t.TempDir()
	outputRoot := t.TempDir()
	store := NewLocalStore(inputRoot, outputRoot)
	ctx := context.Background()

	payload := []byte("processed-media-bytes")
	if err := store.Upload(ctx, "job_1/output.mp4", bytes.NewReader(payload), int64(len(payload)), "video/mp4"); err != nil {
		t.Fatalf("upload: %v", err)
	}

	if _, err := os.Stat(filepath.Join(outputRoot, "job_1", "output.mp4")); err != nil {
		t.Fatalf("output file missing: %v", err)
	}

	meta, err := store.Head(ctx, "job_1/output.mp4")
	if err != nil {
		t.Fatalf("head: %v", err)
	}
	if meta.Size != int64(len(payload)) {
		t.Fatalf("head size = %d, want %d", meta.Size, len(payload))
	}

	var buf bytes.Buffer
	n, err := store.Download(ctx, "job_1/output.mp4", &buf)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if n != int64(len(payload)) || !bytes.Equal(buf.Bytes(), payload) {
		t.Fatalf("download mismatch: n=%d bytes=%q", n, buf.Bytes())
	}

	if err := store.Delete(ctx, "job_1/output.mp4"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := store.Head(ctx, "job_1/output.mp4"); err == nil {
		t.Fatalf("expected head to fail after delete")
	}
}

func TestLocalStoreDownloadFromInputRoot(t *testing.T) {
	inputRoot := t.TempDir()
	outputRoot := t.TempDir()
	store := NewLocalStore(inputRoot, outputRoot)
	ctx := context.Background()

	key := "job_2/input.mp4"
	if err := os.MkdirAll(filepath.Join(inputRoot, "job_2"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inputRoot, "job_2", "input.mp4"), []byte("input"), 0o600); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if _, err := store.Download(ctx, key, &buf); err != nil {
		t.Fatalf("download input: %v", err)
	}
	if buf.String() != "input" {
		t.Fatalf("got %q", buf.String())
	}
}

func TestNewObjectStoreSelectsBackend(t *testing.T) {
	logger := discardLogger()

	local, err := NewObjectStore(&config.Config{UploadDir: t.TempDir(), OutputDir: t.TempDir()}, logger)
	if err != nil {
		t.Fatalf("local factory: %v", err)
	}
	if local.String() != "local" {
		t.Fatalf("backend = %q, want local", local.String())
	}

	// Constructing the S3 adapter performs no network I/O; it only builds a client.
	s3cfg := &config.Config{
		UploadDir:         t.TempDir(),
		OutputDir:         t.TempDir(),
		R2Bucket:          "my-bucket",
		R2Endpoint:        "https://example.r2.cloudflarestorage.com",
		R2AccessKeyID:     "key",
		R2SecretAccessKey: "secret",
		R2Region:          "auto",
	}
	cloud, err := NewObjectStore(s3cfg, logger)
	if err != nil {
		t.Fatalf("s3 factory: %v", err)
	}
	if cloud.String() != "s3" {
		t.Fatalf("backend = %q, want s3", cloud.String())
	}
}
