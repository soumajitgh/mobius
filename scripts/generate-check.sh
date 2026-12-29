#!/usr/bin/env bash
set -euo pipefail

scope=$1
shift
web=server/internal/transport/web
outputs=(server/internal/transport/api/generated.go "$web"/assets/css/app.css
  "$web"/assets/vendor/zxcvbn.js "$web"/assets/zxcvbn.LICENSE
  "$web"/assets/vendor/{htmx,alpine,uplot,gsap}.min.js "$web"/assets/fonts/{geist,geist-mono}.woff2
  "$web"/assets/{htmx,alpine,uplot,tailwind,basecoat,geist,geist-mono}.LICENSE "$web"/assets/logos/*.svg)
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
