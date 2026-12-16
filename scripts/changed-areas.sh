#!/usr/bin/env bash
# Print which CI areas a change touches, as GitHub Actions outputs (server=true ...).
# CI skips the jobs of untouched areas to save runner minutes.
#
#   changed-areas.sh BASE HEAD
#
# Every area counts as changed when BASE is empty, all zeros or unknown, such as
# the first push of a branch.
set -euo pipefail

base=${1-}
head=${2:?usage: changed-areas.sh BASE HEAD}
areas=(server mobile docs)

# Changes that affect every area.
shared='^(Makefile|\.nvmrc|contract/.*|scripts/changed-areas\.sh|\.github/workflows/ci\.yml)$'
declare -A patterns=(
  [server]='^(server/.*|infra/docker/server/.*|\.go-version|scripts/generate-check\.sh|mobile/src/core/api/generated\.ts)$'
  [mobile]='^mobile/.*$'
  [docs]='^website/.*$'
)

if [[ -z "$base" || "$base" =~ ^0+$ ]] || ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  files=$'Makefile'
else
  files=$(git diff --name-only "$base...$head")
fi

for area in "${areas[@]}"; do
  if grep -Eq -e "$shared" -e "${patterns[$area]}" <<<"$files"; then
    echo "$area=true"
  else
    echo "$area=false"
  fi
done
