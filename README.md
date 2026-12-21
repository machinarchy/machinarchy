# Machinarchy

<p align="center">
  <img src="docs/brand/assets/rivet-with-banner.svg" alt="Rivet, the Machinarchy mascot, holding the Machinarchy banner" width="200">
</p>

Machinarchy is a Go control plane for a fleet of hosts. It keeps an inventory of
managed hosts, connects to them over SSH with owner-controlled credentials,
runs shell-free commands on them as audited Operations, and talks to
`machinarchy-agent` on hosts that run it. It is an HTTP API
(Echo) over SQLite or PostgreSQL, with a CLI.

> **Status:** in development. Managed hosts, Access Profiles, Operations,
> environments, accounts and API tokens, the audit trail, runtime configuration,
> the Secret Store and a minimal agent gateway are implemented. Existing
> databases may need to be recreated between development releases.

## Start here

All documentation is listed in the [documentation index](docs/README.md), with
an entry point for each reader:

- new to the CLI: [Install and start](docs/user/install-and-start.md), from nothing
  to a first command on a host;
- using the CLI or API: [user pages](docs/README.md#user);
- deploying and looking after a server: [operator pages](docs/README.md#operator);
- changing the code: [developer pages](docs/README.md#developer), with a reading order.

## Architecture

```text
 machinarchy CLI ──HTTP──▶ API ─┐                       ┌─▶ SSH ──▶ hosts
                                ├─ SQLite / PostgreSQL ─┤
 machinarchy-agent ◀─gRPC─▶ Control Manager ┘ (outbox)  └─ dispatchers
          (JetStream, signed)   ├ Host reconcilers
                                └ agent gateway
```

| Binary | Role |
|---|---|
| `cmd/api` | HTTP API: accounts, inventory, Operations, configuration, secrets, agents. Writes intent; never runs SSH. |
| `cmd/controlmanager` | Background work: Host reconcilers driven by a transactional outbox, the dispatchers (Host probes, SSH and agent execution) and the agent gateway. Serves health and metrics only. |
| `cmd/monolith` | Both roles in one process (the easiest way to run it). |
| `cmd/machinarchy` | CLI; uses only the public HTTP API. |

Code layout: `internal/domain` (entities, rules), `internal/service` (use
cases), `internal/store/{accounts,resources,management,agents}` (one SQL
implementation per area for both dialects), `internal/controlmanager`,
`internal/dispatch`, `internal/agentgateway`, `internal/transport/http`.
Every folder is listed in the [code map](internal/README.md), and the
[walkthroughs](docs/developer/flows/README.md) follow a request through the code.
More in [docs/developer/architecture.md](docs/developer/architecture.md) and the
[ADRs](docs/adr/README.md).

## Requirements

- Go 1.27.5+. The agent wire contract,
  `github.com/machinarchy/machinarchy-agent/protocol`, is a tagged module
  version (ADR-068); for local cross-repo work use an untracked
  `go work init . ../machinarchy-agent/protocol`.
- SQLite (built in) or PostgreSQL 16.
- No message broker. NATS or RabbitMQ is optional for agent command delivery.
- For development tools: golangci-lint v2, swag v1.16.4, Docker with BuildKit.

## Install the CLI

Release binaries are `machinarchy-<os>-<arch>` for Linux and macOS, `amd64` and
`arm64`, with a `checksums.txt` and a GitHub build attestation. Windows binaries
are not published (owner decision pending). Download the binary and
`checksums.txt` from the [latest release](https://github.com/machinarchy/machinarchy/releases),
then verify before installing (Linux; on macOS use `shasum -a 256 -c -`):

```sh
grep -E '  machinarchy-linux-amd64$' checksums.txt | sha256sum --check -
gh attestation verify machinarchy-linux-amd64 --repo machinarchy/machinarchy \
  --signer-workflow machinarchy/machinarchy/.github/workflows/release.yml
sudo install -m 0755 machinarchy-linux-amd64 /usr/local/bin/machinarchy
machinarchy version
```

`checksums.txt` lists every published `machinarchy-<os>-<arch>` binary, written only after all four builds succeeded. A local `make checksums` writes the same manifest to `bin/`. Do not install a binary whose checksum does not match. `machinarchy version`
prints the version, commit, platform and Go version (`-o json` for scripts);
there is no `--version` flag.

**Upgrade:** repeat the same steps with the new release, then run
`machinarchy version`. Saved servers and credentials stay as they are. If the
CLI answers "Update the CLI", the server is newer than the CLI; see
[supported servers](docs/user/commands.md). Release notes list breaking changes.

## Five-minute path

From an installed CLI and a running server to your first command on a host.
Every line below is checked to be a valid command by `TestDocsExamplesParse`.

```sh
machinarchy login https://machinarchy.example.com
machinarchy envs add staging
machinarchy envs use staging
machinarchy access add deploy-key --how ssh-key --user deploy --key-file ~/.ssh/id_ed25519
machinarchy hosts add web-01 10.0.0.5 --access deploy-key
machinarchy hosts trust web-01
machinarchy run --on web-01 -- uptime
```

`login` asks for your email and password (typed without echo). `hosts add`
waits for the first connection; `hosts trust` shows the SSH host key the server
saw. Compare it with the key on the machine and type `yes` to trust it. Each
command prints the next one to run. The same path step by step, with tab
completion: [Install and start](docs/user/install-and-start.md). Scripts and CI:
[docs/user/ci.md](docs/user/ci.md). Coming from the old commands:
[docs/user/migration.md](docs/user/migration.md).

## Build

```sh
make build          # bin/machinarchy{,-api,-controlmanager,-monolith}
make images         # container images
```

Binaries carry their version (`machinarchy version`). Builds are reproducible:
`-trimpath -buildvcs=false`, with version, commit and commit time from ldflags.

## Run locally

```sh
cp .env.example .env            # set MACHINARCHY_OPERATOR_TOKEN (32+ chars)
set -a; . ./.env; set +a
mkdir -m 700 -p data
go run ./cmd/monolith            # http://localhost:8080, API reference at /scalar
```

Set `MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD` for the first start to create the
owner account (`admin`). Then, with the CLI:

```sh
go run ./cmd/machinarchy login http://localhost:8080 --name local --email admin
go run ./cmd/machinarchy hosts
```

The same through `make`: `make run-monolith` and `make run-cli ARGS="hosts"`.
These targets load `.env` (or `ENV_FILE=…`) themselves and ignore settings
exported in your shell.

The [full user guide](docs/user/user-full-guide.md) is a step-by-step lab with
three SSH servers, from login to detached runs. The [CLI guide](docs/user/README.md)
and [API walkthrough](docs/user/api-walkthrough.md) cover Access Profiles, hosts,
`run` and secrets. The HTTP API reference is in [docs/api](docs/api/README.md).

With Docker: `docker compose up` (`docker-compose.yml`, PostgreSQL from
`deployments/infra.docker-compose.yml`), or run an image directly:

```sh
make image-monolith IMAGE_TAG=dev
docker run -p 8080:8080 -v machinarchy-data:/data --env-file .env machinarchy-monolith:dev
```

## Test

```sh
make test           # all tests
make test-race      # with the race detector
make coverage       # race + coverage.out, prints the total
make test-postgres  # PostgreSQL contract suites (MACHINARCHY_TEST_POSTGRES_URL)
make smoke          # CLI end to end against a fresh monolith
make fuzz           # each fuzz target for FUZZTIME (default 30s)
make lint vet       # golangci-lint (with gosec rules) and go vet
make vuln gosec     # govulncheck (with the reviewed allowlist) and gosec
```

`test/e2e` builds the monolith and the real agent from the checkout `../machinarchy-agent` (or `MACHINARCHY_AGENT_SOURCE`)
and runs them with database, NATS (embedded) and, when available, RabbitMQ delivery: enrolment, a signed capability
call, lease renewal, revocation, metrics and graceful shutdown. It is skipped
when the agent checkout is missing, unless `MACHINARCHY_E2E_REQUIRED=1` (CI).

## Configure

Settings come from environment variables, a JSON file (`--config FILE`) and
non-secret flags (flags > environment > file > defaults) and are validated at
startup. Secrets are accepted only from the environment or `0600` files.
`.env.example` lists everything; the most important:

| Variable | Purpose |
|---|---|
| `MACHINARCHY_OPERATOR_TOKEN` | Login-session signing secret (required, 32+ characters). Rotate with `MACHINARCHY_SESSION_PREVIOUS_KEYS`; see [sessions](docs/operator/settings.md#login-sessions). |
| `MACHINARCHY_SESSION_TTL` | Login session lifetime, default `24h`. |
| `MACHINARCHY_LOGIN_FREE_FAILURES`, `_MAX_BACKOFF`, `_IP_MAX_FAILURES`, `_FAILURE_WINDOW` | Failed-login throttling, defaults `5`, `15m`, `20`, `15m`. |
| `MACHINARCHY_ENCRYPTION_SECRET` / `_FILE` | Root key of the Secret Store. Keep it stable and backed up. |
| `MACHINARCHY_ENVIRONMENT` | `production` (default: secure cookies, explicit CORS, verified DB TLS, TLS to a configured broker) or `development`. |
| `MACHINARCHY_DATABASE_ENGINE`, `_PATH`, `_URL` | `sqlite` (default, `./data/machinarchy.db`) or `postgres`. |
| `MACHINARCHY_LISTEN_ADDR` | Default `:8080`. |
| `MACHINARCHY_METRICS_LISTEN_ADDR` | Optional separate listener for `/metrics` (recommended in production). |
| `MACHINARCHY_API_DOCS_ENABLED` | `/openapi.json` and `/scalar`; on in development, off in production by default. |
| `MACHINARCHY_SHUTDOWN_TIMEOUT` | Total graceful-shutdown budget, default 25s. |
| `MACHINARCHY_EXECUTION_ENABLED`, `_ALLOWED_PROGRAMS` | Command execution is off by default. |
| `MACHINARCHY_SSH_*` | SSH egress policy (deny by default). |
| `MACHINARCHY_SSH_HOST_KEY_POLICY` | How host keys become trusted: `tofu` (dev default), `approve` (prod default) or `pinned`; profiles can also use `ca`. See [execution](docs/operator/execution.md#ssh-host-keys). |
| `MACHINARCHY_AGENT_GATEWAY_*` | Agent gateway (off unless `_ENABLED=true`); see [agents](docs/operator/agents.md#agent-gateway). |
| `MACHINARCHY_SIGNUP_ENABLED` | Public sign-up, default `false`. |
| `MACHINARCHY_CORS_ALLOWED_ORIGINS` | Browser origins; required in production (`CORS_ALLOWED_ORIGINS` still works). |
| `MACHINARCHY_TRUSTED_PROXIES` | Proxy IPs/CIDRs whose `X-Forwarded-For` is believed; see [settings](docs/operator/settings.md#behind-a-reverse-proxy). |
| `MACHINARCHY_RATE_LIMIT_RPS`, `_BURST` | Per-client API rate limit, defaults `20`/`30`, per replica. |
| `MACHINARCHY_HTTP_MAX_BODY_BYTES`, `MACHINARCHY_HTTP_REQUEST_TIMEOUT` | Request size and deadline, defaults 1 MiB and `25s`. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Optional trace export. |

Runtime settings (worker counts, timeouts, SSH limits) live in the database as
immutable revisions: `machinarchy runtime-config get|publish|rollback`.

## Deploy

- Images: distroless, non-root, digest-pinned bases, `HEALTHCHECK` built in,
  `/data` volume for SQLite. One image per process (`api`, `controlmanager`,
  `monolith`) plus `cli`. Releases publish signed images to GHCR.
- Single node: the monolith with SQLite on a volume.
- Scaled: several API replicas and one or more Control Managers against
  PostgreSQL (`sslmode=verify-full`).
- Probes: `/healthz/live` (liveness) and `/healthz/ready` (readiness);
  `/metrics` for Prometheus. Set the orchestrator grace period above
  `MACHINARCHY_SHUTDOWN_TIMEOUT`.

See the [operator guide](docs/operator/README.md) for probes, metrics, alerts and timeouts,
the [runbook](docs/operator/runbook.md) for failure modes, and [security](docs/operator/threat-model.md).

## API

The OpenAPI document is generated from handler annotations (`make api-docs`)
and served at `/openapi.json` (with a reference at `/scalar`) when
`MACHINARCHY_API_DOCS_ENABLED` is on; a test fails when a route is missing from it.
Errors are `{"error": "...", "code": "..."}`, lists are
`{"items": [...], "nextCursor": "..."}`.

| Area | Routes |
|---|---|
| Auth | `POST /api/auth/signup`, `/login`, `/logout`; `GET /api/v1/me` |
| Managed hosts | `/api/v1/managed/hosts[/{id}[/labels]]` |
| Access Profiles | `/api/v1/managed/access-profiles[/{id}]` |
| Operations | `/api/v1/managed/operations[/preview|/{id}[/cancel]]` |
| Agents | `/api/v1/agents`, `/controller-key`, `/{id}/revoke`, `/enrollment-tokens[/{id}]`, `/signing-keys`; capability calls are Operations (`/api/v1/managed/operations`) |
| Workspace | `/api/v1/environments`, `/tokens`, `/members`, `/audit` |
| Owner only | `/api/v1/runtime-config`, `/api/v1/secrets` |

## License

The code is [MIT](LICENSE). The Machinarchy name, logo and Rivet mascot are not covered by the code license; see the [brand book](docs/brand/README.md).
