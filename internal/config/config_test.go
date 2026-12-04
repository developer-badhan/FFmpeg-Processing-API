package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseDotEnvValue(t *testing.T) {
	cases := map[string]string{
		`"quoted"`:        "quoted",
		`'single'`:        "single",
		`plain`:           "plain",
		`value # comment`: "value",
	}
	for in, want := range cases {
		if got := parseDotEnvValue(in); got != want {
			t.Errorf("parseDotEnvValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindDotEnv(t *testing.T) {
	dir := t.TempDir()
	want := filepath.Join(dir, ".env")
	if err := os.WriteFile(want, []byte("X=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := chdir(t, dir)
	defer restore()

	if got := findDotEnv(".env"); got != want {
		t.Fatalf("findDotEnv = %q, want %q", got, want)
	}
	if got := findDotEnv(".env.missing"); got != "" {
		t.Fatalf("findDotEnv missing = %q, want empty", got)
	}
}

func TestLoadEnvFileProductionUsesDotEnv(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("PROD_MARKER=from-dotenv\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env.local"), []byte("LOCAL_MARKER=from-local\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := chdir(t, dir)
	defer restore()

	t.Setenv("APP_ENV", "production")
	loadEnvFile()

	if got := os.Getenv("PROD_MARKER"); got != "from-dotenv" {
		t.Fatalf("PROD_MARKER = %q, want from-dotenv", got)
	}
	if got := os.Getenv("LOCAL_MARKER"); got != "" {
		t.Fatalf("LOCAL_MARKER should not be set in production, got %q", got)
	}
}

func TestLoadEnvFileLocalUsesDotEnvLocal(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env.local"), []byte("LOCAL_ONLY=yes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := chdir(t, dir)
	defer restore()

	t.Setenv("APP_ENV", "development")
	loadEnvFile()

	if got := os.Getenv("LOCAL_ONLY"); got != "yes" {
		t.Fatalf("LOCAL_ONLY = %q, want yes", got)
	}
}

// chdir changes the working directory for the duration of a test and returns a
// restore function.
func chdir(t *testing.T, dir string) func() {
	t.Helper()
	old, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	return func() { _ = os.Chdir(old) }
}
