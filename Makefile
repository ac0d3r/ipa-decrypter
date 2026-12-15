.PHONY: help deps build build-web build-all dev-web fmt lint ci ci-go ci-web clean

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
	@echo "  make fmt            Format Go and web sources"
	@echo "  make lint           golangci-lint + ESLint/Prettier"
	@echo "  make ci             Checks run by CI (ci-go + ci-web)"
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

fmt:
	gofmt -w .
	cd web && $(BUN) run fix

lint:
	golangci-lint run ./...
	cd web && $(BUN) run lint

ci: ci-go ci-web

# Fails, without rewriting anything, on unformatted code or an untidy go.mod.
ci-go:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi
	$(GO) mod tidy -diff
	$(GO) vet ./...
	$(GO) test -race ./...

ci-web:
	cd web && $(BUN) run lint && $(BUN) run build

clean:
	rm -rf $(dir $(BIN)) web/dist .cache
	rm -rf ipa-decrypter_latest.tar
