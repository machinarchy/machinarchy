#!/usr/bin/env bash
# Tries point-in-time recovery once and measures it (docs/operator/maintenance.md,
# "Point-in-time recovery"). In throwaway containers: PostgreSQL with WAL
# archiving, a Machinarchy server that writes all the time, a base backup taken
# meanwhile, a mistake, and then the loss of the database. It recovers twice from
# the base backup and the archive: to the moment before the mistake, and to the
# end of the archive.
#
# Usage: make build-monolith && bash scripts/db/pitr-exercise.sh
# Needs Docker, curl, openssl and python3. Settings:
#   PITR_FILL_MB          MiB of other data written before, and again after the
#                         base backup, so that copy and replay take a while (100)
#   PITR_ARCHIVE_TIMEOUT  archive_timeout of PostgreSQL in seconds (10)
#   POSTGRES_IMAGE        server version (postgres:16-alpine)
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
image=${POSTGRES_IMAGE:-postgres:16-alpine}
fill=${PITR_FILL_MB:-100}
archive_timeout=${PITR_ARCHIVE_TIMEOUT:-10}
port=${PITR_PORT:-18095}
api="http://127.0.0.1:${port}"
name="machinarchy-pitr-$$"
work=$(mktemp -d)
chmod 700 "$work"
server_pid=""
writer_pid=""

cleanup() {
	touch "$work/stop"
	[[ -z $writer_pid ]] || wait "$writer_pid" 2>/dev/null || true
	[[ -z $server_pid ]] || kill "$server_pid" 2>/dev/null || true
	docker rm -f "$name-old" "$name-moment" "$name-latest" >/dev/null 2>&1 || true
	docker volume rm -f "$name-data" "$name-store" "$name-moment" "$name-latest" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

step() { echo "pitr: $*"; }
fail() {
	echo "pitr: FAIL: $*" >&2
	[[ ! -f $work/server.log ]] || tail -5 "$work/server.log" >&2
	exit 1
}
clock() { python3 -c 'import time; print("%.2f" % time.time())'; }
since() { python3 -c 'import sys, time; print("%.1f s" % (time.time() - float(sys.argv[1])))' "$1"; }
json() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }
random() { openssl rand -hex 24; }

[[ -x $root/bin/machinarchy-monolith ]] || fail "build first: make build-monolith"

export PGPASSWORD_EXERCISE MACHINARCHY_OPERATOR_TOKEN MACHINARCHY_ENCRYPTION_SECRET MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD
PGPASSWORD_EXERCISE=$(random)
MACHINARCHY_OPERATOR_TOKEN=$(random)
MACHINARCHY_ENCRYPTION_SECRET=$(random)
MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=$(random)

# sql CONTAINER QUERY prints the unadorned result.
sql() { docker exec "$1" psql -X -U postgres -d machinarchy -v ON_ERROR_STOP=1 -Atc "$2"; }

# until_sql CONTAINER QUERY WANT SECONDS waits for an answer.
until_sql() {
	local deadline=$((SECONDS + $4))
	until [[ $(sql "$1" "$2" 2>/dev/null) == "$3" ]]; do
		((SECONDS < deadline)) || { docker logs --tail 8 "$1" >&2; fail "$1 did not answer '$3' to: $2"; }
		sleep 0.2
	done
}

# start_server CONTAINER starts the monolith on that database and waits until it is ready.
start_server() {
	local pg
	pg=$(docker port "$1" 5432/tcp | head -n1 | awk -F: '{print $NF}')
	MACHINARCHY_ENVIRONMENT=development MACHINARCHY_LISTEN_ADDR="127.0.0.1:${port}" \
		MACHINARCHY_DATABASE_ENGINE=postgres \
		MACHINARCHY_DATABASE_URL="postgres://postgres:${PGPASSWORD_EXERCISE}@127.0.0.1:${pg}/machinarchy?sslmode=disable" \
		MACHINARCHY_RATE_LIMIT_RPS=1000 MACHINARCHY_RATE_LIMIT_BURST=2000 \
		"$root/bin/machinarchy-monolith" >>"$work/server.log" 2>&1 &
	server_pid=$!
	for _ in $(seq 1 300); do
		curl -sf "$api/healthz/ready" >/dev/null && break
		kill -0 "$server_pid" 2>/dev/null || fail "the server stopped"
		sleep 0.2
	done
	curl -sf "$api/healthz/ready" >/dev/null || fail "the server is not ready"
	kill -0 "$server_pid" 2>/dev/null || fail "another process answers on port $port"
}

