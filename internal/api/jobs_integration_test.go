package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/jobs"
	"github.com/developer-badhan/ffmpeg-api/internal/logging"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

func integrationApp(t *testing.T) (*httptest.Server, string, string) {
	t.Helper()
	root := t.TempDir()
	cfg := &config.Config{
		AppEnv: "development", HTTPAddr: "127.0.0.1:0",
		PublicBaseURL: "http://127.0.0.1",
		DatabasePath:  filepath.Join(root, "db", "ffmpeg.db"),
		UploadDir:     filepath.Join(root, "uploads"),
		OutputDir:     filepath.Join(root, "outputs"),
		StreamsDir:    filepath.Join(root, "streams"),
		TempDir:       filepath.Join(root, "temp"),
		FFMPEGBinary:  "ffmpeg", FFPROBEBinary: "ffprobe",
		MaxUploadBytes: 1 << 28, MaxOptionsBytes: 16384,
		MaxVideoDurationSeconds: 7200, MaxAudioDurationSeconds: 3600,
		MaxVideoWidth: 3840, MaxVideoHeight: 2160,
		WorkerConcurrency: 1, MaxConcurrentUploads: 2,
		MaxQueuedPerKey: 5, MaxQueuedGlobal: 100,
		MinFreeDiskMB: 0, DefaultRateLimitPerMin: 600,
		JobTimeoutVideoSeconds: 60, JobTimeoutAudioSeconds: 60,
		JobTimeoutThumbnailSeconds: 60, JobMaxAttempts: 2,
		JobOutputRetentionHours: 24, JobRowRetentionDays: 7,
		LogLevel: "error", LogFormat: "text", AutoMigrate: true,
		ShutdownGraceSeconds: 5, CleanupIntervalMinutes: 10,
		JobSigningSecret:      "test-job-signing-secret",
		CallbackSigningSecret: "test-callback-signing-secret",
		MaxInputBytes:         1 << 28,
		CallbackHostAllowlist: "localhost,127.0.0.1",
		InputPrefix:           "input",
		OutputPrefix:          "output",
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(context.Background(), database); err != nil {
		t.Fatal(err)
	}
	keyStore := auth.NewStore(database)
	_, fullKey, err := keyStore.Create(context.Background(), "integration", 600, 1, 1<<28)
	if err != nil {
		t.Fatal(err)
	}
	_, otherKey, err := keyStore.Create(context.Background(), "other", 600, 1, 1<<28)
	if err != nil {
		t.Fatal(err)
	}

	logger := logging.New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	store := storage.NewLocalStore(cfg.UploadDir, cfg.OutputDir)
	manager := jobs.NewManager(cfg, logger, db.NewJobs(database), jobs.NewRegistry(), store)
	manager.Start(ctx)

	app := &App{
		Config: cfg, Logger: logger, StartedAt: time.Now(),
		DB: database, Keys: keyStore, Limiter: auth.NewLimiter(),
		Storage: storage.New(cfg), Store: store, Jobs: db.NewJobs(database),
		Manager: manager, UploadSem: make(chan struct{}, cfg.MaxConcurrentUploads),
	}
	srv := httptest.NewServer(app.NewRouter())
	t.Cleanup(func() {
		srv.Close()
		cancel()
		_ = database.Close()
	})
	return srv, fullKey, otherKey
}

func makeFixture(t *testing.T) string {
	t.Helper()
	for _, b := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skipf("%s not installed", b)
		}
	}
	path := filepath.Join(t.TempDir(), "song.flac")
	cmd := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=44100",
		"-t", "2", "-c:a", "flac", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate fixture: %v: %s", err, out)
	}
	return path
}

