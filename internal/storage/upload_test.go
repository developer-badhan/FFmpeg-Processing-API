package storage

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type formField struct {
	name, filename, body string
}

func multipartRequest(t *testing.T, fields []formField) *http.Request {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range fields {
		var part interface{ Write([]byte) (int, error) }
		if f.filename != "" {
			p, err := w.CreateFormFile(f.name, f.filename)
			if err != nil {
				t.Fatal(err)
			}
			part = p
		} else {
			p, err := w.CreateFormField(f.name)
			if err != nil {
				t.Fatal(err)
			}
			part = p
		}
		if _, err := part.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/upload", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return req
}

func testUploadConfig(t *testing.T, maxBytes int64) UploadConfig {
	t.Helper()
	return UploadConfig{
		RootDir:         filepath.Join(t.TempDir(), "uploads"),
		JobID:           NewJobID(),
		MaxBytes:        maxBytes,
		MaxOptionsBytes: 16384,
	}
}

func TestReceiveValid(t *testing.T) {
	cfg := testUploadConfig(t, 1024)
	content := "fake media bytes"
	req := multipartRequest(t, []formField{
		{"file", "song.mp3", content},
		{"profile", "", "audio.convert"},
		{"options", "", `{"format":"mp3"}`},
	})

	got, uerr := Receive(req, cfg)
	if uerr != nil {
		t.Fatalf("unexpected error: %v", uerr)
	}
	if got.Extension != "mp3" || got.Size != int64(len(content)) || got.Profile != "audio.convert" {
		t.Fatalf("bad result: %+v", got)
	}
	sum := sha256.Sum256([]byte(content))
	if got.SHA256 != hex.EncodeToString(sum[:]) {
		t.Fatal("sha256 mismatch")
	}
	if _, err := os.Stat(got.FilePath); err != nil {
		t.Fatalf("input file missing: %v", err)
	}
}

func TestReceiveRejectsBadUploads(t *testing.T) {
	cases := []struct {
		name     string
		fields   []formField
		max      int64
		wantCode string
	}{
		{"too large", []formField{{"file", "a.mp3", "123456"}}, 4, "file_too_large"},
		{"bad extension", []formField{{"file", "a.exe", "123"}}, 1024, "unsupported_media"},
		{"missing file", []formField{{"profile", "", "audio.convert"}}, 1024, "invalid_request"},
		{"duplicate file", []formField{{"file", "a.mp3", "1"}, {"file", "b.mp3", "2"}}, 1024, "invalid_request"},
		{"empty file", []formField{{"file", "a.mp3", ""}}, 1024, "invalid_media"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testUploadConfig(t, tc.max)
			_, uerr := Receive(multipartRequest(t, tc.fields), cfg)
			if uerr == nil || uerr.Code != tc.wantCode {
				t.Fatalf("want %s, got %v", tc.wantCode, uerr)
			}
			if _, err := os.Stat(UploadDir(cfg.RootDir, cfg.JobID)); !os.IsNotExist(err) {
				t.Fatalf("partial directory was not cleaned: %v", err)
			}
		})
	}
}
