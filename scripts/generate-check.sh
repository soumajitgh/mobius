#!/usr/bin/env bash
set -euo pipefail

scope=$1
shift
web=server/internal/web
outputs=(server/internal/api/generated.go "$web"/assets/{app.css,htmx.min.js,htmx.LICENSE,alpine.min.js,tailwind.LICENSE,basecoat.LICENSE,geist.woff2,geist-mono.woff2,geist.LICENSE,geist-mono.LICENSE})
while IFS= read -r -d '' file; do
  case "$file" in
    *.templ) outputs+=("${file%.templ}_templ.go") ;;
    *_templ.go)
      if [[ ! -f "${file%_templ.go}.templ" ]]; then
        printf 'Generated template has no source: %s\n' "$file" >&2
        exit 1
      fi
      ;;
  esac
done < <(find "$web" -path "$web/node_modules" -prune -o -type f \( -name '*.templ' -o -name '*_templ.go' \) -print0)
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
