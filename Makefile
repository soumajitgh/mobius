.DEFAULT_GOAL := help
SHELL := /bin/sh

.NOTPARALLEL:

.PHONY: help doctor setup dev dev-backend dev-mobile dev-android dev-ios \
	build build-backend build-mobile lint typecheck \
	fmt fmt-check generate generate-check check infra-up infra-down infra-logs infra-ps \
	backend-image clean web-build web-watch server-dev server-build server-generate \
	server-lint server-fmt server-check server-image

help: ## Show available commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

doctor: ## Verify required tools and report optional tooling
	bash scripts/doctor.sh

setup: doctor ## Install locked dependencies and create missing local env files
	+$(MAKE) -C server setup
	+$(MAKE) -C mobile setup
	@for path in .env server/.env mobile/.env; do \
		if [ ! -e "$$path" ] && [ ! -L "$$path" ]; then \
			(set -C; cat "$$path.example" > "$$path") || exit $$?; \
		fi; \
	done

dev: ## Start the backend and interactive Expo Metro together
	+$(MAKE) -C server dev-tool
	bash scripts/dev.sh

server-dev: dev-backend ## Alias for dev-backend

dev-backend: ## Run the Go server with Air hot reload
	+$(MAKE) -C server dev

dev-mobile: ## Start Expo Metro in the foreground
	+$(MAKE) -C mobile dev

dev-android: ## Start Expo and open Android
	+$(MAKE) -C mobile android

dev-ios: ## Start Expo and open the iOS Simulator
	+$(MAKE) -C mobile ios

build: build-backend build-mobile ## Build the Go binary and both Expo JS bundles

server-build: build-backend ## Alias for build-backend

build-backend: ## Compile the Go server
	+$(MAKE) -C server build

build-mobile: ## Export Android and iOS JavaScript and assets
	+$(MAKE) -C mobile build

server-lint: ## Run Go vet
	+$(MAKE) -C server lint

lint: server-lint ## Run Go vet and Expo ESLint
	+$(MAKE) -C mobile lint

typecheck: ## Run the mobile TypeScript compiler without emitting files
	+$(MAKE) -C mobile typecheck

server-fmt: ## Format server Go and templ source
	+$(MAKE) -C server fmt

fmt: server-fmt ## Apply Go, templ and mobile formatting
	+$(MAKE) -C mobile fmt

fmt-check: ## Check Go and mobile formatting
	+$(MAKE) -C server fmt-check
	+$(MAKE) -C mobile fmt-check

web-build: ## Build embedded web assets
	+$(MAKE) -C server web-build

web-watch: ## Watch web assets in the foreground
	+$(MAKE) -C server web-watch

server-generate: ## Generate Go API bindings, templ and web assets
	+$(MAKE) -C server generate

generate: server-generate ## Regenerate server artifacts and mobile OpenAPI bindings
	+$(MAKE) -C mobile generate

generate-check: ## Regenerate artifacts and fail on missing, untracked or stale files
	+bash scripts/generate-check.sh all "$(MAKE)"

server-check: ## Check server generation, formatting, vet and build
	+$(MAKE) -C server check

check: ## Verify generated artifacts, server, mobile and both builds
	+$(MAKE) generate-check
	+$(MAKE) -C server verify
	+$(MAKE) -C mobile fmt-check lint typecheck doctor build

infra-up: ## Start PostgreSQL and wait for it to become healthy
	docker compose up -d --wait --wait-timeout 60 db

infra-down: ## Stop local infrastructure and keep database data
	docker compose down

infra-logs: ## Follow PostgreSQL logs
	docker compose logs -f db

infra-ps: ## Show local infrastructure status
	docker compose ps

server-image: backend-image ## Alias for backend-image

backend-image: ## Build the local server container image
	+$(MAKE) -C server image

clean: ## Remove binaries, bundle exports and coverage
	+$(MAKE) -C server clean
	+$(MAKE) -C mobile clean
