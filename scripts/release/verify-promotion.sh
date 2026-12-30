#!/usr/bin/env bash
# Check that a stable release can reuse the artifacts of a beta: the beta commit
# must be an ancestor of the release commit, and nothing that goes into the
# component's build may differ between them except the changelog and version
# fields, which the Release Please pull request changes.
#
#   verify-promotion.sh server|mobile BETA_REF RELEASE_REF
set -euo pipefail

component=${1:?usage: verify-promotion.sh server|mobile BETA_REF RELEASE_REF}
beta=${2:?missing beta ref}
release=${3:?missing release ref}

case "$component" in
  server)
    manifest_path="apps/server"
    # The image embeds the web dashboard, built from apps/web and packages.
    inputs=(apps/server apps/web packages package.json pnpm-lock.yaml pnpm-workspace.yaml
      infra/docker/server .dockerignore)
    ;;
  mobile)
    manifest_path="apps/mobile"
    inputs=(apps/mobile package.json pnpm-lock.yaml pnpm-workspace.yaml)
    ;;
  *) printf 'Unknown component: %s\n' "$component" >&2; exit 2 ;;
esac

if ! git merge-base --is-ancestor "$beta" "$release"; then
  printf '%s is not an ancestor of %s. Cut a new beta from main.\n' "$beta" "$release" >&2
  exit 1
fi

# Version fields Release Please rewrites, by file.
version_filter() {
  case "$1" in
    apps/mobile/package.json) echo 'del(.version)' ;;
    apps/mobile/app.json) echo 'del(.expo.version)' ;;
  esac
}

failed=0
while IFS= read -r file; do
  [[ "$file" == "$manifest_path/CHANGELOG.md" ]] && continue
  filter=$(version_filter "$file")
  if [[ -n "$filter" ]] &&
    diff -q <(git show "$beta:$file" | jq -S "$filter") <(git show "$release:$file" | jq -S "$filter") >/dev/null; then
    continue
  fi
  printf 'Changed since the beta: %s\n' "$file" >&2
  failed=1
done < <(git diff --name-only "$beta" "$release" -- "${inputs[@]}")

if ((failed)); then
  printf 'The stable release would differ from %s. Cut a new beta from main and test it first.\n' "$beta" >&2
fi
exit "$failed"
