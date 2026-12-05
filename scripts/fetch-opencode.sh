#!/usr/bin/env bash
set -euo pipefail

platform=$1
destination=$2
case "$platform" in
  linux/amd64) asset=linux-x64-baseline ;;
  linux/arm64) asset=linux-arm64 ;;
  *) echo "Unsupported OpenCode platform: $platform" >&2; exit 1 ;;
esac

mkdir -p "$destination"
if [[ ! -f "$destination/opencode.tar.gz" ]]; then
  archive=$(mktemp "$destination/.opencode.XXXXXX")
  trap 'rm -f "$archive"' EXIT
  curl --fail --location --silent --show-error --retry 2 --max-time 180 \
    "https://github.com/anomalyco/opencode/releases/download/v2.3.0/opencode-$asset.tar.gz" \
    -o "$archive"
  mv "$archive" "$destination/opencode.tar.gz"
fi
