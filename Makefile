.DEFAULT_GOAL := help
SHELL := /bin/sh

.NOTPARALLEL:

.PHONY: help doctor setup clean \
	dev dev-backend dev-compose dev-mobile dev-android dev-ios web-watch \
	build build-backend build-mobile backend-image runner-image \
	docs-setup docs docs-build docs-preview \
	fmt fmt-check lint typecheck generate generate-check check server-check \
	migrate-up migrate-status migrate-down

help: ## Show available commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

doctor: ## Verify required tools and report optional tooling
	bash scripts/doctor.sh

setup: doctor ## Install locked dependencies and create missing local env files
	+$(MAKE) -C server setup
	+$(MAKE) -C mobile setup
	+$(MAKE) docs-setup
	@for path in .env server/.env mobile/.env; do \
		if [ ! -e "$$path" ] && [ ! -L "$$path" ]; then \
			(set -C; cat "$$path.example" > "$$path") || exit $$?; \
		fi; \
	done

dev dev-backend: export MOBIUS_DATA_DIR ?= $(CURDIR)/.mobius

dev: ## Start the backend and interactive Expo Metro together
	+$(MAKE) -C server dev-tool
	bash scripts/dev.sh

dev-backend: ## Run the Go server with Air hot reload
	+$(MAKE) -C server dev

dev-compose: ## Run the server and sandbox runner with Compose Watch
	docker compose up --build --watch

dev-mobile: ## Start Expo Metro in the foreground
	+$(MAKE) -C mobile dev

dev-android: ## Start Expo and open Android
	+$(MAKE) -C mobile android

dev-ios: ## Start Expo and open the iOS Simulator
	+$(MAKE) -C mobile ios

web-watch: ## Watch embedded dashboard assets in the foreground
	+$(MAKE) -C server web-watch

build: build-backend build-mobile ## Build the Go binary and both Expo JS bundles

build-backend: ## Compile the Go server
	+$(MAKE) -C server build

build-mobile: ## Export Android and iOS JavaScript and assets
	+$(MAKE) -C mobile build

backend-image: ## Build the local server container image
	+$(MAKE) -C server image

runner-image: ## Build the local sandbox runner container image
	docker build -f server/internal/runner/Dockerfile -t mobius-runner:local .

docs-setup: ## Install locked documentation dependencies
	npm --prefix docs ci

docs: ## Start the VitePress documentation server
	npm --prefix docs run dev

docs-build: ## Build the static documentation site and check its links
	npm --prefix docs run build

docs-preview: ## Serve the built documentation site locally
	npm --prefix docs run preview

lint: ## Run Go vet and Expo ESLint
	+$(MAKE) -C server lint
	+$(MAKE) -C mobile lint

typecheck: ## Run the mobile TypeScript compiler without emitting files
	+$(MAKE) -C mobile typecheck

fmt: ## Apply Go, templ and mobile formatting
	+$(MAKE) -C server fmt
	+$(MAKE) -C mobile fmt

fmt-check: ## Check Go and mobile formatting
	+$(MAKE) -C server fmt-check
	+$(MAKE) -C mobile fmt-check

generate: ## Regenerate server artifacts and mobile OpenAPI bindings
	+$(MAKE) -C server generate
	+$(MAKE) -C mobile generate

generate-check: ## Regenerate artifacts and fail on missing, untracked or stale files
	+bash scripts/generate-check.sh all "$(MAKE)"

server-check: ## Check server generation, formatting, vet and build
	+$(MAKE) -C server check

check: generate-check test docs-build ## Verify generation, server, mobile and documentation
	+$(MAKE) -C server verify
	+$(MAKE) -C mobile fmt-check lint typecheck doctor build

migrate-up: ## Apply pending SQL migrations to the Compose database
migrate-status: ## Show SQL migration status for the Compose database
migrate-down: ## Roll back the latest SQL migration on the Compose database
migrate-up migrate-status migrate-down:
	@running=$$(docker compose ps --status running -q server) || exit $$?; \
	if [ -n "$$running" ]; then echo 'Stop the Compose server before running database migrations.' >&2; exit 1; fi
	docker compose build server
	docker compose run --rm --no-deps --entrypoint /mobius-migrate server $(@:migrate-%=%)

clean: ## Remove binaries, bundle exports, coverage and documentation output
	+$(MAKE) -C server clean
	+$(MAKE) -C mobile clean
	rm -rf docs/.vitepress/cache docs/.vitepress/dist

.PHONY: test test-integration test-sandbox vuln
test: ## Run Go tests with the race detector
	cd server && CGO_ENABLED=1 go test -race ./...

test-integration: ## Run the SQLite identity integration tests
	cd server && CGO_ENABLED=1 go test -race -count=1 ./internal/database ./internal/identity/sqlite ./internal/app

test-sandbox: ## Run sandbox lifecycle tests against Docker
	cd server && MOBIUS_TEST_DOCKER=1 go test -race -count=1 -v ./internal/sandbox

vuln: ## Check server dependencies against the Go vulnerability database
	cd server && go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...

.PHONY: environment-base test-environment
environment-base: ## Build the trusted Environment Agent base and record its local image ID and runner checksum
	docker build -f docker/base/Dockerfile -t mobius/base:v1 .
	@set -eu; mkdir -p server/bin; id=$$(docker image inspect -f '{{.Id}}' mobius/base:v1); \
	 c=$$(docker create "$$id"); d=$$(mktemp -d); trap 'docker rm "$$c" >/dev/null; rm -rf "$$d"' EXIT; \
	 docker cp "$$c":/mobius-runner "$$d/runner"; sum=$$(shasum -a 256 "$$d/runner" | cut -d' ' -f1); \
	 printf '%s %s\n' "$$id" "$$sum" >server/bin/environment-base.tmp; mv server/bin/environment-base.tmp server/bin/environment-base

test-environment: environment-base ## Exercise the environment lifecycle against local Docker
	cd server && MOBIUS_TEST_ENVIRONMENT=1 go test -race -count=1 -v ./internal/agent/environment/...
