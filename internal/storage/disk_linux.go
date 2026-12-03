//go:build linux

package storage

import "syscall"

// FreeBytes returns the number of bytes available to an unprivileged user on
// the filesystem holding path (Bavail, not Bfree).
func FreeBytes(path string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
