VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: all build web test test-live lint dev clean

all: build

## web: build the frontend into web/dist (embedded into the binary)
web:
	cd web && npm ci && npm run build

## build: build the seekr binary with the frontend embedded
build: web
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/seekr ./cmd/seekr

## test: run Go tests and type-check the frontend
test:
	go vet ./...
	go test ./...
	cd web && npm run typecheck

## test-live: check every built-in account service against the real sites
test-live:
	go test -tags live -run TestLive -v ./internal/scan/accounts/

## dev: run the API server; start `npm run dev` in web/ for the frontend with hot reload
dev:
	go run ./cmd/seekr serve --debug

clean:
	rm -rf bin dist web/dist/assets web/dist/index.html
