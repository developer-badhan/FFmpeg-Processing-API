// Command ffmpeg-api is the standalone media-processing service. Its
// subcommands are: serve, worker, migrate, doctor, cleanup, key and version.
package main

import (
	"fmt"
	"os"

	"github.com/developer-badhan/ffmpeg-api/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "serve":
		err = runServe(os.Args[2:])
	case "worker":
		err = runWorker(os.Args[2:])
	case "migrate":
		err = runMigrate(os.Args[2:])
	case "doctor":
		err = runDoctor(os.Args[2:])
	case "cleanup":
		err = runCleanup(os.Args[2:])
	case "key":
		err = runKey(os.Args[2:])
	case "version":
		fmt.Println(version.String())
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`ffmpeg-api ` + version.String() + `

Usage:
  ffmpeg-api serve [--no-worker]   Run API server (and in-process worker)
  ffmpeg-api worker                Run the worker pool only
  ffmpeg-api migrate               Apply embedded SQLite migrations
  ffmpeg-api doctor                Diagnose the installation
  ffmpeg-api cleanup [--dry-run]   Run retention cleanup once
  ffmpeg-api key create            Create a new API key
  ffmpeg-api key list              List API keys (prefix only)
  ffmpeg-api key revoke --prefix P Revoke an API key
  ffmpeg-api version               Print version
`)
}
