.PHONY: help deps build build-web build-all dev-web clean ci

BIN         ?= bin/ipa-decrypter
GO          ?= go
BUN         ?= bun
VERSION     ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS     ?= -s -w -X main.version=$(VERSION)

help:
	@echo "ipa-decrypter"
	@echo ""
	@echo "  make deps           Install Go + bun dependencies"
	@echo "  make build          Build backend binary to $(BIN)"
	@echo "  make build-web      Build frontend to web/dist"
	@echo "  make build-all      Build backend + frontend"
	@echo "  make dev-web        Start Vite dev server (proxies /api -> :8080)"
	@echo "  make ci             gofmt + go vet + go test ./..."
	@echo "  make clean          Remove bin/ and web/dist"

deps:
	$(GO) mod download
	cd web && $(BUN) install

build:
	@mkdir -p $(dir $(BIN))
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=true -ldflags '$(LDFLAGS)' -o $(BIN) .

build-web:
	cd web && $(BUN) run build

build-all: build build-web

dev-web:
	cd web && $(BUN) run dev

ci:
	@gofmt -w $$(find . -name '*.go' -not -path './vendor/*')
	$(GO) vet ./...
	$(GO) test ./...

clean:
	rm -rf $(dir $(BIN)) web/dist .cache
	rm -rf ipa-decrypter_latest.tar
