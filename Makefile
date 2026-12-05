.DEFAULT_GOAL := help
SHELL := /bin/sh

.NOTPARALLEL:

.PHONY: help doctor setup clean \
	dev dev-backend dev-compose dev-mobile dev-android dev-ios web-watch \
	build build-backend build-mobile backend-image \
	docs-setup docs docs-build docs-preview \
	fmt fmt-check lint typecheck generate generate-check check server-check \
	infra-up migrate-up migrate-status migrate-down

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

dev: ## Start the backend and interactive Expo Metro together
	+$(MAKE) -C server dev-tool
	bash scripts/dev.sh

dev-backend: ## Run the Go server with Air hot reload
	+$(MAKE) -C server dev

dev-compose: infra-up ## Run the Go server and PostgreSQL with Compose Watch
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

check: generate-check test-race docs-build ## Verify generation, server, mobile and documentation
	+$(MAKE) -C server verify
	+$(MAKE) -C mobile fmt-check lint typecheck doctor build

infra-up: ## Start PostgreSQL and wait for it to accept connections
	docker compose up -d db
	docker compose exec -T db sh -ec 'attempts=0; \
		until pg_isready -q -t 1 -h 127.0.0.1 -U "$$POSTGRES_USER" -d "$$POSTGRES_DB"; do \
			attempts=$$((attempts + 1)); \
			if [ "$$attempts" -ge 60 ]; then echo "PostgreSQL did not become ready" >&2; exit 1; fi; \
			sleep 1; \
		done'

migrate-up: ## Apply pending SQL migrations to the Compose database
migrate-status: ## Show SQL migration status for the Compose database
migrate-down: ## Roll back the latest SQL migration on the Compose database
migrate-up migrate-status migrate-down: infra-up
	docker compose build server
	docker compose run --rm --no-deps --entrypoint /mobius-migrate server $(@:migrate-%=%)

clean: ## Remove binaries, bundle exports, coverage and documentation output
	+$(MAKE) -C server clean
	+$(MAKE) -C mobile clean
	rm -rf docs/.vitepress/cache docs/.vitepress/dist

.PHONY: runner build-runner test-runner build-sandbox build-sandbox-opencode test-sandbox-opencode test test-race coverage coverage-integration \
	test-integration test-sandbox-integration test-sandbox-security sandbox-image test-sandbox-docker vuln

runner: ## Run the local Runner on loopback
build-runner: ## Build the Runner executable
test-runner: ## Run Runner configuration, lifecycle, HTTP and client tests
build-sandbox: ## Build the shared Docker sandbox base image
build-sandbox-opencode: ## Build the OpenCode sandbox image
test-sandbox-opencode: ## Verify OpenCode ACP in Docker with a local model fixture

test: ## Run the standard Go test suite
test-race: ## Run the standard Go test suite with the race detector
coverage: ## Report backend and sandbox unit test coverage
coverage-integration: ## Report combined sandbox unit and Docker integration coverage
test-integration: ## Run the Docker sandbox and existing identity integration tests
test-sandbox-integration: ## Run the Docker sandbox integration suite
test-sandbox-security: ## Run the Docker sandbox security and resource checks

runner build-runner test-runner build-sandbox build-sandbox-opencode test-sandbox-opencode test test-race coverage coverage-integration test-integration test-sandbox-integration test-sandbox-security:
	+$(MAKE) -C server $@

sandbox-image: build-sandbox
test-sandbox-docker: test-sandbox-integration

vuln: ## Check server dependencies against the Go vulnerability database
	cd server && go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...
