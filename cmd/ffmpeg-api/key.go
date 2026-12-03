package main

import "errors"

// runKey is implemented in Stage 1 together with authentication.
func runKey([]string) error {
	return errors.New("key management is available after authentication is built (Stage 1)")
}
