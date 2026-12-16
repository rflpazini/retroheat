#!/usr/bin/env bash
# Apply the library and hunt migrations to a throwaway Postgres and run their checks.
#
# Needs Docker. Starts postgres:<version> (the major version Supabase runs),
# applies stub.sql (the parts of Supabase the migrations rely on, its
# default privileges included), then 0009_library.sql and 0010_hunt.sql,
# then their checks, and removes the container. Nothing touches the real project.
#
# Usage: supabase/tests/run.sh [postgres-major-version]
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
version=${1:-17}
name=retroheat-sql-test-$$

docker run -d --rm --name "$name" -e POSTGRES_PASSWORD=test "postgres:$version-alpine" >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT

for _ in $(seq 1 60); do
  if docker exec "$name" pg_isready -U postgres -q 2>/dev/null; then break; fi
  sleep 1
done
# pg_isready answers while the entrypoint still restarts the server once.
sleep 2

run() { docker exec -i "$name" psql -U postgres -v ON_ERROR_STOP=1 -q -X "$@"; }

run < "$here/stub.sql"
run < "$here/../migrations/0009_library.sql"
run -t < "$here/0009_library_test.sql"
run < "$here/../migrations/0010_hunt.sql"
run -t < "$here/0010_hunt_test.sql"
