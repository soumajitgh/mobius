#!/usr/bin/env bash
set -u

failed=0
require() {
  if command -v "$1" >/dev/null 2>&1; then
    printf '  %s: %s\n' "$1" "$(command -v "$1")"
  else
    printf '  %s: missing\n' "$1" >&2
    failed=1
  fi
}
check_version() {
  if [[ "$2" != "$3" ]]; then
    printf '  %s: need %s, found %s\n' "$1" "$2" "${3:-unavailable}" >&2
    failed=1
  else
    printf '  %s: %s\n' "$1" "$3"
  fi
}

printf 'Required tools\n'
for tool in git make go node pnpm npm bash curl; do
  require "$tool"
done
if [[ "$(make --version 2>/dev/null)" != 'GNU Make '* ]]; then
  printf '  GNU Make is required\n' >&2
  failed=1
fi
go_version=$(GOTOOLCHAIN=local go version 2>/dev/null)
go_version=${go_version#go version }
check_version Go "go$(cat .go-version)" "${go_version%% *}"
read -r -a compiler <<< "$(GOTOOLCHAIN=local go env CC 2>/dev/null)"
if (( ${#compiler[@]} == 0 )) || ! printf 'int main(void) { return 0; }\n' | "${compiler[@]}" -x c -fsyntax-only - 2>/dev/null; then
  printf '  A working C compiler is required for SQLite.\n' >&2
  failed=1
else
  printf '  C compiler: %s\n' "${compiler[*]}"
fi
if ! command -v docker >/dev/null 2>&1; then
  printf '  docker: missing (project sandboxes require Docker Engine)\n' >&2
  failed=1
elif ! docker_version=$(docker info --format '{{.ServerVersion}}' 2>/dev/null); then
  printf '  Docker daemon is unavailable. Start Docker; the server needs it at startup.\n' >&2
  failed=1
else
  printf '  Docker Engine: %s\n' "$docker_version"
fi
check_version Node "v$(cat .nvmrc)" "$(node --version 2>/dev/null)"
expected_pnpm=$(node -p "require('./package.json').packageManager.replace(/^pnpm@/, '')" 2>/dev/null)
check_version pnpm "$expected_pnpm" "$(pnpm --version 2>/dev/null)"

printf '\nOptional tools\n'
if docker compose version >/dev/null 2>&1; then
  docker compose version
else
  printf '  Docker Compose is unavailable\n'
fi
if command -v adb >/dev/null 2>&1; then
  printf '  Android adb: %s\n' "$(command -v adb)"
else
  printf '  Android adb is unavailable\n'
fi
if [[ "$(uname -s)" == Darwin ]] && xcrun --find simctl >/dev/null 2>&1; then
  printf '  iOS simctl: %s\n' "$(xcrun --find simctl)"
else
  printf '  iOS Simulator is unavailable\n'
fi
exit "$failed"
