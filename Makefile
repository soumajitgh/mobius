.DEFAULT_GOAL := help
SHELL := /bin/sh

.NOTPARALLEL:

.PHONY: help doctor setup hooks clean \
	dev dev-server dev-compose dev-web dev-mobile dev-android dev-ios \
	build build-backend build-release build-web build-mobile backend-image sandbox-base sandbox-base-pull sandbox-base-version harness-catalog \
	docs docs-build docs-preview \
	fmt fmt-check lint typecheck generate generate-check check server-check \
	migrate-up migrate-status migrate-down

help: ## Show available commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

doctor: ## Verify required tools and report optional tooling
	bash scripts/doctor.sh

setup: doctor ## Install locked dependencies, git hooks, and create .env when missing
	+$(MAKE) -C apps/server setup
	pnpm install --frozen-lockfile
	@if [ ! -e .env ] && [ ! -L .env ]; then (set -C; cat .env.example > .env); fi

hooks: ## Install the Lefthook commit message hook
	pnpm exec lefthook install

dev: export MOBIUS_SERVER_DATA_DIR ?= $(CURDIR)/.mobius
dev: export MOBIUS_SERVER_DEV_WEB_URL ?= http://localhost:5173

dev: ## Run the Go API server and React web dashboard together on one origin
	pnpm exec turbo run dev --filter=@mobius/server --filter=@mobius/web

dev-server: export MOBIUS_SERVER_DATA_DIR ?= $(CURDIR)/.mobius

dev-server: ## Run the Go API server with Air hot reload
	+$(MAKE) -C apps/server dev

dev-compose: ## Run the API server and sandbox runner with Compose Watch
	docker compose up --build --watch

dev-web: ## Start the React web dashboard dev server
	pnpm --filter @mobius/web dev

dev-mobile: ## Start Expo Metro in the foreground
	pnpm --filter @mobius/mobile dev

dev-android: ## Start Expo and open Android
	pnpm --filter @mobius/mobile android

dev-ios: ## Start Expo and open the iOS Simulator
	pnpm --filter @mobius/mobile ios

build: ## Build all apps and packages via Turborepo
	pnpm run build

build-backend: ## Compile the Go API server
	+$(MAKE) -C apps/server build

build-release: ## Compile the Go API server with the web dashboard embedded
	+$(MAKE) -C apps/server build-release

build-web: ## Build @mobius/api and the React web app
	pnpm --filter @mobius/web... build

build-mobile: ## Export Android and iOS JavaScript and assets
	CI=1 pnpm --filter @mobius/mobile build

backend-image: ## Build the local API server container image
	+$(MAKE) -C apps/server image

# Bump SANDBOX_BASE_VERSION only for changes the server cannot run against;
# keep it equal to sandbox.BaseImageTag in apps/server/internal/runtime/sandbox/config.go.
SANDBOX_BASE_VERSION ?= v1
SANDBOX_BASE_IMAGE ?= mobius/base:$(SANDBOX_BASE_VERSION)
SANDBOX_BASE_REGISTRY ?= ghcr.io/soumajitgh/mobius-base

sandbox-base: ## Build the official Mobius sandbox base image
	docker build -f infra/docker/sandbox/Dockerfile -t $(SANDBOX_BASE_IMAGE) .

sandbox-base-pull: ## Pull the published sandbox base image and tag it for the server
	docker pull $(SANDBOX_BASE_REGISTRY):$(SANDBOX_BASE_VERSION)
	docker tag $(SANDBOX_BASE_REGISTRY):$(SANDBOX_BASE_VERSION) $(SANDBOX_BASE_IMAGE)

sandbox-base-version: ## Print the sandbox base image version
	@echo $(SANDBOX_BASE_VERSION)

harness-catalog: ## Update the harness versions the sandbox image bundles
	node scripts/harness-catalog.mjs

docs: ## Start the Docusaurus docs site, including the API reference
	pnpm --filter @mobius/website dev

docs-build: ## Typecheck and build the static docs site, failing on broken links
	pnpm --filter @mobius/website typecheck
	pnpm --filter @mobius/website build

docs-preview: ## Serve the built docs site locally
	pnpm --filter @mobius/website preview

lint: ## Run Go vet and workspace ESLint checks via Turborepo
	pnpm run lint

typecheck: ## Run TypeScript checks across workspace packages and apps
	pnpm run typecheck

fmt: ## Apply Go and workspace formatting
	pnpm run fmt

fmt-check: ## Check Go and workspace formatting
	pnpm run fmt:check

generate: ## Export the OpenAPI contract and regenerate its TypeScript types
	pnpm run generate

generate-check: ## Regenerate artifacts and fail on missing, untracked or stale files
	+bash scripts/generate-check.sh all "$(MAKE)"

server-check: ## Check the exported contract, formatting, vet and build
	+$(MAKE) -C apps/server check

.PHONY: architecture-check
architecture-check: ## Check mobile import boundaries
	cd apps/mobile && node --test tests/architecture.test.mjs

check: architecture-check generate-check ## Verify generation, server, web, mobile and docs
	+$(MAKE) -C apps/server verify
	pnpm run fmt:check
	pnpm run lint
	pnpm run typecheck
	pnpm run test
	CI=1 pnpm --filter @mobius/mobile run doctor
	CI=1 pnpm run build

migrate-up: ## Apply pending SQL migrations to the Compose database
migrate-status: ## Show SQL migration status for the Compose database
migrate-down: ## Roll back the latest SQL migration on the Compose database
migrate-up migrate-status migrate-down:
	@running=$$(docker compose ps --status running -q server) || exit $$?; \
	if [ -n "$$running" ]; then echo 'Stop the Compose server before running database migrations.' >&2; exit 1; fi
	docker compose build server
	docker compose run --rm --no-deps --entrypoint /mobius-migrate server $(@:migrate-%=%)

clean: ## Remove binaries, bundle exports, coverage and documentation output
	pnpm run clean

.PHONY: test vuln
test: ## Run Go tests with the race detector
	cd apps/server && CGO_ENABLED=1 go test -race ./...

vuln: ## Check server dependencies against the Go vulnerability database
	cd apps/server && go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...
