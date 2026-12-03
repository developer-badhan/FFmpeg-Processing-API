package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/developer-badhan/ffmpeg-api/internal/auth"
	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
)

func runKey(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: ffmpeg-api key create|list|revoke")
	}
	switch args[0] {
	case "create":
		return keyCreate(args[1:])
	case "list":
		return keyList(args[1:])
	case "revoke":
		return keyRevoke(args[1:])
	default:
		return fmt.Errorf("unknown key subcommand %q", args[0])
	}
}

func openKeyStore() (*config.Config, *sql.DB, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, err
	}
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		return nil, nil, err
	}
	if err := db.Migrate(context.Background(), database); err != nil {
		_ = database.Close()
		return nil, nil, err
	}
	return cfg, database, nil
}

func keyCreate(args []string) error {
	fs := flag.NewFlagSet("key create", flag.ContinueOnError)
	name := fs.String("name", "", "human-readable key name (required)")
	rate := fs.Int("rate-limit", 0, "requests per minute (default from config)")
	concurrent := fs.Int("max-concurrent", 0, "max concurrent jobs (default 1)")
	maxUpload := fs.Int64("max-upload-bytes", 0, "max upload in bytes (default from config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*name) == "" {
		return fmt.Errorf("--name is required")
	}

	cfg, database, err := openKeyStore()
	if err != nil {
		return err
	}
	defer database.Close()

	rateLimit := *rate
	if rateLimit <= 0 {
		rateLimit = cfg.DefaultRateLimitPerMin
	}
	concurrentJobs := *concurrent
	if concurrentJobs <= 0 {
		concurrentJobs = 1
	}
	maxUploadBytes := *maxUpload
	if maxUploadBytes <= 0 {
		maxUploadBytes = cfg.MaxUploadBytes
	}

	store := auth.NewStore(database)
	key, full, err := store.Create(context.Background(), *name, rateLimit, concurrentJobs, maxUploadBytes)
	if err != nil {
		return err
	}

	fmt.Printf("Created API key %q (prefix %s)\n", key.Name, key.KeyPrefix)
	fmt.Println("Key (shown once; store it now): " + full)
	fmt.Println("Scopes: " + key.Scopes)
	fmt.Printf("Rate limit: %d/min\n", key.RateLimitPerMin)
	fmt.Printf("Max concurrent jobs: %d\n", key.MaxConcurrentJobs)
	return nil
}

func keyList(args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("key list takes no arguments")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer database.Close()

	keys, err := auth.NewStore(database).List(context.Background())
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		fmt.Println("No API keys yet. Create one with: ffmpeg-api key create --name <name>")
		return nil
	}
	fmt.Printf("%-14s %-20s %-8s %6s %5s %-20s %-20s\n",
		"PREFIX", "NAME", "ACTIVE", "RATE", "CONC", "CREATED", "LAST USED")
	for _, k := range keys {
		lastUsed := "-"
		if k.LastUsedAt.Valid {
			t, err := time.Parse(time.RFC3339Nano, k.LastUsedAt.String)
			if err == nil {
				lastUsed = t.UTC().Format("2006-01-02 15:04:05")
			}
		}
		created := "-"
		if t, err := time.Parse(time.RFC3339Nano, k.CreatedAt); err == nil {
			created = t.UTC().Format("2006-01-02 15:04:05")
		}
		active := "no"
		if k.Active {
			active = "yes"
		}
		fmt.Printf("%-14s %-20s %-8s %6d %5d %-20s %-20s\n",
			k.KeyPrefix, k.Name, active, k.RateLimitPerMin,
			k.MaxConcurrentJobs, created, lastUsed)
	}
	return nil
}

func keyRevoke(args []string) error {
	fs := flag.NewFlagSet("key revoke", flag.ContinueOnError)
	prefix := fs.String("prefix", "", "key prefix to revoke")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*prefix) == "" {
		return fmt.Errorf("--prefix is required")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	database, err := db.Open(cfg.DatabasePath)
	if err != nil {
		return err
	}
	defer database.Close()

	found, err := auth.NewStore(database).Revoke(context.Background(), *prefix)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("no active key with prefix %q", *prefix)
	}
	fmt.Printf("Revoked key with prefix %s\n", *prefix)
	return nil
}
