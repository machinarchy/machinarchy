#!/usr/bin/env bash
# Runs the store contract tests against a throwaway PostgreSQL container.
# Usage: bash scripts/db/test-postgres.sh [go test packages and flags...]
# Requires only Docker (pg_dump and pg_restore run inside the container). Set POSTGRES_IMAGE to test another server version.
set -euo pipefail

image="${POSTGRES_IMAGE:-postgres:16-alpine}"
password="$(head -c 16 /dev/urandom | od -An -tx1 | tr -d ' \n')"
container="machinarchy-test-pg-$$"

bindir="$(mktemp -d)"
cleanup() {
  docker rm -f "$container" >/dev/null 2>&1 || true
  rm -rf "$bindir"
}
trap cleanup EXIT

docker run -d --name "$container" \
  -e POSTGRES_PASSWORD="$password" \
  -p 127.0.0.1::5432 \
  "$image" >/dev/null

port="$(docker port "$container" 5432/tcp | head -n1 | awk -F: '{print $NF}')"

for _ in $(seq 1 60); do
  if docker exec "$container" pg_isready -U postgres >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 1
done
if [ "${ready:-0}" != 1 ]; then
  echo "PostgreSQL did not become ready in time" >&2
  exit 1
fi

# pg_dump and pg_restore must match the server's major version, so run the
# container's own copies: no PostgreSQL client is needed on the host. The
# wrappers pass stdin and stdout through and point the URL at the server's
# port inside the container. Set MACHINARCHY_TEST_PG_BIN_DIR to use host tools.
if [ -z "${MACHINARCHY_TEST_PG_BIN_DIR:-}" ]; then
  for tool in pg_dump pg_restore; do
    {
      echo '#!/usr/bin/env bash'
      echo 'args=()'
      echo "for arg in \"\$@\"; do args+=(\"\${arg//127.0.0.1:${port}/127.0.0.1:5432}\"); done"
      echo "exec docker exec -i \"${container}\" ${tool} \"\${args[@]}\""
    } >"$bindir/$tool"
    chmod 755 "$bindir/$tool"
  done
  export MACHINARCHY_TEST_PG_BIN_DIR="$bindir"
fi

export MACHINARCHY_TEST_POSTGRES_URL="postgres://postgres:${password}@127.0.0.1:${port}/postgres?sslmode=disable"
export MACHINARCHY_REQUIRE_POSTGRES_TESTS=1

if [ "$#" -eq 0 ]; then
  set -- ./internal/store/... -count=1
fi
go test "$@"
