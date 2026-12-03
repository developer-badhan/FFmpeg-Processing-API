package main

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/storage"
)

// runDoctor prints a human-readable diagnosis of the installation. It does not
// expose any secrets and can be run safely by an operator.
func runDoctor(_ []string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	fail := 0
	check := func(name string, ok bool, detail string) {
		state := "OK  "
		if !ok {
			state = "FAIL"
			fail++
		}
		fmt.Printf("[%s] %-12s %s\n", state, name, detail)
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

	fmt.Println("--- directories ---")
	for _, dir := range []string{
		cfg.UploadDir, cfg.OutputDir, cfg.TempDir,
	} {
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
	check("db", true, cfg.DatabasePath)

	if fail > 0 {
		return fmt.Errorf("doctor found %d problem(s)", fail)
	}
	fmt.Println("All checks passed.")
	return nil
}
