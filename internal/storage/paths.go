// Package storage implements filesystem lifecycle: safe paths, streaming
// uploads, atomic output moves, ZIP creation, cleanup and disk guards.
package storage

import (
	"crypto/rand"
	"encoding/hex"
	"path/filepath"
	"strings"
)

// allowedExtensions is the MVP input allowlist. The client filename is used
// only to select one of these extensions — never as a path.
var allowedExtensions = map[string]bool{
	"mp4": true, "m4v": true, "mov": true, "mkv": true, "webm": true, "avi": true,
	"mp3": true, "wav": true, "flac": true, "aac": true, "m4a": true,
	"ogg": true, "opus": true,
}

// SafeExtension returns the lower-case extension of filename if it is on the
// allowlist. It never returns client-supplied path components.
func SafeExtension(filename string) (string, bool) {
	base := filepath.Base(strings.ReplaceAll(filename, "\\", "/"))
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(base)), ".")
	return ext, allowedExtensions[ext]
}

// NewJobID returns a server-generated identifier such as job_8f12a9c4d1e04b7a9f3c2d10.
func NewJobID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "job_" + hex.EncodeToString(b)
}

// UploadDir returns the directory holding the input for a job.
func UploadDir(root, jobID string) string { return filepath.Join(root, jobID) }

// OutputDir returns the directory holding the finished output for a job.
func OutputDir(root, jobID string) string { return filepath.Join(root, jobID) }

// TempDir returns the working directory for a job.
func TempDir(root, jobID string) string { return filepath.Join(root, jobID) }

// SafeName strips any directory components from a client-provided name.
func SafeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.ReplaceAll(name, "..", "")
	if name == "" || name == "." || name == "/" || name == "\\" {
		return "file"
	}
	return name
}