func submitRaw(t *testing.T, srv *httptest.Server, key, profile, options, fixture string) (int, []byte) {
	t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	f, err := os.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	part, err := w.CreateFormFile("file", filepath.Base(fixture))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(part, f); err != nil {
		t.Fatal(err)
	}
	_ = w.WriteField("profile", profile)
	_ = w.WriteField("options", options)
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/jobs", &body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func submitJob(t *testing.T, srv *httptest.Server, key, profile, options, fixture string) string {
	t.Helper()
	status, data := submitRaw(t, srv, key, profile, options, fixture)
	if status != http.StatusAccepted {
		t.Fatalf("submit: want 202, got %d: %s", status, data)
	}
	var envelope struct {
		Data struct {
			JobID string `json:"job_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	return envelope.Data.JobID
}

func getStatus(t *testing.T, srv *httptest.Server, key, jobID string) map[string]any {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/jobs/"+jobID, nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(resp.Body)
		t.Fatalf("status: got %d: %s", resp.StatusCode, data)
	}
	var env struct {
		Data map[string]any `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		t.Fatal(err)
	}
	return env.Data
}

func waitTerminal(t *testing.T, srv *httptest.Server, key, jobID string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		data := getStatus(t, srv, key, jobID)
		switch data["status"] {
		case "completed", "failed", "canceled":
			return data
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatal("job did not reach a terminal state")
	return nil
}

func TestJobLifecycleAudioConvert(t *testing.T) {
	srv, key, _ := integrationApp(t)
	fixture := makeFixture(t)
	jobID := submitJob(t, srv, key, "audio.convert", `{"format":"mp3","bitrate":"128k"}`, fixture)
	data := waitTerminal(t, srv, key, jobID)
	if data["status"] != "completed" {
		t.Fatalf("job did not complete: %+v", data)
	}
	out, ok := data["output"].(map[string]any)
	if !ok || out["filename"] != "output.mp3" {
		t.Fatalf("unexpected output metadata: %+v", data["output"])
	}
	if out["size_bytes"].(float64) <= 0 || out["sha256"] == "" {
		t.Fatalf("bad output metadata: %+v", out)
	}
}

func TestDownloadSupportsRangeAndETag(t *testing.T) {
	srv, key, _ := integrationApp(t)
	fixture := makeFixture(t)
	jobID := submitJob(t, srv, key, "audio.convert", `{"format":"mp3"}`, fixture)
	status := waitTerminal(t, srv, key, jobID)
	if status["status"] != "completed" {
		t.Fatalf("job did not complete: %+v", status)
	}

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/jobs/"+jobID+"/download", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Range", "bytes=0-15")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		t.Fatalf("want 206, got %d", resp.StatusCode)
	}
	if resp.Header.Get("Content-Range") == "" || resp.Header.Get("ETag") == "" {
		t.Fatalf("missing range headers: %v", resp.Header)
	}
	body, _ := io.ReadAll(resp.Body)
	if len(body) != 16 {
		t.Fatalf("want 16 bytes, got %d", len(body))
	}
	if resp.Header.Get("Content-Disposition") == "" || resp.Header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("bad download headers: %v", resp.Header)
	}
}

func TestDownloadBeforeCompletionIsConflict(t *testing.T) {
	srv, key, _ := integrationApp(t)
	fixture := makeFixture(t)
	jobID := submitJob(t, srv, key, "audio.convert", `{"format":"mp3"}`, fixture)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/jobs/"+jobID+"/download", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict && resp.StatusCode != http.StatusOK {
		// The tiny audio job can finish before the request arrives; 200 then
		// means the job completed and the file is downloadable.
		t.Fatalf("want 409 (or 200 if already done), got %d", resp.StatusCode)
	}
}

func TestInvalidOptionsRejectedAtSubmission(t *testing.T) {
	srv, key, _ := integrationApp(t)
	fixture := makeFixture(t)
	status, body := submitRaw(t, srv, key, "audio.convert", `{"bitrate":"999k"}`, fixture)
	if status != http.StatusUnprocessableEntity {
		t.Fatalf("want 422, got %d: %s", status, body)
	}
}

