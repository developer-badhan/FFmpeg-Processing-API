package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// UploadError is a client-safe upload failure carrying an API error code.
type UploadError struct {
	Code    string
	Message string
	Details map[string]any
}

func (e *UploadError) Error() string { return e.Code + ": " + e.Message }

func uploadErr(code, message string, details map[string]any) *UploadError {
	return &UploadError{Code: code, Message: message, Details: details}
}

// TooLarge builds a file_too_large error including the configured maximum.
func TooLarge(max int64) *UploadError {
	return uploadErr("file_too_large", fmt.Sprintf("Upload exceeds the %d byte limit", max),
		map[string]any{"max_bytes": max})
}

// InsufficientStorage builds a 507 error.
func InsufficientStorage() *UploadError {
	return uploadErr("insufficient_storage", "Not enough free disk space", nil)
}

// Received holds the result of streaming a multipart upload to disk.
type Received struct {
	FilePath   string
	Extension  string
	Size       int64
	SHA256     string
	Profile    string
	OptionsRaw []byte
	Extra      map[string]string
}

// UploadConfig controls a single multipart upload.
type UploadConfig struct {
	RootDir         string
	JobID           string
	MaxBytes        int64
	MaxOptionsBytes int64
}

// Receive streams a multipart form directly to uploads/<jobID>/source.<ext>
// while computing SHA-256. It never buffers the file in memory and never uses
// ParseMultipartForm. Any failure removes the partial directory.
func Receive(r *http.Request, cfg UploadConfig) (result *Received, uerr *UploadError) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, uploadErr("invalid_request", "Expected multipart/form-data", nil)
	}

	jobDir := UploadDir(cfg.RootDir, cfg.JobID)
	result = &Received{Extra: map[string]string{}}
	var file *os.File
	cleanup := func() {
		if file != nil {
			_ = file.Close()
		}
		_ = os.RemoveAll(jobDir)
	}
	defer func() {
		if uerr != nil {
			cleanup()
		}
	}()

	const maxParts = 16
	for parts := 0; ; parts++ {
		if parts >= maxParts {
			return nil, uploadErr("invalid_request", "Too many multipart parts", nil)
		}
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, uploadErr("invalid_request", "Could not read multipart body", nil)
		}

		switch part.FormName() {
		case "file":
			if file != nil || result.FilePath != "" {
				_ = part.Close()
				return nil, uploadErr("invalid_request", "Only one file part is allowed", nil)
			}
			ext, ok := SafeExtension(part.FileName())
			if !ok {
				_ = part.Close()
				return nil, uploadErr("unsupported_media", "File extension is not allowed", nil)
			}
			if err := os.MkdirAll(jobDir, 0o750); err != nil {
				_ = part.Close()
				return nil, uploadErr("internal_error", "Could not create upload directory", nil)
			}
			path := filepath.Join(jobDir, "source."+ext)
			file, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err != nil {
				_ = part.Close()
				return nil, uploadErr("internal_error", "Could not create input file", nil)
			}
			hasher := sha256.New()
			limited := io.LimitReader(part, cfg.MaxBytes+1)
			n, err := io.Copy(io.MultiWriter(file, hasher), limited)
			_ = part.Close()
			if err != nil {
				return nil, uploadErr("invalid_request", "Upload was interrupted", nil)
			}
			if n > cfg.MaxBytes {
				return nil, TooLarge(cfg.MaxBytes)
			}
			if err := file.Close(); err != nil {
				file = nil
				return nil, uploadErr("internal_error", "Could not finish input file", nil)
			}
			file = nil
			result.FilePath = path
			result.Extension = ext
			result.Size = n
			result.SHA256 = hex.EncodeToString(hasher.Sum(nil))
			if n == 0 {
				return nil, uploadErr("invalid_media", "Uploaded file is empty", nil)
			}

		case "profile":
			if len(result.Profile) > 0 {
				_ = part.Close()
				return nil, uploadErr("invalid_request", "Duplicate profile field", nil)
			}
			b, err := io.ReadAll(io.LimitReader(part, 65))
			_ = part.Close()
			if err != nil || len(b) > 64 {
				return nil, uploadErr("invalid_request", "Invalid profile field", nil)
			}
			result.Profile = strings.TrimSpace(string(b))

		case "options":
			if result.OptionsRaw != nil {
				_ = part.Close()
				return nil, uploadErr("invalid_request", "Duplicate options field", nil)
			}
			b, err := io.ReadAll(io.LimitReader(part, cfg.MaxOptionsBytes+1))
			_ = part.Close()
			if err != nil {
				return nil, uploadErr("invalid_request", "Invalid options field", nil)
			}
			if int64(len(b)) > cfg.MaxOptionsBytes {
				return nil, uploadErr("invalid_request", "Options field is too large", nil)
			}
			result.OptionsRaw = b

		default:
			_, _ = io.Copy(io.Discard, io.LimitReader(part, 1<<10))
			_ = part.Close()
		}
	}

	if result.FilePath == "" {
		return nil, uploadErr("invalid_request", "Missing file part", nil)
	}
	return result, nil
}
