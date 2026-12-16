#!/usr/bin/env bash
# Check commit subjects against Conventional Commits. Release Please builds
# versions and changelogs from them, so a subject it cannot parse is lost.
#
#   check-commits.sh --message-file FILE   one message (Lefthook commit-msg hook); merges pass
#   check-commits.sh BASE HEAD             every non-merge commit in BASE..HEAD (CI)
set -euo pipefail

types='feat|fix|perf|refactor|docs|test|build|ci|chore|style|revert'
pattern="^($types)(\([a-z0-9][a-z0-9._/-]*\))?!?: [^ ].*"
failed=0

check() {
  local subject=$1 label=$2
  if [[ ! $subject =~ $pattern ]]; then
    printf '%s: not a Conventional Commit subject: %s\n' "$label" "$subject" >&2
    failed=1
  fi
}

if [[ ${1-} == --message-file ]]; then
  subject=$(grep -v '^#' "$2" | head -n 1)
  # Let local fixup and squash commits through; CI rejects them before merge.
  if [[ $subject =~ ^(fixup|squash|amend)!\  ]]; then
    exit 0
  fi
  # Merge commits keep Git's message; CI skips them too.
  if git rev-parse --quiet --verify MERGE_HEAD >/dev/null 2>&1; then
    exit 0
  fi
  check "$subject" 'commit message'
elif [[ $# -eq 2 ]]; then
  while IFS=' ' read -r sha subject; do
    check "$subject" "${sha:0:12}"
  done < <(git log --no-merges --format='%H %s' "$1..$2")
else
  printf 'usage: %s --message-file FILE | BASE HEAD\n' "$0" >&2
  exit 2
fi

if ((failed)); then
  printf 'Use type(scope): summary, with type one of: %s\n' "${types//|/, }" >&2
fi
exit "$failed"
