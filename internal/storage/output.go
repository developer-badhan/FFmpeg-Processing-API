package storage

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// FileSHA256 computes the digest and size of a finished output file.
func FileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// MoveOutput atomically moves a finished file from temp into the output
// directory. It falls back to copy+fsync+remove if the two directories are on
// different filesystems.
func MoveOutput(src, destDir, name string) (string, error) {
	if err := os.MkdirAll(destDir, 0o750); err != nil {
		return "", err
	}
	dest := filepath.Join(destDir, name)
	// name may contain subdirectories (e.g. "64k/playlist.m3u8" for HLS trees).
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return "", err
	}
	if err := os.Rename(src, dest); err == nil {
		return dest, nil
	}
	// EXDEV fallback (and a safe fallback for other rename failures).
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return "", err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return dest, os.Remove(src)
}

// TreeFile is one file found inside a directory tree.
type TreeFile struct {
	// RelPath is the slash-separated path relative to the tree root.
	RelPath string
	AbsPath string
	Size    int64
}

// ListTree returns every regular file under root, sorted by RelPath.
func ListTree(root string) ([]TreeFile, error) {
	var files []TreeFile
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, TreeFile{
			RelPath: filepath.ToSlash(rel),
			AbsPath: path,
			Size:    info.Size(),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].RelPath < files[j].RelPath })
	return files, nil
}

// MoveTree moves every file under srcRoot into destDir, preserving relative
// paths (including subdirectories). Falls back to copy per file on EXDEV.
func MoveTree(srcRoot, destDir string) error {
	files, err := ListTree(srcRoot)
	if err != nil {
		return err
	}
	for _, f := range files {
		if _, err := MoveOutput(f.AbsPath, destDir, f.RelPath); err != nil {
			return err
		}
	}
	return nil
}

// ZipEntry describes one file inside a generated ZIP.
type ZipEntry struct {
	Name string
	Path string
}

// SafeZipName rejects absolute paths and parent traversal. Entry names are
// always server-generated, but this is defence in depth.
func SafeZipName(name string) bool {
	clean := strings.ReplaceAll(name, "\\", "/")
	if clean == "" || strings.HasPrefix(clean, "/") || filepath.IsAbs(name) {
		return false
	}
	for _, part := range strings.Split(clean, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

// CreateZip writes a ZIP with zip.Store (media is already compressed).
func CreateZip(dest string, entries []ZipEntry) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return err
	}
	defer f.Close()

	zw := zip.NewWriter(f)
	for _, entry := range entries {
		if !SafeZipName(entry.Name) {
			return fmt.Errorf("unsafe zip entry name: %q", entry.Name)
		}
		hdr := &zip.FileHeader{Name: entry.Name, Method: zip.Store}
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		src, err := os.Open(entry.Path)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, src); err != nil {
			_ = src.Close()
			return err
		}
		_ = src.Close()
	}
	return zw.Close()
}
