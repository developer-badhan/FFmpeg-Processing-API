package main

import "errors"

// runCleanup is implemented in Stage 5 together with retention cleanup.
func runCleanup([]string) error {
	return errors.New("cleanup is available after the retention layer is built (Stage 5)")
}
