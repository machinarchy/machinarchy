#!/usr/bin/env bash
# End-to-end smoke test of the managed API through the CLI.
#
# Starts bin/machinarchy-monolith on a throwaway SQLite database, signs in as
# the bootstrap owner, and drives the CLI: secret, Access Profile, host
# add/tag/remove, host groups, schedules, an import, a bound run (expected to
# fail: the endpoint is closed),
# operation listing, and the legacy-route 404. Build first with `make build`.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
work=$(mktemp -d)
chmod 700 "$work"
port=${SMOKE_PORT:-18080}
api="http://127.0.0.1:${port}"
server_pid=""
cleanup() {
	if [[ -n $server_pid ]]; then
		kill "$server_pid" 2>/dev/null || true
	fi
	rm -rf "$work"
}
trap cleanup EXIT

fail() { echo "smoke: FAIL: $*" >&2; [[ -f $work/server.log ]] && tail -20 "$work/server.log" >&2; exit 1; }
step() { echo "smoke: $*"; }
# matches PATTERN COMMAND...: the command succeeds and its output matches. Not a
# pipe: grep -q stops at the first match, and under pipefail the command's
# SIGPIPE (141) would then fail a check that passed.
matches() {
	local pattern=$1 out
	shift
	out=$("$@") || return
	grep -q -- "$pattern" <<<"$out"
}

MACHINARCHY_ENVIRONMENT=development MACHINARCHY_LISTEN_ADDR="127.0.0.1:${port}" \
	MACHINARCHY_DATABASE_PATH="$work/data/machinarchy.db" \
	MACHINARCHY_OPERATOR_TOKEN=smoke-operator-token-0123456789abcdef0123 \
	MACHINARCHY_ENCRYPTION_SECRET=smoke-encryption-secret-0123456789abcdef \
	MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=smoke-owner-secret-phrase \
	MACHINARCHY_SSH_ALLOW_LOOPBACK=true MACHINARCHY_SSH_ALLOWED_PORTS=1,2,3 \
	MACHINARCHY_EXECUTION_ENABLED=true MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS=uptime \
	MACHINARCHY_RATE_LIMIT_BURST=200 \
	"$root/bin/machinarchy-monolith" >"$work/server.log" 2>&1 &
server_pid=$!
for _ in $(seq 1 60); do curl -sf "$api/healthz/ready" >/dev/null && break; sleep 0.5; done
curl -sf "$api/healthz/ready" >/dev/null || fail "server did not become ready"

token=$(curl -sf "$api/api/auth/login" -H 'Content-Type: application/json' \
	-d '{"username":"admin","password":"smoke-owner-secret-phrase"}' | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])') ||
	fail "login"
export XDG_CONFIG_HOME="$work"
cli() { "$root/bin/machinarchy" --config "$work/cli.yaml" "$@"; }
printf '%s' "smoke-owner-secret-phrase" | cli login "$api" --name smoke --email admin --password-stdin --no-stay-signed-in >/dev/null

step "secret and Access Profile"
# -o json: the default output is a line for people, not data for scripts.
secret=$(printf 'not-a-real-password' | cli secret create smoke --value-stdin -o json)
secret_id=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["id"])' <<<"$secret")
curl -sf "$api/api/v1/managed/access-profiles" -H "Authorization: Bearer $token" -H 'Content-Type: application/json' \
	-d "{\"name\":\"deploy\",\"spec\":{\"connectorKind\":\"ssh\",\"username\":\"deploy\",\"authenticationMethod\":\"password\",\"credential\":{\"id\":\"$secret_id\",\"version\":1},\"enabled\":true}}" >/dev/null ||
	fail "create Access Profile"
matches deploy cli access || fail "access list"

step "hosts"
cli hosts add web-01 127.0.0.1:1 --access deploy --tag tier=web --wait 0 --no-input -q >/dev/null || fail "add host"
cli hosts add db-01 127.0.0.1:2 --access deploy --tag tier=db --wait 0 --no-input -q >/dev/null || fail "add second host"
[[ $(cli hosts -l tier=web -q | wc -l) -eq 1 ]] || fail "selector"
cli hosts tag web-01 canary=yes >/dev/null || fail "tag host"
matches '"canary": "yes"' cli hosts show web-01 -o json || fail "tag not stored"
if cli hosts add web-01 127.0.0.1:3 --access deploy --wait 0 --no-input >/dev/null 2>&1; then fail "duplicate host accepted"; fi

step "operations"
if cli run --on tier=web --yes --timeout 5s -- uptime >"$work/run.txt" 2>&1; then fail "run against a closed port succeeded"; fi
grep -q 'web-01' "$work/run.txt" || fail "run output: $(cat "$work/run.txt")"
matches 'web-01\|uptime' cli run || fail "run list"

step "host groups"
cli hosts groups create web --tagged tier=web >/dev/null || fail "create group"
cli hosts groups create front --include web >/dev/null || fail "create nested group"
matches '"name": "front"' cli hosts groups show front -o json || fail "show group"
[[ $(cli hosts --group front -q) == web-01 ]] || fail "list by group"
cli run --group front --dry-run -- uptime >"$work/group.txt" 2>&1 || fail "group preview: $(cat "$work/group.txt")"
grep -q 'web-01' "$work/group.txt" || fail "group targets: $(cat "$work/group.txt")"
if grep -q 'db-01' "$work/group.txt"; then fail "group preview includes db-01"; fi
if cli run --group front --yes --timeout 5s -- uptime >"$work/group.txt" 2>&1; then fail "group run against a closed port succeeded"; fi
grep -q 'web-01' "$work/group.txt" || fail "group run output: $(cat "$work/group.txt")"
if cli hosts groups delete web --yes >/dev/null 2>&1; then fail "deleted an included group"; fi
cli hosts groups delete front --yes >/dev/null || fail "delete group"

