//go:build !linux

package storage

import "errors"

// FreeBytes is unsupported outside Linux; the Linux implementation is used on
// the production VPS.
func FreeBytes(string) (uint64, error) {
	return 0, errors.New("disk statistics are only supported on linux")
}
