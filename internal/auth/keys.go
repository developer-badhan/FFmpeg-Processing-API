// Package auth implements API-key generation, hashing, verification and
// per-key rate limiting. Full keys are shown only once at creation; the
// database stores only a SHA-256 hash and a short display prefix.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
)

const KeyPrefix = "ffk_"

// Generate creates a new key in the form ffk_<64 hex chars>. It returns the
// full key, its hash, and the 12-character display prefix.
func Generate() (full, hash, prefix string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", "", fmt.Errorf("generate key: %w", err)
	}
	full = KeyPrefix + hex.EncodeToString(b)
	return full, Hash(full), Prefix(full), nil
}

// Hash returns the hex-encoded SHA-256 of a full API key.
func Hash(full string) string {
	sum := sha256.Sum256([]byte(full))
	return hex.EncodeToString(sum[:])
}

// Prefix returns the first 12 characters used for display and logging.
func Prefix(full string) string {
	if len(full) <= 12 {
		return full
	}
	return full[:12]
}

// Verify compares a presented key against a stored hash in constant time.
func Verify(full, hash string) bool {
	got := Hash(full)
	return subtle.ConstantTimeCompare([]byte(got), []byte(hash)) == 1
}
