.DEFAULT_GOAL := help
SHELL := /bin/sh

ifneq ($(filter setup generate generate-check check fmt clean,$(MAKECMDGOALS)),)
.NOTPARALLEL:
endif

.PHONY: help doctor setup dev dev-backend dev-mobile dev-android dev-ios \
	build build-backend build-mobile test test-backend test-mobile lint typecheck \
	fmt fmt-check generate generate-check check infra-up infra-down infra-logs infra-ps \
	backend-image clean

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

dev: build-backend ## Start the backend and interactive Expo Metro together
	bash scripts/dev.sh

dev-backend: ## Run the Go server in the foreground
	+$(MAKE) -C server dev

dev-mobile: ## Start Expo Metro in the foreground
	+$(MAKE) -C mobile dev

dev-android: ## Start Expo and open Android
	+$(MAKE) -C mobile android

dev-ios: ## Start Expo and open the iOS Simulator
	+$(MAKE) -C mobile ios

build: build-backend build-mobile ## Build the Go binary and both Expo JS bundles

build-backend: ## Compile the Go server
	+$(MAKE) -C server build

build-mobile: ## Export Android and iOS JavaScript and assets
	+$(MAKE) -C mobile build

test: test-backend test-mobile ## Run both unit test suites

test-backend: ## Run server unit tests
	+$(MAKE) -C server test

test-mobile: ## Run mobile unit tests
	+$(MAKE) -C mobile test

lint: ## Run Go vet and Expo ESLint
	+$(MAKE) -C server lint
	+$(MAKE) -C mobile lint

typecheck: ## Run the mobile TypeScript compiler without emitting files
	+$(MAKE) -C mobile typecheck

fmt: ## Apply Go and mobile formatting
	+$(MAKE) -C server fmt
	+$(MAKE) -C mobile fmt

fmt-check: ## Check Go and mobile formatting
	+$(MAKE) -C server fmt-check
	+$(MAKE) -C mobile fmt-check

generate: ## Regenerate both OpenAPI bindings
	+$(MAKE) -C server generate
	+$(MAKE) -C mobile generate

generate-check: ## Regenerate bindings and fail on missing, untracked or stale files
	+bash scripts/generate-check.sh "$(MAKE)"

check: ## Validate generated bindings, formatting, lint, types, tests and builds
	+$(MAKE) generate-check
	+$(MAKE) fmt-check
	+$(MAKE) lint
	+$(MAKE) typecheck
	+$(MAKE) test
	+$(MAKE) -C mobile doctor
	+$(MAKE) build

infra-up: ## Start PostgreSQL and wait for it to become healthy
	docker compose up -d --wait --wait-timeout 60 db

infra-down: ## Stop local infrastructure and keep database data
	docker compose down

infra-logs: ## Follow PostgreSQL logs
	docker compose logs -f db

infra-ps: ## Show local infrastructure status
	docker compose ps

backend-image: ## Build the local server container image
	docker build -t mobius-backend:local server

clean: ## Remove binaries, bundle exports and coverage
	+$(MAKE) -C server clean
	+$(MAKE) -C mobile clean
