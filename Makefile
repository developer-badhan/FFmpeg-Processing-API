BINARY := bin/ffmpeg-api
GO     ?= go
KEY_NAME ?= dev
RATE_LIMIT ?= 600
MAX_CONCURRENT ?= 2

.PHONY: build test test-race lint fmt run migrate doctor key key-list cleanup fixtures smoke clean help

help:
	@echo "Available targets:"
	@echo "  make run        Start local dev server (loads .env.local, migrates, serves)"
	@echo "  make build      Build static binary to $(BINARY)"
	@echo "  make test       Run unit and integration tests"
	@echo "  make test-race  Run tests with Go race detector"
	@echo "  make fmt        Format Go code with gofmt"
	@echo "  make lint       Verify formatting and run go vet"
	@echo "  make migrate    Apply SQLite migrations idempotently"
	@echo "  make doctor     Diagnose binaries, encoders, dirs, DB and disk"
	@echo "  make key        Create an API key (KEY_NAME=dev RATE_LIMIT=600 MAX_CONCURRENT=2)"
	@echo "  make key-list   List existing API keys (prefixes only)"
	@echo "  make cleanup    Run retention cleanup once"
	@echo "  make fixtures   Generate test media files under testdata/"
	@echo "  make smoke      Run end-to-end curl smoke test against running server"
	@echo "  make clean      Remove built binaries, runtime var/ and testdata/"

build:
	CGO_ENABLED=0 $(GO) build -trimpath -o $(BINARY) ./cmd/ffmpeg-api

test:
	$(GO) test ./...

test-race:
	$(GO) test -race ./...

fmt:
	gofmt -w .

lint:
	test -z "$$(gofmt -l .)"
	$(GO) vet ./...

run:
	./scripts/dev.sh

migrate:
	$(GO) run ./cmd/ffmpeg-api migrate

doctor:
	$(GO) run ./cmd/ffmpeg-api doctor

key:
	$(GO) run ./cmd/ffmpeg-api key create --name $(KEY_NAME) --rate-limit $(RATE_LIMIT) --max-concurrent $(MAX_CONCURRENT)

key-list:
	$(GO) run ./cmd/ffmpeg-api key list

cleanup:
	$(GO) run ./cmd/ffmpeg-api cleanup

fixtures:
	./scripts/gen-fixtures.sh

smoke:
	./scripts/smoke.sh

clean:
	rm -rf bin var testdata
