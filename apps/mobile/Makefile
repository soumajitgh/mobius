.DEFAULT_GOAL := dev
SHELL := /bin/sh

ifneq ($(filter setup generate fmt clean,$(MAKECMDGOALS)),)
.NOTPARALLEL:
endif

.PHONY: setup dev android ios build build-android build-ios lint typecheck test fmt fmt-check doctor generate clean

setup:
	pnpm install --frozen-lockfile

dev:
	pnpm run dev

android:
	pnpm run android

ios:
	pnpm run ios

build:
	+$(MAKE) build-android
	+$(MAKE) build-ios

build-android:
	CI=1 pnpm run build:android

build-ios:
	CI=1 pnpm run build:ios

lint:
	pnpm run lint

typecheck:
	pnpm run typecheck

test:
	pnpm run test

fmt:
	pnpm run fmt

fmt-check:
	pnpm run fmt:check

doctor:
	CI=1 pnpm run doctor

generate:
	pnpm run generate

clean:
	pnpm run clean