func TestOwnershipIsEnforced(t *testing.T) {
	srv, key, otherKey := integrationApp(t)
	fixture := makeFixture(t)
	jobID := submitJob(t, srv, key, "audio.convert", `{"format":"mp3"}`, fixture)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/jobs/"+jobID, nil)
	req.Header.Set("Authorization", "Bearer "+otherKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("want 404 for unowned job, got %d", resp.StatusCode)
	}
}

func TestSignedJobCreateAndPoll(t *testing.T) {
	srv, key, _ := integrationApp(t)
	body := []byte(`{"job_id":"signed_job_1","r2_bucket":"incoming","r2_object_key":"videos/sample.mp4","operation":"video.compress","config":{"codec":"h264","crf":28},"callback_url":"http://127.0.0.1:9999/cb"}`)
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("test-job-signing-secret"))
	mac.Write(fmt.Appendf(nil, "%s.%s", ts, body))
	sig := hex.EncodeToString(mac.Sum(nil))

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/jobs", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Timestamp", ts)
	req.Header.Set("X-Signature", sig)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("want 202, got %d: %s", resp.StatusCode, raw)
	}

	// Polling via /v1/jobs/{id} with Bearer key must succeed for signed job.
	pollReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/jobs/signed_job_1", nil)
	pollReq.Header.Set("Authorization", "Bearer "+key)
	pollResp, err := http.DefaultClient.Do(pollReq)
	if err != nil {
		t.Fatal(err)
	}
	defer pollResp.Body.Close()
	if pollResp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(pollResp.Body)
		t.Fatalf("poll signed job: want 200, got %d: %s", pollResp.StatusCode, raw)
	}
}

func TestJobLifecycleAudioHLS(t *testing.T) {
	srv, key, _ := integrationApp(t)
	fixture := makeFixture(t)
	jobID := submitJob(t, srv, key, "audio.hls",
		`{"qualities":["64k","128k"],"segment_seconds":6,"include_waveform":true,"include_loudness":true}`, fixture)
	data := waitTerminal(t, srv, key, jobID)
	if data["status"] != "completed" {
		t.Fatalf("job did not complete: %+v", data)
	}
	rawOutputs, _ := data["outputs"].([]any)
	if len(rawOutputs) == 0 {
		t.Fatalf("no outputs recorded: %+v", data)
	}
	keys := map[string]bool{}
	for _, item := range rawOutputs {
		if m, ok := item.(map[string]any); ok {
			if k, _ := m["key"].(string); k != "" {
				keys[k] = true
			}
		}
	}
	for _, want := range []string{
		jobID + "/master.m3u8",
		jobID + "/64k/playlist.m3u8",
		jobID + "/128k/playlist.m3u8",
		jobID + "/64k/segment_000.ts",
		jobID + "/128k/segment_000.ts",
		jobID + "/waveform.json",
	} {
		if !keys[want] {
			t.Fatalf("missing output %q (have %v)", want, keys)
		}
	}
	if _, ok := data["loudness_lufs"]; !ok {
		t.Fatalf("loudness_lufs missing from status: %+v", data)
	}
	if probe, ok := data["probe"].(map[string]any); !ok || probe["duration_ms"] == nil {
		t.Fatalf("probe missing from status: %+v", data["probe"])
	}

	// Master download + per-file segment download via ?path=.
	download := func(url string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, url, nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	status, master := download(srv.URL + "/api/v1/jobs/" + jobID + "/download")
	if status != http.StatusOK || !strings.Contains(master, "#EXT-X-STREAM-INF:BANDWIDTH=64000") {
		t.Fatalf("master download: %d %q", status, master)
	}
	status, _ = download(srv.URL + "/api/v1/jobs/" + jobID + "/download?path=64k/segment_000.ts")
	if status != http.StatusOK {
		t.Fatalf("segment download: want 200, got %d", status)
	}
	status, _ = download(srv.URL + "/api/v1/jobs/" + jobID + "/download?path=64k/nope.ts")
	if status != http.StatusNotFound {
		t.Fatalf("missing segment: want 404, got %d", status)
	}
}