step "schedules"
# A yearly timetable, so nothing fires while the smoke test runs.
cli schedules create yearly --cron '0 3 1 1 *' --on tier=web --max-targets 2 --yes -- uptime >/dev/null 2>&1 || fail "create rule schedule"
cli schedules create kept --cron '0 3 1 1 *' --on db-01 --yes -- uptime >/dev/null 2>&1 || fail "create host schedule"
matches 'worked out every time, at most 2' cli schedules show yearly || fail "show rule schedule"
matches 'db-01' cli schedules show kept || fail "show host schedule"
cli schedules update yearly --max-targets 3 --yes >/dev/null 2>&1 || fail "update schedule"
cli schedules disable kept >/dev/null || fail "disable schedule"
cli schedules enable kept --yes >/dev/null 2>&1 || fail "enable schedule"
[[ $(cli schedules -q | tr '\n' ' ') == "kept yearly " ]] || fail "schedule list"
cli schedules delete kept --yes >/dev/null || fail "delete host schedule"
cli schedules delete yearly --yes >/dev/null || fail "delete rule schedule"

step "import"
mkdir -p "$work/shop/conf"
printf 'worker_processes 2;\n' >"$work/shop/conf/nginx.conf"
cat >"$work/shop/shop.yaml" <<'YAML'
name: shop
envs: [{name: staging}]
hosts:
  - {name: web-02, address: "127.0.0.1:3", env: staging, access: deploy, tags: {tier: web}}
templates:
  - {name: disk-space, program: df, args: [-h]}
configs:
  - name: nginx
    items:
      - {id: conf, type: file, spec: {path: /etc/nginx/nginx.conf, contentFile: conf/nginx.conf, mode: "0644"}}
assignments:
  - {name: web-nginx, config: nginx, env: staging, targets: tier=web, maxTargets: 10}
YAML
code=0; cli import "$work/shop/shop.yaml" --dry-run --fail-on-changes >"$work/import.txt" 2>&1 || code=$?
[[ $code == 8 ]] || fail "import --dry-run --fail-on-changes returned $code: $(cat "$work/import.txt")"
grep -q 'new      host        web-02' "$work/import.txt" || fail "import list: $(cat "$work/import.txt")"
cli import "$work/shop/shop.yaml" --yes >"$work/import.txt" 2>&1 || fail "import: $(cat "$work/import.txt")"
grep -q 'Saved shop, number 1' "$work/import.txt" || fail "import: $(cat "$work/import.txt")"
grep -q 'hosts prepare --for web-nginx --access ENTRY' "$work/import.txt" || fail "import says nothing about what is left: $(cat "$work/import.txt")"
cli import "$work/shop/shop.yaml" --dry-run --fail-on-changes >/dev/null 2>&1 || fail "the same file again changes something"
cli export shop >"$work/exported.yaml" 2>/dev/null || fail "export"
cli import "$work/exported.yaml" --dry-run --fail-on-changes >"$work/import.txt" 2>&1 || fail "the exported file changes something: $(cat "$work/import.txt")"
cli export shop --dir "$work/folder" >/dev/null 2>&1 || fail "export --dir"
cmp "$work/folder/nginx/nginx.conf" "$work/shop/conf/nginx.conf" || fail "export --dir: the normal file differs"
cli import "$work/folder/shop.yaml" --dry-run --fail-on-changes >"$work/import.txt" 2>&1 || fail "the exported folder changes something: $(cat "$work/import.txt")"
printf 'worker_processes 4;\n' >"$work/shop/conf/nginx.conf"
matches '+     worker_processes 4;\|+ .*worker_processes 4;' cli import "$work/shop/shop.yaml" --dry-run || fail "changed line not shown"
matches 'web-nginx' cli imports show shop || fail "imports show"
code=0; sed 's/address:/adddress:/' "$work/shop/shop.yaml" >"$work/shop/wrong.yaml"; cli import "$work/shop/wrong.yaml" --yes >"$work/import.txt" 2>&1 || code=$?
if [[ $code != 2 ]] || ! grep -q 'Did you mean "address"' "$work/import.txt"; then
  fail "mistake answered with $code: $(cat "$work/import.txt")"
fi
cli assignments delete web-nginx --confirm web-nginx >/dev/null 2>&1 || cli assignments delete web-nginx --yes >/dev/null || fail "delete assignment"
cli hosts remove web-02 --env staging --confirm web-02 >/dev/null || fail "remove imported host"

step "remove and legacy routes"
cli hosts remove db-01 --confirm db-01 >/dev/null || fail "remove host"
[[ $(cli hosts -q | wc -l) -eq 1 ]] || fail "host count after delete"
code=$(curl -s -o /dev/null -w '%{http_code}' "$api/api/v1/hosts" -H "Authorization: Bearer $token")
[[ $code == 404 ]] || fail "legacy /api/v1/hosts returned $code"

echo "smoke: OK"
