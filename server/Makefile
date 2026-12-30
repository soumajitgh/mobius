.DEFAULT_GOAL := help
SHELL := /bin/sh
.NOTPARALLEL:

GO_SOURCES := $(shell find cmd internal migrations -name '*.go' ! -name generated.go -not -path '*/node_modules/*')
SPA_DIST := internal/transport/spa/dist

.PHONY: help setup dev dev-tool web-build web-watch generate generate-check build build-current \
	lint fmt fmt-check check verify validate image clean

help: ## Show server commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Download locked Go dependencies
	go mod download

dev: dev-tool ## Run the backend with Air hot reload
	APP_ENV="$${APP_ENV-development}" exec ./bin/tools/air -c .air.toml

dev-tool:
	mkdir -p bin/tools
	go build -mod=readonly -o bin/tools/air github.com/air-verse/air

web-build: ## Build the React web app and sync it into the embedded SPA directory
	cd .. && pnpm --filter @mobius/api build && pnpm --filter @mobius/web build
	find $(SPA_DIST) -mindepth 1 ! -name '.gitkeep' -delete
	cp -R ../apps/web/dist/. $(SPA_DIST)/

web-watch: ## Run the React web dev server
	cd .. && pnpm --filter @mobius/web dev

generate: ## Generate Go API bindings from contract/openapi.yaml
	go tool validate ../contract/openapi.yaml
	go tool oapi-codegen -config oapi-codegen.yaml ../contract/openapi.yaml

generate-check: ## Check server generated artifacts for drift
	+cd .. && bash scripts/generate-check.sh server "$(MAKE)"

build: generate web-build ## Generate prerequisites, build embedded web UI, and compile the backend
	+$(MAKE) build-current

build-current:
	mkdir -p bin
	CGO_ENABLED=1 go build -mod=readonly -trimpath -o bin/mobius ./cmd/mobius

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
	+$(MAKE) build-current

validate:
	go mod verify
	go mod tidy -diff

image: ## Build the local backend container image
	cd .. && docker build -f infra/docker/server/Dockerfile -t mobius-backend:local .

clean: ## Remove compiled binaries, Air output and coverage
	rm -rf bin coverage
