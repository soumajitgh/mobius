#!/usr/bin/env bash
# Print the next beta of a component as GitHub Actions outputs:
#   version  the version its open Release Please pull request proposes, such as 0.2.0
#   beta     the next beta number for that version
#   tag      the tag the beta will get, such as server-v0.2.0-beta.1
#   sha      the checked-out commit, which must have passed CI
#
# Run from a full clone of main with tags. Needs GH_TOKEN and GITHUB_REPOSITORY.
set -euo pipefail

component=${1:?usage: next-beta.sh server|mobile}
case "$component" in
  # The server embeds the web dashboard, so its component covers the repository root.
  server) manifest_path="." ;;
  mobile) manifest_path="apps/mobile" ;;
  *) printf 'Unknown component: %s\n' "$component" >&2; exit 2 ;;
esac

fail() {
  printf '%s\n' "$*" >&2
  exit 1
}

branch="release-please--branches--main--components--$component"
pr=$(gh pr list --repo "$GITHUB_REPOSITORY" --head "$branch" --base main --state open \
  --json number --jq '.[0].number // empty')
[[ -n "$pr" ]] || fail "No open Release Please pull request for $component, so there is nothing to release. Merge a releasable change to it first."

git fetch --quiet --no-tags --depth=1 origin "$branch"
version=$(git show FETCH_HEAD:.release-please-manifest.json | jq -r --arg path "$manifest_path" '.[$path] // empty')
[[ -n "$version" ]] || fail "Release pull request #$pr does not set a $component version in .release-please-manifest.json."
if git rev-parse --quiet --verify "refs/tags/$component-v$version" >/dev/null; then
  fail "$component-v$version is already released. Wait for Release Please to update pull request #$pr."
fi

last=$(git tag --list "$component-v$version-beta.*" | sed 's/.*-beta\.//' | sort -n | tail -n 1)
beta=$((${last:-0} + 1))
sha=$(git rev-parse HEAD)

passed=$(gh api "repos/$GITHUB_REPOSITORY/commits/$sha/check-runs?check_name=CI%20passed&filter=latest" \
  --jq '[.check_runs[] | select(.conclusion == "success")] | length')
((passed > 0)) || fail "CI has not passed on $sha. Wait for the CI workflow on main, then run this again."

printf 'version=%s\nbeta=%s\ntag=%s\nsha=%s\n' "$version" "$beta" "$component-v$version-beta.$beta" "$sha"
