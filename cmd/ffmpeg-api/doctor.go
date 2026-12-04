package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
	"github.com/developer-badhan/ffmpeg-api/internal/logging"
	"github.com/developer-badhan/ffmpeg-api/internal/media"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

// runDoctor prints a human-readable diagnosis of the installation. It does not
// expose any secrets and can be run safely by an operator.
func runDoctor(_ []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()

	fail := 0
	check := func(name string, ok bool, detail string) {
		state := "OK  "
		if !ok {
			state = "FAIL"
			fail++
		}
		fmt.Printf("[%s] %-12s %s\n", state, name, detail)
	}
	warn := func(name, detail string) {
		fmt.Printf("[WARN] %-12s %s\n", name, detail)
	}

	fmt.Printf("ffmpeg-api doctor (env=%s)\n", cfg.AppEnv)
	fmt.Println("--- binaries ---")
	for _, b := range []struct{ name, path string }{
		{"ffmpeg", cfg.FFMPEGBinary},
		{"ffprobe", cfg.FFPROBEBinary},
	} {
		out, err := exec.Command(b.path, "-version").CombinedOutput()
		first := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
		if err != nil {
			check(b.name, false, fmt.Sprintf("%s: %v", b.path, err))
		} else {
			check(b.name, true, first)
		}
	}

	fmt.Println("--- encoders ---")
	for _, encoder := range []string{"libx264", "aac", "libmp3lame", "flac", "libvorbis", "libwebp"} {
		available, err := media.EncoderAvailable(ctx, cfg.FFMPEGBinary, encoder)
		if err != nil {
			warn("encoder", fmt.Sprintf("%s: could not check (%v)", encoder, err))
			continue
		}
		if !available {
			warn("encoder", encoder+" is missing; profiles needing it will fail")
		} else {
			check("encoder", true, encoder)
		}
	}

	fmt.Println("--- directories ---")
	for _, dir := range []string{cfg.UploadDir, cfg.OutputDir, cfg.TempDir} {
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			check("dir", false, fmt.Sprintf("%s: missing", dir))
			continue
		}
		f, err := os.CreateTemp(dir, ".doctor-*")
		if err != nil {
			check("dir", false, fmt.Sprintf("%s: not writable: %v", dir, err))
			continue
		}
		name := f.Name()
		_ = f.Close()
		_ = os.Remove(name)
		check("dir", true, dir)
	}

	fmt.Println("--- database ---")
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		check("db", false, err.Error())
	} else {
		defer database.Close()
		check("db", database.PingContext(ctx) == nil, cfg.DatabasePath)
		if err := db.Migrate(ctx, database); err != nil {
			check("migrate", false, err.Error())
		} else {
			var count int
			_ = database.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&count)
			check("migrate", true, fmt.Sprintf("%d migration(s) applied", count))
		}
	}

	fmt.Println("--- disk ---")
	free, err := storage.FreeBytes(cfg.UploadDir)
	if err != nil {
		check("disk", false, err.Error())
	} else {
		check("disk", free >= uint64(cfg.MinFreeDiskMB)<<20,
			fmt.Sprintf("%.2f GiB free (minimum %d MiB)", float64(free)/(1<<30), cfg.MinFreeDiskMB))
	}

	fmt.Println("--- config ---")
	check("addr", true, cfg.HTTPAddr)
	check("public_url", true, cfg.PublicBaseURL)

	fmt.Println("--- storage ---")
	logger := logging.New(cfg)
	store, serr := storage.NewObjectStore(cfg, logger)
	if serr != nil {
		check("storage", false, serr.Error())
	} else if store.String() == "s3" {
		check("storage", true, fmt.Sprintf("s3 bucket=%s endpoint=%s region=%s", cfg.R2Bucket, cfg.R2Endpoint, cfg.R2Region))
		_, herr := store.Head(ctx, ".doctor-probe-missing")
		if herr == nil || isNotFoundErr(herr) {
			check("s3_reach", true, "endpoint reachable")
		} else {
			check("s3_reach", false, herr.Error())
		}
	} else {
		check("storage", true, "local filesystem")
	}

	if fail > 0 {
		return fmt.Errorf("doctor found %d problem(s)", fail)
	}
	fmt.Println("All checks passed.")
	return nil
}

// isNotFoundErr reports whether err looks like a "missing object" response, which
// still proves the endpoint is reachable.
func isNotFoundErr(err error) bool {
	if err == nil {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "not found") || strings.Contains(s, "notfound") ||
		strings.Contains(s, "nosuchkey") || strings.Contains(s, "404")
}
