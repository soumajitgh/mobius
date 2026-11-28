.DEFAULT_GOAL := dev
SHELL := /bin/sh

ifneq ($(filter setup generate fmt clean,$(MAKECMDGOALS)),)
.NOTPARALLEL:
endif

.PHONY: setup dev android ios build build-android build-ios test lint typecheck fmt fmt-check doctor generate clean

setup:
	npm ci

dev:
	npm start

android:
	npm run android

ios:
	npm run ios

build:
	+$(MAKE) build-android
	+$(MAKE) build-ios

build-android:
	CI=1 npm run build:android

build-ios:
	CI=1 npm run build:ios

test:
	CI=1 npm test

lint:
	npm run lint

typecheck:
	npm run typecheck

fmt:
	npm run fmt

fmt-check:
	npm run fmt:check

doctor:
	CI=1 npm run doctor

generate:
	npm run generate

clean:
	rm -rf dist coverage
