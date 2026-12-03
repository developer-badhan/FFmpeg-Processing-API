package main

import "errors"

// runMigrate is implemented in Stage 1 together with the embedded migrations.
func runMigrate([]string) error {
	return errors.New("migrate is available after the database layer is built (Stage 1)")
}
