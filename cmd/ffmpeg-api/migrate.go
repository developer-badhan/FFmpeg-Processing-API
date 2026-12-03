package main

import (
	"context"
	"fmt"

	"github.com/developer-badhan/ffmpeg-api/internal/config"
	"github.com/developer-badhan/ffmpeg-api/internal/db"
)

func runMigrate(args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("migrate takes no arguments")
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

	if err := db.Migrate(context.Background(), database); err != nil {
		return err
	}
	fmt.Println("migrations applied")
	return nil
}
