.DEFAULT_GOAL := help
SHELL := /bin/sh

.NOTPARALLEL:

.PHONY: help doctor setup hooks clean \
	dev-backend dev-compose dev-mobile dev-android dev-ios web-watch \
	build build-backend build-mobile backend-image sandbox-base sandbox-base-pull sandbox-base-version harness-catalog \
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
	+$(MAKE) hooks

hooks: ## Install the Lefthook commit message hook pinned in tools/go.mod
	cd tools && go build -mod=readonly -o bin/lefthook github.com/evilmartians/lefthook/v2
	tools/bin/lefthook install

dev-backend: export MOBIUS_DATA_DIR ?= $(CURDIR)/.mobius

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

# Bump SANDBOX_BASE_VERSION only for changes the server cannot run against;
# keep it equal to sandbox.BaseImageTag in server/internal/runtime/sandbox/config.go.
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

.PHONY: architecture-check
architecture-check: ## Check server and mobile import boundaries
	cd server && go test ./internal/app/architecture_test.go -run '^TestImportBoundaries$$'
	cd mobile && node --test tests/architecture.test.mjs

check: architecture-check generate-check test docs-build ## Verify generation, server, mobile and documentation
	+$(MAKE) -C server verify
	cd mobile && node --test tests/*.test.mjs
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
	rm -rf website/build website/.docusaurus website/docs/reference

.PHONY: test test-integration test-sandbox test-browser vuln
test: ## Run Go tests with the race detector
	cd server && CGO_ENABLED=1 go test -race ./...

test-integration: ## Run the SQLite identity integration tests
	cd server && CGO_ENABLED=1 go test -race -count=1 ./migrations ./internal/platform/database ./internal/modules/identity/sqlite ./internal/app

test-sandbox: sandbox-base ## Run sandbox lifecycle and harness install tests against Docker
	cd server && MOBIUS_TEST_DOCKER=1 go test -race -count=1 -v ./internal/runtime/sandbox ./internal/modules/harness

test-browser: sandbox-base ## Run the session browser tests inside the sandbox image
	mkdir -p server/bin/browser-test/state && chmod 0777 server/bin/browser-test/state
	cd server && GOOS=linux GOARCH=$$(docker info --format '{{.Architecture}}' | sed 's/x86_64/amd64/;s/aarch64/arm64/') \
		CGO_ENABLED=0 go test -c -o bin/browser-test/browser.test ./internal/runtime/runner/browser
	@set -e; for user in 10001:10001 501:20; do \
		echo "Testing browser as $$user"; \
		docker run --rm --user "$$user" --cap-drop ALL --security-opt no-new-privileges \
			--memory 4g --memory-swap 4g --pids-limit 512 -e MOBIUS_TEST_BROWSER=1 -e HOME=/workspace \
			-v "$(CURDIR)/server/bin/browser-test/state:/var/lib/mobius-session" \
			-v "$(CURDIR)/server/bin/browser-test:/t:ro" \
			--entrypoint /t/browser.test $(SANDBOX_BASE_IMAGE) -test.v -test.timeout 180s; \
	done

vuln: ## Check server dependencies against the Go vulnerability database
	cd server && go run golang.org/x/vuln/cmd/govulncheck@v1.8.0 ./...
