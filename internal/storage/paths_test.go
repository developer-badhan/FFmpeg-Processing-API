package storage

import (
	"strings"
	"testing"
)

func TestSafeExtension(t *testing.T) {
	cases := map[string]struct {
		ext string
		ok  bool
	}{
		"song.mp3":        {"mp3", true},
		"clip.MP4":        {"mp4", true},
		"../../x.m4a":     {"m4a", true},
		"evil.exe":        {"exe", false},
		"noextension":     {"", false},
		"archive.zip.mp3": {"mp3", true},
		"x.mp4\\":         {"mp4", true},
	}
	for name, want := range cases {
		ext, ok := SafeExtension(name)
		if ext != want.ext || ok != want.ok {
			t.Errorf("SafeExtension(%q) = (%q,%v), want (%q,%v)",
				name, ext, ok, want.ext, want.ok)
		}
	}
}

func TestNewJobID(t *testing.T) {
	a, b := NewJobID(), NewJobID()
	if a == b || !strings.HasPrefix(a, "job_") || len(a) != 4+24 {
		t.Fatalf("bad job ids %q and %q", a, b)
	}
}

func TestSafeName(t *testing.T) {
	if got := SafeName("../../etc/passwd"); got != "passwd" {
		t.Fatalf("path traversal not stripped: %q", got)
	}
}
