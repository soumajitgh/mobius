.DEFAULT_GOAL := help
SHELL := /bin/sh
.NOTPARALLEL:

GO_SOURCES := $(shell find cmd internal migrations runner tests -name '*.go' ! -name generated.go ! -name '*_templ.go' -not -path '*/node_modules/*')
TEMPL_ROOT := internal/admin/templates
TEMPL_SOURCES := $(shell find $(TEMPL_ROOT) -name '*.templ')

.PHONY: help setup dev dev-tool web-build web-watch generate generate-check build build-current \
	lint fmt fmt-check check verify validate test test-race coverage image clean \
	runner build-runner test-runner build-sandbox build-sandbox-opencode test-sandbox-opencode test-integration test-sandbox-integration test-sandbox-security coverage-integration

SANDBOX_RUN ?= .
SANDBOX_TEST_IN_DOCKER ?= $(if $(filter Darwin,$(shell uname -s)),1,0)
SANDBOX_PACKAGES := ./internal/sandbox/... ./tests/...

help: ## Show server commands
	@awk 'BEGIN {FS = ":.*## "} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

setup: ## Download locked Go and web dependencies
	go mod download
	npm --prefix internal/admin ci

dev: dev-tool ## Run the backend with Air hot reload
	APP_ENV="$${APP_ENV-development}" exec ./bin/tools/air -c .air.toml

dev-tool:
	mkdir -p bin/tools
	go build -mod=readonly -o bin/tools/air github.com/air-verse/air

web-build: ## Build embedded CSS and copy the local HTMX distribution
	npm --prefix internal/admin run build

web-watch: ## Watch web assets in the foreground
	npm --prefix internal/admin run watch

generate: ## Generate API bindings, templates and embedded assets
	go tool validate ../api/openapi.yaml
	go tool oapi-codegen -config oapi-codegen.yaml ../api/openapi.yaml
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

verify: fmt-check validate lint build-runner
	+$(MAKE) build-current

validate:
	go mod verify
	go mod tidy -diff

test: ## Run the standard Go test suite
	CGO_ENABLED=1 go test ./...

test-race: ## Run the standard Go test suite with the race detector
	CGO_ENABLED=1 go test -race -count=1 ./...

coverage: ## Report backend and sandbox unit test coverage
	mkdir -p coverage
	CGO_ENABLED=1 go test -coverpkg=./cmd/...,./internal/...,./migrations/... -coverprofile=coverage/backend.out ./...
	go tool cover -func=coverage/backend.out > coverage/backend.txt
	tail -1 coverage/backend.txt
	go test -coverpkg=./internal/sandbox/... -coverprofile=coverage/sandbox-unit.out $(SANDBOX_PACKAGES)
	go tool cover -func=coverage/sandbox-unit.out

runner: ## Run the local Runner on loopback
	go run -mod=readonly ./cmd/runner

build-runner: ## Build the Runner executable
	mkdir -p bin
	go build -mod=readonly -trimpath -o bin/runner ./cmd/runner

test-runner: ## Run Runner configuration, lifecycle, HTTP and client tests
	go test -mod=readonly ./cmd/runner ./runner/...

build-sandbox: ## Build the shared Docker sandbox base image
	cd .. && docker --host "$${MOBIUS_DOCKER_HOST:-unix:///var/run/docker.sock}" build \
		--platform "$${MOBIUS_SANDBOX_PLATFORM:-linux/amd64}" \
		-t "$${MOBIUS_SANDBOX_BASE_IMAGE:-$${MOBIUS_SANDBOX_IMAGE:-mobius-sandbox:dev}}" -f infra/sandbox/base.Dockerfile .

build-sandbox-opencode: build-sandbox ## Extend the shared base with pinned OpenCode
	@set -eu; \
		platform="$${MOBIUS_SANDBOX_PLATFORM:-linux/amd64}"; \
		artifact="$(CURDIR)/bin/opencode-2.3.0/$${platform#linux/}"; \
		bash ../scripts/fetch-opencode.sh "$$platform" "$$artifact"; \
		cd .. && docker --host "$${MOBIUS_DOCKER_HOST:-unix:///var/run/docker.sock}" build \
		--platform "$$platform" --build-context opencode-release="$$artifact" \
		--build-arg MOBIUS_SANDBOX_BASE_IMAGE="$${MOBIUS_SANDBOX_BASE_IMAGE:-$${MOBIUS_SANDBOX_IMAGE:-mobius-sandbox:dev}}" \
		-t "$${MOBIUS_OPENCODE_SANDBOX_IMAGE:-mobius-sandbox-opencode:dev}" -f infra/sandbox/opencode.Dockerfile .

