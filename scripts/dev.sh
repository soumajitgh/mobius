#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

backend_pid=
expo_pid=
watcher_pid=
cleanup() {
  local code=$?
  trap - EXIT
  trap '' INT TERM USR1
  # Send termination to both children before waiting for either.
  local pid
  for pid in "$watcher_pid" "$expo_pid" "$backend_pid"; do
    if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
      kill -TERM "$pid" 2>/dev/null || true
    fi
  done
  for pid in "$watcher_pid" "$expo_pid" "$backend_pid"; do
    if [[ -n "$pid" ]]; then
      wait "$pid" 2>/dev/null || true
    fi
  done
  exit "$code"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
backend_exited() {
  printf 'Backend supervisor exited while Expo was running.\n' >&2
  local code=0
  wait "$backend_pid" || code=$?
  exit "$((code == 0 ? 1 : code))"
}
trap backend_exited USR1

host=${HOST-127.0.0.1}
case "$host" in
  0.0.0.0) host=127.0.0.1 ;;
  ::) host='[::1]' ;;
  *:*) host="[$host]" ;;
esac
port=${PORT-8080}
readiness_url="http://$host:$port/readyz"
if curl --globoff --noproxy '*' -fsS --max-time 1 -- "$readiness_url" >/dev/null 2>&1; then
  printf 'A backend is already ready on the configured port. Choose a free PORT.\n' >&2
  exit 1
fi
(cd server && APP_ENV="${APP_ENV-development}" exec ./bin/tools/air -c .air.toml) &
backend_pid=$!

ready=
for ((attempt = 0; attempt < 120; attempt++)); do
  if ! kill -0 "$backend_pid" 2>/dev/null; then
    printf 'Backend exited before becoming ready.\n' >&2
    wait "$backend_pid"
    exit 1
  fi
  if curl --globoff --noproxy '*' -fsS --max-time 1 -- "$readiness_url" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.25
done
if [[ -z "$ready" ]]; then
  printf 'Backend did not become ready on /readyz. Check HOST and PORT.\n' >&2
  exit 1
fi

if [[ ! -x mobile/node_modules/.bin/expo ]]; then
  printf 'Expo is unavailable. Run make setup first.\n' >&2
  exit 1
fi

# Keep Expo in the terminal's foreground process group with its original stdin.
# Waiting asynchronously lets Bash handle signals addressed to the launcher.
(cd mobile && exec node ./node_modules/expo/bin/cli start) <&0 &
expo_pid=$!

# Bash 3.2 has no wait -n. Notify the launcher if the backend exits first.
launcher_pid=$$
(
  # Let the current sleep finish before exiting so it is reaped here.
  trap 'exit 0' TERM
  while kill -0 "$backend_pid" 2>/dev/null; do
    sleep 0.25
  done
  kill -USR1 "$launcher_pid"
) &
watcher_pid=$!
wait "$expo_pid"
