package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// LocalStore implements ObjectStore on top of the local filesystem. Input objects
// are resolved under inputRoot (the upload directory) and output objects under
// outputRoot (the output directory), mirroring the on-disk layout the service has
// always used. It is the default backend and has no external dependencies.
type LocalStore struct {
	inputRoot  string
	outputRoot string
}

// NewLocalStore builds a filesystem-backed store. inputRoot and outputRoot are the
// configured upload and output directories.
func NewLocalStore(inputRoot, outputRoot string) *LocalStore {
	return &LocalStore{inputRoot: inputRoot, outputRoot: outputRoot}
}

var _ ObjectStore = (*LocalStore)(nil)

func (s *LocalStore) String() string { return "local" }

// resolve returns the absolute path for key under root, rejecting traversal.
func resolve(root, key string) (string, error) {
	if key == "" || strings.ContainsRune(key, '\x00') {
		return "", errors.New("invalid storage key")
	}
	slash := filepath.ToSlash(key)
	for _, seg := range strings.Split(slash, "/") {
		if seg == ".." {
			return "", errors.New("path traversal not allowed")
		}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	rel := strings.TrimLeft(filepath.FromSlash(slash), string(filepath.Separator))
	if rel == "" || rel == "." {
		return "", errors.New("invalid storage key")
	}
	full := filepath.Clean(filepath.Join(absRoot, rel))
	diff, err := filepath.Rel(absRoot, full)
	if err != nil || diff == "." || diff == ".." || strings.HasPrefix(diff, ".."+string(filepath.Separator)) {
		return "", errors.New("path escapes storage root")
	}
	if realRoot, err := filepath.EvalSymlinks(absRoot); err == nil {
		if realFull, err := filepath.EvalSymlinks(full); err == nil {
			realDiff, err := filepath.Rel(realRoot, realFull)
			if err != nil || realDiff == "." || realDiff == ".." || strings.HasPrefix(realDiff, ".."+string(filepath.Separator)) {
				return "", errors.New("symlink escapes storage root")
			}
		}
	}
	return full, nil
}

// Download streams the object at key. It looks in the input root first, then the
// output root, so the same call serves both pipeline inputs and finished outputs.
func (s *LocalStore) Download(_ context.Context, key string, w io.Writer) (int64, error) {
	path, err := resolve(s.inputRoot, key)
	if err != nil {
		return 0, err
	}
	f, ferr := os.Open(path)
	if ferr != nil {
		// Fall back to the output root (finished outputs live there).
		outPath, oerr := resolve(s.outputRoot, key)
		if oerr != nil {
			return 0, oerr
		}
		f, ferr = os.Open(outPath)
		if ferr != nil {
			return 0, ferr
		}
	}
	defer f.Close()
	return io.Copy(w, f)
}

// Upload writes r to key under the output root, atomically via a temp file.
func (s *LocalStore) Upload(_ context.Context, key string, r io.Reader, _ int64, _ string) error {
	dest, err := resolve(s.outputRoot, key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dest), ".upload-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// Delete removes key from both roots. A missing object is not an error.
func (s *LocalStore) Delete(_ context.Context, key string) error {
	for _, root := range []string{s.inputRoot, s.outputRoot} {
		path, err := resolve(root, key)
		if err != nil {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Head returns metadata for key, checking the input root then the output root.
func (s *LocalStore) Head(_ context.Context, key string) (ObjectMeta, error) {
	path, err := resolve(s.inputRoot, key)
	if err != nil {
		return ObjectMeta{}, err
	}
	info, statErr := os.Stat(path)
	if statErr != nil {
		outPath, oerr := resolve(s.outputRoot, key)
		if oerr != nil {
			return ObjectMeta{}, oerr
		}
		info, statErr = os.Stat(outPath)
		if statErr != nil {
			return ObjectMeta{}, statErr
		}
		path = outPath
	}
	return ObjectMeta{Key: key, Size: info.Size()}, nil
}
