//go:build !linux && !windows

package storage

import "errors"

// FreeBytes is unsupported on platforms other than Linux and Windows.
func FreeBytes(string) (uint64, error) {
	return 0, errors.New("disk statistics are only supported on linux and windows")
}