stop_server() {
	kill -9 "$server_pid" 2>/dev/null || true
	wait "$server_pid" 2>/dev/null || true
	server_pid=""
}

# request PATH [CURL OPTIONS]: the token goes to curl on a file descriptor.
request() { curl -sS --fail-with-body --max-time 10 "$api$1" -H @<(printf 'Authorization: Bearer %s' "$token") "${@:2}"; }
login() {
	token=$(printf '{"username":"admin","password":"%s"}' "$MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD" |
		curl -sf "$api/api/auth/login" -H 'Content-Type: application/json' -d @- | json 'd["token"]') || fail "login"
}
create() { request /api/v1/environments -H 'Content-Type: application/json' -d "{\"name\":\"$1\"}" >/dev/null 2>&1; }

# The writer creates one environment after the other, each with an audit event,
# and notes when the server confirmed it.
start_writer() {
	rm -f "$work/stop"
	(
		n=$(wc -l <"$work/written")
		while [[ ! -e $work/stop ]]; do
			n=$((n + 1))
			if create "$(printf 'w%06d' "$n")"; then echo "$(clock) $n" >>"$work/written"; else sleep 0.2; n=$((n - 1)); fi
		done
	) &
	writer_pid=$!
}
stop_writer() {
	touch "$work/stop"
	wait "$writer_pid" 2>/dev/null || true
	writer_pid=""
}
written() { wc -l <"$work/written" | tr -d ' '; }

fill_data() {
	sql "$1" "INSERT INTO pitr_filler.data SELECT pg_read_binary_file('/dev/urandom', 0, 1048576) FROM generate_series(1, $fill)" >/dev/null
}

: >"$work/written"
step "PostgreSQL ($image) with WAL archiving, archive_timeout ${archive_timeout} s"
# The archive and the base backup are on another volume than the database.
docker run --rm -v "$name-store:/store" "$image" install -d -o postgres -g postgres -m 700 /store/wal /store/base
docker run -d --name "$name-old" -e POSTGRES_PASSWORD="$PGPASSWORD_EXERCISE" -e POSTGRES_DB=machinarchy \
	-p 127.0.0.1::5432 -v "$name-data:/var/lib/postgresql/data" -v "$name-store:/store" "$image" \
	-c wal_level=replica -c archive_mode=on -c archive_timeout="$archive_timeout" \
	-c archive_command='test ! -f /store/wal/%f && cp %p /store/wal/%f.part && sync /store/wal/%f.part && mv /store/wal/%f.part /store/wal/%f' >/dev/null
for _ in $(seq 1 300); do
	# The image first runs a server without TCP to set itself up.
	docker exec "$name-old" pg_isready -q -h 127.0.0.1 -U postgres -d machinarchy && break
	sleep 0.2
done
start_server "$name-old"
login
sql "$name-old" "CREATE SCHEMA pitr_filler; CREATE TABLE pitr_filler.data (body bytea)" >/dev/null
fill_data "$name-old"

step "base backup while the server writes"
start_writer
sleep 2
before=$(written)
started=$(clock)
docker exec -u postgres "$name-old" pg_basebackup -D /store/base/data -X stream --checkpoint=fast
took=$(since "$started")
during=$(($(written) - before))
((during > 0)) || fail "nothing was written during the base backup"
size=$(docker exec "$name-old" du -sm /store/base/data | cut -f1)
step "  base backup: $took, $size MiB, $during changes written meanwhile"
fill_data "$name-old"
sleep 2

