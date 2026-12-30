#!/usr/bin/env bash
# Benchmarks the control plane against local containers: the SSH fixtures
# (make ssh-servers-up) and one agent container.
#
# Starts bin/machinarchy-monolith on a throwaway database, registers the SSH
# fixtures and the agent, runs BenchmarkRealHosts and removes the monolith and
# the agent. The SSH fixtures are left running. Development only.
#
#   make bench-real-hosts
#
# Environment: BENCH_COPIES host records per SSH server (10), BENCH_TIME (20x),
# BENCH_PARALLEL Operations at once (8), BENCH_PORT (18090),
# BENCH_GRPC_PORT (18091), and
# MACHINARCHY_BENCH_DATABASE_URL to run on a disposable PostgreSQL database.
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
work=$(mktemp -d)
chmod 700 "$work"
port=${BENCH_PORT:-18090}
grpc_port=${BENCH_GRPC_PORT:-18091}
copies=${BENCH_COPIES:-10}
api="http://127.0.0.1:${port}"
ssh_dir="$root/data/.ssh"
user=${SSH_TEST_USER:-testuser}
compose=(docker compose -p machinarchy-bench -f "$root/deployments/testing/agent.docker-compose.yml")
server_pid=""
agent_up=""

cleanup() {
	if [[ -n $agent_up ]]; then
		"${compose[@]}" down -v >/dev/null 2>&1 || true
	fi
	if [[ -n $server_pid ]]; then
		if kill "$server_pid" 2>/dev/null; then
			wait "$server_pid" 2>/dev/null || true
		fi
	fi
	rm -rf "$work"
}
trap cleanup EXIT

fail() { echo "bench: FAIL: $*" >&2; [[ -f $work/server.log ]] && tail -20 "$work/server.log" >&2; exit 1; }
step() { echo "bench: $*"; }
random() { openssl rand -hex 24; }
json() { python3 -c "import json,sys; d=json.load(sys.stdin); print($1)"; }

[[ -x $root/bin/machinarchy-monolith && -x $root/bin/machinarchy ]] || fail "build first: make build"
[[ -f $ssh_dir/$user.password && -f $ssh_dir/test_id_ed25519 ]] || fail "start the fixtures first: make ssh-servers-up"
[[ $copies =~ ^[1-9][0-9]*$ && $copies -le 33 ]] || fail "BENCH_COPIES must be 1 to 33"

admin_password=$(random)
database=()
if [[ -n ${MACHINARCHY_BENCH_DATABASE_URL:-} ]]; then
	database=(MACHINARCHY_DATABASE_ENGINE=postgres MACHINARCHY_DATABASE_URL="$MACHINARCHY_BENCH_DATABASE_URL")
fi
openssl rand -base64 32 >"$work/signing.key"
chmod 600 "$work/signing.key"

step "starting the monolith"
env ${database[@]+"${database[@]}"} \
	MACHINARCHY_ENVIRONMENT=development MACHINARCHY_LISTEN_ADDR="127.0.0.1:${port}" \
	MACHINARCHY_DATABASE_PATH="$work/data/machinarchy.db" \
	MACHINARCHY_OPERATOR_TOKEN="$(random)" MACHINARCHY_ENCRYPTION_SECRET="$(random)" \
	MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD="$admin_password" \
	MACHINARCHY_SSH_ALLOW_LOOPBACK=true MACHINARCHY_SSH_ALLOWED_PORTS=2221,2222,2223 \
	MACHINARCHY_EXECUTION_ENABLED=true MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS=uptime \
	MACHINARCHY_AGENT_GATEWAY_ENABLED=true \
	MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT=true \
	MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR="127.0.0.1:${grpc_port}" \
	MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE="$work/signing.key" \
	RATE_LIMIT_RPS=1000 RATE_LIMIT_BURST=2000 \
	"$root/bin/machinarchy-monolith" >"$work/server.log" 2>&1 &
server_pid=$!
for _ in $(seq 1 60); do curl -sf "$api/healthz/ready" >/dev/null && break; sleep 0.5; done
curl -sf "$api/healthz/ready" >/dev/null || fail "server did not become ready"
kill -0 "$server_pid" 2>/dev/null || fail "another process answers on port $port"

token=$(printf '{"username":"admin","password":"%s"}' "$admin_password" |
	curl -sf "$api/api/auth/login" -H 'Content-Type: application/json' -d @- | json 'd["token"]') || fail "login"
