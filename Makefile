BINARY := bin/ffmpeg-api
GO     ?= go

.PHONY: build test test-race lint fmt run migrate key fixtures smoke clean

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

key:
	$(GO) run ./cmd/ffmpeg-api key create --name dev

fixtures:
	./scripts/gen-fixtures.sh

smoke:
	./scripts/smoke.sh

clean:
	rm -rf bin var testdata