# The moment to go back to. The writer stops for it, so that the state then is
# known exactly: the audit events, their last hash, and the changes.
stop_writer
want_events=$(sql "$name-old" "SELECT count(*) || ' ' || (SELECT hash FROM audit_events ORDER BY id DESC LIMIT 1) FROM audit_events")
want_written=$(written)
sleep 1
moment=$(sql "$name-old" "SELECT clock_timestamp()")
sleep 1
step "the mistake: every environment is renamed after $moment"
create after-the-moment || fail "write after the moment"
sql "$name-old" "UPDATE environments SET name = 'wrong-' || id WHERE name LIKE 'w0%'" >/dev/null
start_writer
sleep $((archive_timeout * 2 + 5))

step "the database is lost"
docker kill "$name-old" >/dev/null
lost_at=$(clock)
stop_server
stop_writer
last=$(written)
docker rm "$name-old" >/dev/null
docker volume rm "$name-data" >/dev/null
segments=$(docker run --rm -v "$name-store:/store:ro" "$image" sh -c 'ls /store/wal | grep -Ec "^[0-9A-F]{24}$"')

# recover NAME [SETTING...] restores the base backup into a new server.
recover() {
	local target=$1 container="$name-$1" begun setting
	shift
	local options=()
	for setting in "$@"; do options+=(-c "$setting"); done
	begun=$(clock)
	docker run --rm -v "$name-store:/store:ro" -v "$container:/new" "$image" \
		sh -c 'cp -a /store/base/data/. /new/ && touch /new/recovery.signal && chown -R postgres:postgres /new && chmod 700 /new'
	step "  copy of the base backup: $(since "$begun")"
	started=$(clock)
	docker run -d --name "$container" -p 127.0.0.1::5432 -v "$container:/var/lib/postgresql/data" -v "$name-store:/store:ro" "$image" \
		-c restore_command='cp /store/wal/%f %p' -c recovery_target_action=promote -c archive_mode=off ${options[@]+"${options[@]}"} >/dev/null
	until_sql "$container" "SELECT pg_is_in_recovery()" f 1800
	step "  start and WAL replay ($target): $(since "$started")"
	recovery_started=$begun
}

verify() {
	login
	started=$(clock)
	answer=$(request /api/v1/audit/verify)
	[[ $(json 'd["valid"]' <<<"$answer") == True ]] || fail "audit verify: $answer"
	step "  audit verify: valid, $(json 'd["events"]' <<<"$answer") events, $(since "$started")"
}

step "recovery to $moment ($segments WAL segments in the archive)"
recover moment recovery_target_time="$moment"
got=$(sql "$name-moment" "SELECT count(*) || ' ' || (SELECT hash FROM audit_events ORDER BY id DESC LIMIT 1) FROM audit_events")
[[ $got == "$want_events" ]] || fail "audit events and last hash are '$got', were '$want_events'"
got=$(sql "$name-moment" "SELECT count(*) FROM environments WHERE name LIKE 'w0%'")
[[ $got == "$want_written" ]] || fail "$got changes are there, want $want_written"
got=$(sql "$name-moment" "SELECT count(*) FROM environments WHERE name = 'after-the-moment' OR name LIKE 'wrong-%'")
[[ $got == 0 ]] || fail "$got changes from after the moment are there"
start_server "$name-moment"
step "  from the start of the recovery until the server is ready: $(since "$recovery_started")"
step "  all $want_written changes until then are there, none from after it; the last audit hash is the same"
verify
create after-the-recovery || fail "the recovered server does not write"
verify
stop_server
docker rm -f "$name-moment" >/dev/null

step "recovery to the end of the archive"
recover latest
found=$(sql "$name-latest" "SELECT coalesce(max(substr(name, 2)::int), 0) FROM environments WHERE name ~ '^w[0-9]+$'")
((found > want_written)) || fail "nothing from after the moment was recovered"
start_server "$name-latest"
step "  from the start of the recovery until the server is ready: $(since "$recovery_started")"
verify
stop_server
python3 - "$work/written" "$found" "$last" "$lost_at" <<'P'
import sys
times = {int(n): float(at) for at, n in (line.split() for line in open(sys.argv[1]))}
found, last, lost = int(sys.argv[2]), int(sys.argv[3]), float(sys.argv[4])
print("pitr:   lost: %d of %d confirmed changes, the last %.1f s before the loss" % (last - found, last, lost - times[found]))
P
step "passed"
