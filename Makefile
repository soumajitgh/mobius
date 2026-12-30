.DEFAULT_GOAL := help
SHELL := /bin/sh

.NOTPARALLEL:

.PHONY: help doctor setup hooks clean \
	dev-backend dev-compose dev-web dev-mobile dev-android dev-ios \
	build build-backend build-web build-mobile backend-image sandbox-base sandbox-base-pull sandbox-base-version harness-catalog \
	docs-setup docs docs-build docs-preview \
	fmt fmt-check lint typecheck generate generate-check check server-check \
	migrate-up migrate-status migrate-down

help: ## Show available commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-20s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

doctor: ## Verify required tools and report optional tooling
	bash scripts/doctor.sh

setup: doctor ## Install locked dependencies and create missing local env files
	+$(MAKE) -C apps/server setup
	pnpm install --frozen-lockfile
	+$(MAKE) docs-setup
	@for path in .env apps/server/.env apps/mobile/.env; do \
		if [ ! -e "$$path" ] && [ ! -L "$$path" ]; then \
			(set -C; cat "$$path.example" > "$$path") || exit $$?; \
		fi; \
	done
	+$(MAKE) hooks

hooks: ## Install the Lefthook commit message hook pinned in tools/go.mod
	cd tools && go build -mod=readonly -o bin/lefthook github.com/evilmartians/lefthook/v2
	tools/bin/lefthook install

dev-backend: export MOBIUS_DATA_DIR ?= $(CURDIR)/.mobius

dev-backend: ## Run the Go API server with Air hot reload
	+$(MAKE) -C apps/server dev

dev-compose: ## Run the API server and sandbox runner with Compose Watch
	docker compose up --build --watch

dev-web: ## Start the React web dashboard dev server
	pnpm --filter @mobius/web dev

dev-mobile: ## Start Expo Metro in the foreground
	+$(MAKE) -C apps/mobile dev

dev-android: ## Start Expo and open Android
	+$(MAKE) -C apps/mobile android

dev-ios: ## Start Expo and open the iOS Simulator
	+$(MAKE) -C apps/mobile ios

build: build-backend build-web build-mobile ## Build the Go API binary, web SPA, and Expo JS bundles

build-backend: ## Compile the Go API server
	+$(MAKE) -C apps/server build

build-web: ## Build @mobius/api and the React web app
	pnpm --filter @mobius/api build
	pnpm --filter @mobius/web build

build-mobile: ## Export Android and iOS JavaScript and assets
	+$(MAKE) -C apps/mobile build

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

docs-setup: ## Install locked website dependencies
	npm --prefix website ci

docs: ## Start the Docusaurus website, including docs and the API reference
	npm --prefix website run dev

docs-build: ## Typecheck and build the static website, failing on broken links
	npm --prefix website run typecheck
	npm --prefix website run build

docs-preview: ## Serve the built website locally
	npm --prefix website run preview

lint: ## Run Go vet and workspace ESLint checks
	+$(MAKE) -C apps/server lint
	pnpm run lint

typecheck: ## Run TypeScript checks across workspace packages and apps
	pnpm run typecheck

fmt: ## Apply Go and workspace formatting
	+$(MAKE) -C apps/server fmt
	pnpm run fmt

fmt-check: ## Check Go and workspace formatting
	+$(MAKE) -C apps/server fmt-check
	pnpm run fmt:check

generate: ## Regenerate Go, @mobius/api, and mobile OpenAPI bindings
	+$(MAKE) -C apps/server generate
	pnpm --filter @mobius/api generate
	+$(MAKE) -C apps/mobile generate

generate-check: ## Regenerate artifacts and fail on missing, untracked or stale files
	+bash scripts/generate-check.sh all "$(MAKE)"

server-check: ## Check server generation, formatting, vet and build
	+$(MAKE) -C apps/server check

.PHONY: architecture-check
architecture-check: ## Check server and mobile import boundaries
	cd apps/server && go test ./internal/app/architecture_test.go -run '^TestImportBoundaries$$'
	cd apps/mobile && node --test tests/architecture.test.mjs

check: architecture-check generate-check test docs-build ## Verify generation, server, web, mobile and documentation
	+$(MAKE) -C apps/server verify
	pnpm --filter @mobius/api fmt:check lint typecheck build
	pnpm --filter @mobius/web fmt:check lint typecheck build
	cd apps/mobile && node --test tests/*.test.mjs
	+$(MAKE) -C apps/mobile fmt-check lint typecheck doctor build

migrate-up: ## Apply pending SQL migrations to the Compose database
migrate-status: ## Show SQL migration status for the Compose database
migrate-down: ## Roll back the latest SQL migration on the Compose database
migrate-up migrate-status migrate-down:
	@running=$$(docker compose ps --status running -q server) || exit $$?; \
	if [ -n "$$running" ]; then echo 'Stop the Compose server before running database migrations.' >&2; exit 1; fi
	docker compose build server
	docker compose run --rm --no-deps --entrypoint /mobius-migrate server $(@:migrate-%=%)

clean: ## Remove binaries, bundle exports, coverage and documentation output
	+$(MAKE) -C apps/server clean
	pnpm run clean
	rm -rf website/build website/.docusaurus website/docs/reference

.PHONY: test test-integration test-sandbox test-browser vuln
test: ## Run Go tests with the race detector
	cd apps/server && CGO_ENABLED=1 go test -race ./...

test-integration: ## Run the SQLite identity integration tests
	cd apps/server && CGO_ENABLED=1 go test -race -count=1 ./migrations ./internal/platform/database ./internal/modules/identity/sqlite ./internal/app

test-sandbox: sandbox-base ## Run sandbox lifecycle and harness install tests against Docker
	cd apps/server && MOBIUS_TEST_DOCKER=1 go test -race -count=1 -v ./internal/runtime/sandbox ./internal/modules/harness

test-browser: sandbox-base ## Run the session browser tests inside the sandbox image
	mkdir -p apps/server/bin/browser-test/state && chmod 0777 apps/server/bin/browser-test/state
	cd apps/server && GOOS=linux GOARCH=$$(docker info --format '{{.Architecture}}' | sed 's/x86_64/amd64/;s/aarch64/arm64/') \
		CGO_ENABLED=0 go test -c -o bin/browser-test/browser.test ./internal/runtime/runner/browser
	@set -e; for user in 10001:10001 501:20; do \
		echo "Testing browser as $$user"; \
		docker run --rm --user "$$user" --cap-drop ALL --security-opt no-new-privileges \
			--memory 4g --memory-swap 4g --pids-limit 512 -e MOBIUS_TEST_BROWSER=1 -e HOME=/workspace \
			-v "$(CURDIR)/apps/server/bin/browser-test/state:/var/lib/mobius-session" \
			-v "$(CURDIR)/apps/server/bin/browser-test:/t:ro" \
			--entrypoint /t/browser.test $(SANDBOX_BASE_IMAGE) -test.v -test.timeout 180s; \
	done

vuln: ## Check server dependencies against the Go vulnerability database
	cd apps/server && go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...
