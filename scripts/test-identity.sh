#!/usr/bin/env bash
set -euo pipefail
# Private socket-only cluster. Never connect to an operator's database.
cluster=$(mktemp -d /tmp/mobius-pg.XXXXXX)
cleanup() {
  pg_ctl -D "$cluster/data" -m immediate stop >/dev/null 2>&1 || true
  rm -rf -- "$cluster"
}
trap cleanup EXIT
initdb -D "$cluster/data" --auth-local=trust >/dev/null
pg_ctl -D "$cluster/data" -l "$cluster/log" -o "-k $cluster -c listen_addresses=''" -w start >/dev/null
cd server
MOBIUS_TEST_SOCKET="$cluster" go test -count=1 -race ./internal/identity/postgres