test-sandbox-opencode: ## Test actual OpenCode ACP with a loopback model in Docker
	mkdir -p bin
	@set -eu; \
		platform="$${MOBIUS_SANDBOX_PLATFORM:-linux/amd64}"; \
		host="$${MOBIUS_DOCKER_HOST:-unix:///var/run/docker.sock}"; \
		image="$${MOBIUS_OPENCODE_SANDBOX_IMAGE:-mobius-sandbox-opencode:dev}"; \
		binary="$(CURDIR)/bin/opencode-integration-$${platform#linux/}.test"; \
		CGO_ENABLED=0 GOOS=linux GOARCH="$${platform#linux/}" go test -mod=readonly -c -o "$$binary" ./runner; \
		state=$$(docker --host "$$host" volume create); \
		workspace=$$(docker --host "$$host" volume create); \
		trap 'docker --host "$$host" volume rm "$$workspace" "$$state" >/dev/null' EXIT; \
		for stage in initial replacement; do \
			docker --host "$$host" run --rm --init --network none \
				--cap-drop ALL --security-opt no-new-privileges=true --platform "$$platform" \
				-e MOBIUS_TEST_OPENCODE="$$stage" \
				--mount "type=volume,src=$$state,dst=/home/mobius" \
				--mount "type=volume,src=$$workspace,dst=/workspace" \
				--mount "type=bind,src=$$binary,dst=/opt/mobius/opencode-integration.test,readonly" \
				"$$image" /opt/mobius/opencode-integration.test -test.run '^TestOpenCodeDocker$$' -test.v -test.timeout=90s; \
		done

test-integration: test-sandbox-integration ## Run the Docker sandbox integration tests

test-sandbox-integration: ## Run the Docker sandbox integration suite
test-sandbox-security: ## Run the Docker sandbox security and resource checks
test-sandbox-security: SANDBOX_RUN = TestDocker(Security|NetworkIsolation|Ownership|ResourceEnforcement)
test-sandbox-integration test-sandbox-security:
	mkdir -p bin
	@platform="$${MOBIUS_SANDBOX_PLATFORM:-linux/amd64}"; \
		CGO_ENABLED=0 GOOS=linux GOARCH="$${platform#linux/}" go test -mod=readonly -c -o bin/runner-sandbox-integration.test ./runner
ifeq ($(SANDBOX_TEST_IN_DOCKER),1)
	@set -eu; \
		platform="$${MOBIUS_SANDBOX_PLATFORM:-linux/amd64}"; \
		image="$${MOBIUS_SANDBOX_IMAGE:-mobius-sandbox:dev}"; \
		caller="mobius-it-caller-$$(uuidgen | tr '[:upper:]' '[:lower:]')"; \
		storage="$$(mktemp -d "$(CURDIR)/bin/sandbox-storage.XXXXXX")"; \
		trap 'rmdir "$$storage"' EXIT; \
		CGO_ENABLED=0 GOOS=linux GOARCH="$${platform#linux/}" go test -tags=integration -c -o bin/sandbox-integration.test ./internal/sandbox/docker; \
		docker --host "$${MOBIUS_DOCKER_HOST:-unix:///var/run/docker.sock}" run --rm --platform "$$platform" \
			--name "$$caller" --user 0:0 -e MOBIUS_RUNNER_TEST_CALLER="$$caller" \
			-e MOBIUS_SANDBOX_TEST_STORAGE="$$storage" \
			-e MOBIUS_RUNNER_TEST_BINARY=/opt/mobius/runner-sandbox-integration.test \
			-e MOBIUS_SANDBOX_IMAGE="$$image" -e MOBIUS_SANDBOX_PLATFORM="$$platform" \
			--mount "type=bind,src=$${MOBIUS_DOCKER_TEST_SOCKET:-/var/run/docker.sock},dst=/var/run/docker.sock" \
			--mount "type=bind,src=$(CURDIR)/bin/sandbox-integration.test,dst=/opt/mobius/sandbox-integration.test,readonly" \
			--mount "type=bind,src=$(CURDIR)/bin/runner-sandbox-integration.test,dst=/opt/mobius/runner-sandbox-integration.test,readonly" \
			"$$image" /opt/mobius/sandbox-integration.test -test.v -test.count=1 -test.timeout=15m -test.run '$(SANDBOX_RUN)'
else
	MOBIUS_RUNNER_TEST_BINARY="$(CURDIR)/bin/runner-sandbox-integration.test" \
		go test -tags=integration -v -count=1 -timeout=15m -run '$(SANDBOX_RUN)' ./internal/sandbox/docker/...
endif

coverage-integration: ## Report combined sandbox unit and Docker integration coverage
	mkdir -p coverage
	go test -tags=integration -count=1 -timeout=15m -coverpkg=./internal/sandbox/... \
		-coverprofile=coverage/sandbox.out $(SANDBOX_PACKAGES)
	go tool cover -func=coverage/sandbox.out
	go tool cover -html=coverage/sandbox.out -o coverage/sandbox.html

image: ## Build the local backend container image
	cd .. && docker build -f server/Dockerfile -t mobius-backend:local .

clean: ## Remove compiled binaries, Air output and coverage
	rm -rf bin coverage coverage.out
