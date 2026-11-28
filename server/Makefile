.DEFAULT_GOAL := build
SHELL := /bin/sh

ifneq ($(filter setup generate fmt clean,$(MAKECMDGOALS)),)
.NOTPARALLEL:
endif

GO_SOURCES := $(shell find cmd internal -name '*.go' ! -name generated.go)

.PHONY: setup dev build test lint fmt fmt-check generate validate clean
setup:
	go mod download

dev: build
	./bin/mobius

build:
	mkdir -p bin
	go build -mod=readonly -trimpath -o bin/mobius ./cmd/mobius

test:
	go test -mod=readonly $(GO_TEST_FLAGS) ./...

lint:
	go vet -mod=readonly ./...

fmt:
	gofmt -w $(GO_SOURCES)

fmt-check:
	@files=$$(gofmt -l $(GO_SOURCES)) || exit $$?; \
	if [ -n "$$files" ]; then printf '%s\n' "$$files"; exit 1; fi

generate:
	go tool validate ../api/openapi.yaml
	go tool oapi-codegen -config oapi-codegen.yaml ../api/openapi.yaml

validate:
	go mod verify
	go mod tidy -diff

clean:
	rm -rf bin coverage
