.DEFAULT_GOAL := help
SHELL := /bin/sh
.NOTPARALLEL:

GO_SOURCES := $(shell find cmd internal migrations -name '*.go' ! -name generated.go ! -name '*_templ.go' -not -path '*/node_modules/*')
TEMPL_ROOT := internal/transport/web/templates
TEMPL_SOURCES := $(shell find $(TEMPL_ROOT) -name '*.templ')

.PHONY: help setup dev dev-tool web-build web-watch generate generate-check build build-current \
	lint fmt fmt-check check verify validate image clean

help: ## Show server commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Download locked Go and web dependencies
	go mod download
	npm --prefix internal/transport/web ci

dev: dev-tool ## Run the backend with Air hot reload
	APP_ENV="$${APP_ENV-development}" exec ./bin/tools/air -c .air.toml

dev-tool:
	mkdir -p bin/tools
	go build -mod=readonly -o bin/tools/air github.com/air-verse/air

web-build: ## Build embedded CSS and copy the local HTMX distribution
	npm --prefix internal/transport/web run build

web-watch: ## Watch web assets in the foreground
	npm --prefix internal/transport/web run watch

generate: ## Generate API bindings, templates and embedded assets
	go tool validate ../contract/openapi.yaml
	go tool oapi-codegen -config oapi-codegen.yaml ../contract/openapi.yaml
	go tool templ generate -path $(TEMPL_ROOT)
	+$(MAKE) web-build

generate-check: ## Check server generated artifacts for drift
	+cd .. && bash scripts/generate-check.sh server "$(MAKE)"

build: generate ## Generate prerequisites and compile the backend
	+$(MAKE) build-current

build-current:
	mkdir -p bin
	CGO_ENABLED=1 go build -mod=readonly -trimpath -o bin/mobius ./cmd/mobius

lint: ## Run Go vet
	CGO_ENABLED=1 go vet -mod=readonly ./...

fmt: ## Format Go and templ source
	gofmt -w $(GO_SOURCES)
	@set -e; for source in $(TEMPL_SOURCES); do go tool templ fmt "$$source"; done

fmt-check: ## Check formatting without changing files
	@files=$$(gofmt -l $(GO_SOURCES)) || exit $$?; \
	if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi
	@set -eu; temp=$$(mktemp); trap 'rm -f "$$temp"' EXIT; \
	for source in $(TEMPL_SOURCES); do \
		go tool templ fmt -stdout "$$source" > "$$temp"; \
		diff -u "$$source" "$$temp"; \
	done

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
