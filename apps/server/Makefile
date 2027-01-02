.DEFAULT_GOAL := help
SHELL := /bin/sh
.NOTPARALLEL:

SPA_DIST := internal/webui/dist
GO_SOURCES := $(shell find cmd internal migrations tests -name '*.go')
CONTRACT := ../../packages/api/openapi.yaml

.PHONY: help setup dev dev-tool generate generate-check build build-release web-dist \
	lint fmt fmt-check check verify validate test test-integration image clean

help: ## Show server commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Download locked Go dependencies
	go mod download

dev: dev-tool ## Run the API server with Air hot reload
	MOBIUS_SERVER_APP_ENV="$${MOBIUS_SERVER_APP_ENV-development}" exec ./bin/tools/air -c .air.toml

dev-tool:
	mkdir -p bin/tools
	go build -mod=readonly -o bin/tools/air github.com/air-verse/air

generate: ## Export packages/api/openapi.yaml from the API routes
	go run -mod=readonly ./cmd/openapi $(CONTRACT)
	go tool validate $(CONTRACT)

generate-check: ## Check server generated artifacts for drift
	+cd ../.. && bash scripts/generate-check.sh server "$(MAKE)"

build: ## Compile the API server
	mkdir -p bin
	CGO_ENABLED=1 go build -mod=readonly -trimpath -o bin/mobius ./cmd/mobius

web-dist: ## Build the web dashboard and copy it where release builds embed it
	cd ../.. && MOBIUS_WEB_API_BASE_URL= pnpm --filter @mobius/web... build
	rm -rf $(SPA_DIST)
	cp -R ../web/dist $(SPA_DIST)

build-release: web-dist ## Compile the API server with the web dashboard embedded
	mkdir -p bin
	CGO_ENABLED=1 go build -mod=readonly -trimpath -tags embedweb -o bin/mobius ./cmd/mobius

lint: ## Run Go vet
	CGO_ENABLED=1 go vet -mod=readonly ./...

fmt: ## Format Go source
	gofmt -w $(GO_SOURCES)

fmt-check: ## Check formatting without changing files
	@files=$$(gofmt -l $(GO_SOURCES)) || exit $$?; \
	if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi

check: generate-check ## Check drift, formatting, module integrity, vet and build
	+$(MAKE) verify

verify: fmt-check validate lint
	+$(MAKE) build

validate:
	go mod verify
	go mod tidy -diff

test: ## Run all Go tests with the race detector
	CGO_ENABLED=1 go test -race ./...

test-integration: ## Run API integration tests with the race detector
	CGO_ENABLED=1 go test -race -count=1 -shuffle=on ./tests/integration/...

image: ## Build the local API server container image
	cd ../.. && docker build -f infra/docker/server/Dockerfile -t mobius-backend:local .

clean: ## Remove compiled binaries, Air output and coverage
	rm -rf bin coverage $(SPA_DIST)
