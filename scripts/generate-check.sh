#!/usr/bin/env bash
set -euo pipefail

scope=$1
shift
admin=server/internal/admin
outputs=(server/internal/api/generated.go "$admin"/assets/{app.css,htmx.min.js,htmx.LICENSE,tailwind.LICENSE,basecoat.LICENSE})
shopt -s nullglob
for source in "$admin"/*.templ; do
  outputs+=("${source%.templ}_templ.go")
done
for output in "$admin"/*_templ.go; do
  if [[ ! -f "${output%_templ.go}.templ" ]]; then
    printf 'Generated template has no source: %s\n' "$output" >&2
    exit 1
  fi
done
target=(-C server generate)
if [[ "$scope" == all ]]; then
  outputs+=(mobile/src/core/api/generated.ts)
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
