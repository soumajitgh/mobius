#!/usr/bin/env bash
set -euo pipefail

scope=$1
shift
outputs=(apps/server/internal/transport/api/generated.go)
target=(-C apps/server generate)
if [[ "$scope" == all ]]; then
  outputs+=(packages/api/src/generated.ts apps/mobile/src/core/api/generated.ts)
  target=(generate)
fi
snapshot=$(mktemp -d "${TMPDIR:-/tmp}/mobius-generate.XXXXXX")
trap 'rm -rf -- "$snapshot"' EXIT
failed=0
for output in "${outputs[@]}"; do
  if ! git ls-files --error-unmatch -- "$output" >/dev/null 2>&1 || [[ ! -f "$output" ]]; then
    printf 'Missing or untracked generated file: %s\n' "$output" >&2
    failed=1
    continue
  fi
  mkdir -p "$snapshot/$(dirname "$output")"
  cp "$output" "$snapshot/$output"
done

# Recursive Make is passed by the caller to preserve its jobserver flags.
"$@" "${target[@]}"
for output in "${outputs[@]}"; do
  if [[ -f "$snapshot/$output" ]] && ! diff -u "$snapshot/$output" "$output"; then
    printf 'Generated file drift: %s\n' "$output" >&2
    failed=1
  fi
done
exit "$failed"