# The token goes to curl on a file descriptor, not on the command line.
request() { curl -sS --fail-with-body "$api$1" -H @<(printf 'Authorization: Bearer %s' "$token") "${@:2}"; }
post() { request "$1" -H 'Content-Type: application/json' -d "$2"; }
export XDG_CONFIG_HOME="$work"
cli() { "$root/bin/machinarchy" --config "$work/cli.yaml" "$@"; }
printf '%s' "$admin_password" | cli login "$api" --name bench --email admin --password-stdin --no-stay-signed-in >/dev/null

step "secrets and Access Profiles"
password_secret=$(tr -d '\n' <"$ssh_dir/$user.password" | cli secret create bench-password --value-stdin -o json | json 'd["id"]')
key_secret=$(cli secret create bench-key --value-stdin -o json <"$ssh_dir/test_id_ed25519" | json 'd["id"]')
ssh_profile() { # name method secret
	post /api/v1/managed/access-profiles "{\"name\":\"$1\",\"spec\":{\"connectorKind\":\"ssh\",\"username\":\"$user\",\"authenticationMethod\":\"$2\",\"credential\":{\"id\":\"$3\",\"version\":1},\"enabled\":true}}" | json 'd["id"]'
}
password_profile=$(ssh_profile bench-password password "$password_secret")
key_profile=$(ssh_profile bench-key private-key "$key_secret")
agent_profile=$(post /api/v1/managed/access-profiles '{"name":"bench-agent","spec":{"connectorKind":"agent","enabled":true}}' | json 'd["id"]')

step "SSH hosts: $copies records per fixture"
for fixture in "password 2221 $password_profile" "key 2222 $key_profile" "hostcheck 2223 $password_profile"; do
	read -r name endpoint_port profile <<<"$fixture"
	trust=$(for key in "$ssh_dir/config/$name"/ssh_host_keys/*.pub; do ssh-keygen -lf "$key" | awk '{printf "\"%s\"\n", $2}'; done | paste -sd, -)
	[[ -n $trust ]] || fail "no host keys for the $name fixture"
	for i in $(seq 1 "$copies"); do
		post /api/v1/managed/hosts "{\"name\":\"ssh-$name-$i\",\"labels\":{\"bench\":\"ssh\"},\"spec\":{\"accessProfileId\":\"$profile\",\"profileRevision\":1,\"accessTarget\":{\"endpoint\":\"127.0.0.1:$endpoint_port\",\"trust\":[$trust]}}}" >/dev/null ||
			fail "register ssh-$name-$i"
	done
done

step "agent container"
agent_host=$(post /api/v1/managed/hosts "{\"name\":\"agent-1\",\"labels\":{\"bench\":\"agent\"},\"spec\":{\"accessProfileId\":\"$agent_profile\"}}" | json 'd["metadata"]["id"]')
enrollment=$(post /api/v1/agents/enrollment-tokens "{\"hostname\":\"machinarchy-bench-agent\",\"hostId\":\"$agent_host\",\"ttlSeconds\":900}" | json 'd["token"]')
controller_key=$(request /api/v1/agents/controller-key | json 'd["publicKey"]')
agent_up=1
BENCH_AGENT_SERVER_URL="http://host.docker.internal:${grpc_port}" BENCH_AGENT_CONTROLLER_KEY="$controller_key" \
	BENCH_AGENT_TOKEN="$enrollment" "${compose[@]}" up -d --build >"$work/compose.log" 2>&1 ||
	{ tail -20 "$work/compose.log" >&2; fail "start the agent container"; }
connected=""
for _ in $(seq 1 60); do
	connected=$(request /api/v1/agents | json 'any(a["connected"] for a in d["items"])')
	[[ $connected == True ]] && break
	sleep 1
done
if [[ $connected != True ]]; then
	# compose needs the variables again even to read logs.
	BENCH_AGENT_SERVER_URL=x BENCH_AGENT_CONTROLLER_KEY=x BENCH_AGENT_TOKEN=x "${compose[@]}" logs --tail 20 >&2
	fail "agent did not connect"
fi
# compose down needs the variables to be set too.
export BENCH_AGENT_SERVER_URL=x BENCH_AGENT_CONTROLLER_KEY=x BENCH_AGENT_TOKEN=x

step "benchmarks"
cd "$root"
MACHINARCHY_BENCH_API_URL="$api" MACHINARCHY_BENCH_TOKEN="$token" \
	MACHINARCHY_BENCH_SSH_SELECTOR=bench=ssh MACHINARCHY_BENCH_AGENT_SELECTOR=bench=agent \
	MACHINARCHY_BENCH_PARALLEL="${BENCH_PARALLEL:-8}" \
	go test -run '^$' -bench RealHosts -benchtime "${BENCH_TIME:-20x}" -count 1 ./test/bench/
