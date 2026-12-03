package auth

import (
	"strings"
	"testing"
)

func TestGenerateKeyShape(t *testing.T) {
	full, hash, prefix, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(full, KeyPrefix) {
		t.Fatalf("key must start with %s, got %q", KeyPrefix, full)
	}
	if len(full) != 4+64 {
		t.Fatalf("unexpected key length %d", len(full))
	}
	if len(hash) != 64 || hash == full {
		t.Fatal("hash must be a 64-char SHA-256 digest distinct from the key")
	}
	if prefix != full[:12] || len(prefix) != 12 {
		t.Fatalf("bad prefix %q", prefix)
	}
}

func TestVerifyConstantTimeComparison(t *testing.T) {
	full, hash, _, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	if !Verify(full, hash) {
		t.Fatal("valid key must verify")
	}
	if Verify(full, Hash("wrong")) {
		t.Fatal("wrong key must not verify")
	}
	if Verify(strings.ToUpper(full), hash) {
		t.Fatal("case-mutated key must not verify")
	}
}

func TestScopes(t *testing.T) {
	scopes := ParseScopes(" probe , jobs:write ,,jobs:read ")
	if len(scopes) != 3 {
		t.Fatalf("unexpected scopes: %v", scopes)
	}
	if !HasScope(scopes, ScopeJobsRead) || HasScope(scopes, "jobs:admin") {
		t.Fatal("scope check is incorrect")
	}
	if JoinScopes([]string{ScopeProbe, ScopeJobsWrite}) != "probe,jobs:write" {
		t.Fatal("scope join is incorrect")
	}
}
