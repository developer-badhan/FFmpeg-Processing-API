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

func TestLoadStorageRootDerivation(t *testing.T) {
	dir := t.TempDir()
	restore := chdir(t, dir)
	defer restore()

	root := filepath.Join(dir, "storage")
	t.Setenv("APP_ENV", "development")
	t.Setenv("STORAGE_ROOT", root)
	for _, k := range []string{"DATABASE_PATH", "UPLOAD_DIR", "OUTPUT_DIR", "STREAMS_DIR", "TEMP_DIR", "TEMP_ROOT"} {
		t.Setenv(k, "")
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	// env() treats empty as unset, so empty legacy vars must not win.
	checks := map[string]string{
		"DatabasePath": cfg.DatabasePath,
		"UploadDir":    cfg.UploadDir,
		"OutputDir":    cfg.OutputDir,
		"StreamsDir":   cfg.StreamsDir,
		"TempDir":      cfg.TempDir,
	}
	want := map[string]string{
		"DatabasePath": filepath.Join(root, "database", "ffmpeg.db"),
		"UploadDir":    filepath.Join(root, "app", "private", "originals"),
		"OutputDir":    filepath.Join(root, "app", "private", "outputs"),
		"StreamsDir":   filepath.Join(root, "app", "private", "streams"),
		"TempDir":      filepath.Join(root, "app", "temp"),
	}
	for name, got := range checks {
		if got != want[name] {
			t.Errorf("%s = %q, want %q", name, got, want[name])
		}
	}
	if cfg.HLSSegmentSeconds != 6 {
		t.Errorf("HLSSegmentSeconds = %d, want 6", cfg.HLSSegmentSeconds)
	}
	if _, err := os.Stat(cfg.StreamsDir); err != nil {
		t.Errorf("StreamsDir not created by EnsureDirs: %v", err)
	}
}

func TestLoadLegacyPathEnvsWinOverStorageRoot(t *testing.T) {
	dir := t.TempDir()
	restore := chdir(t, dir)
	defer restore()

	legacyDB := filepath.Join(dir, "var", "database", "ffmpeg.db")
	legacyUpload := filepath.Join(dir, "var", "uploads")
	t.Setenv("APP_ENV", "development")
	t.Setenv("STORAGE_ROOT", filepath.Join(dir, "storage"))
	t.Setenv("DATABASE_PATH", legacyDB)
	t.Setenv("UPLOAD_DIR", legacyUpload)
	for _, k := range []string{"OUTPUT_DIR", "STREAMS_DIR", "TEMP_DIR", "TEMP_ROOT"} {
		t.Setenv(k, "")
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DatabasePath != legacyDB {
		t.Errorf("DatabasePath = %q, want legacy %q", cfg.DatabasePath, legacyDB)
	}
	if cfg.UploadDir != legacyUpload {
		t.Errorf("UploadDir = %q, want legacy %q", cfg.UploadDir, legacyUpload)
	}
	// Paths without a legacy override still derive from STORAGE_ROOT.
	if want := filepath.Join(dir, "storage", "app", "private", "streams"); cfg.StreamsDir != want {
		t.Errorf("StreamsDir = %q, want derived %q", cfg.StreamsDir, want)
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
