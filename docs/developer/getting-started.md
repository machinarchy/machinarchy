# Getting Started

This guide takes you from a fresh checkout to a running local Machinarchy development environment.

For the exact tool requirements, see [Prerequisites](prerequisites.md). For configuration, databases, local directories, and ports, see [Local Environment](local-environment.md).

## 1. Clone the repository

```bash
git clone <repository-url>
cd machinarchy
```

Run the remaining commands from the repository root (the directory containing `go.mod` and `Makefile`).

## 2. Check the prerequisites

Confirm that Go, Git, GNU Make, Docker Engine, and the Docker Compose v2 plugin are available:

```bash
go version
git --version
make --version
docker --version
docker compose version
```

Building the server also needs Node.js 22.12 or later with npm, for the web UI.

Use the Go version declared by the repository's `go.mod` file. See [Prerequisites](prerequisites.md) for optional tools used by individual targets.

## 3. Prepare the local environment

Run the repository setup target:

```bash
make setup-local
```

This invokes `scripts/dev/setup-local.sh`. Review its output and any generated or updated local files. The application run targets expect the configured environment file (by default `.env`) to exist.

If `.env` was not created by the setup script, create it from the committed example and edit it:

```bash
cp .env.example .env
```

Set `MACHINARCHY_SESSION_SIGNING_KEY` to a random value of at least 32 characters, and `MACHINARCHY_ENCRYPTION_SECRET` to a separate one. Keep the encryption secret unchanged while data encrypted with it is in use. To generate a value:

```bash
openssl rand -hex 32
```

Do not overwrite an existing `.env` without first preserving any local settings. Keep secrets and machine-specific values out of Git. The `.env` file is treated as trusted, shell-compatible input by the local `make run-*` targets; do not put untrusted content in it.

Install the repository's Git hooks explicitly:

```bash
make hooks-install
```

This configures the local repository to use `.githooks`. It does not change the hooks configuration globally for your machine.

## 4. Review available commands

```bash
make help
```

The help output groups targets by category. Common commands include:

| Command | Purpose |
|---|---|
| `make setup-local` | Prepare local development files and environment |
| `make deps` | Download and verify Go modules |
| `make executors` | Download the executor builds that runs on SSH hosts need |
| `make build` | Build the web UI, then all application binaries into `bin/` |
| `make web` | Build the web UI only |
| `make test-web` | Run the web UI tests |
| `make test` | Run the Go test suite |
| `make verify` | Run standard local verification |
| `make verify-full` | Run extended verification, including race, PostgreSQL, and security checks |
| `make help` | List documented developer commands |

## 5. Start the application environment

### Option A: Start the complete Docker Compose environment

This is the simplest way to start the infrastructure and application containers together:

```bash
make infra-config
make apps-config
make dev-up
make dev-ps
```

`dev-up` starts infrastructure first and then starts the application stack. The infrastructure Compose file is `deployments/infra.docker-compose.yml`; the application Compose file is the root `docker-compose.yml`.

Follow logs with:

```bash
make infra-logs
make apps-logs
```

Use `make dev-down` to stop the application stack and then the infrastructure stack. The normal `down` targets do not request removal of named volumes.

### Option B: Run a Go application locally

Start the required infrastructure first:

```bash
make infra-up
```

Then, in a separate terminal, run the component you are working on. For example:

```bash
make run-api
```

Other available local run targets are `make run-controlmanager`, `make run-monolith` and `make run-cli`. These targets load `.env` (override with `ENV_FILE=...`) and execute the corresponding Go package; pass extra arguments with `ARGS`, for example `make run-cli ARGS="get hosts"`. They do not start PostgreSQL or NATS automatically.

Because these targets load `.env`, they ignore settings you exported in your shell (for example the CLI guide's `$LAB/server.env`): use `ENV_FILE="$LAB/server.env"`, or run the built binaries from `bin/` directly.

To run a local component against PostgreSQL or another dependency, make sure the corresponding service is running and the values in `.env` match that service's connection settings.

### Build the web UI

The API and the monolith embed the web UI from `web/dist` when they are compiled.
`make run-api`, `make run-monolith` and `go run` do not build it, so without a
build they serve the API only. Build it first, and again after changing `web/`:

```bash
make web
make run-monolith
```

`web/.nvmrc` names the Node version. `make build`, `make build-api`,
`make build-monolith` and the `Dockerfile` build the UI themselves. To sign in
and use it, see the [web UI guide](../user/web-ui.md).

To work on the UI with live reload, keep the server running and start the dev
server in another terminal, then open the address it prints:

```bash
make web-dev
```

It forwards `/api` to `http://localhost:8080`; set `MACHINARCHY_DEV_API` for
another address. Use a server with `MACHINARCHY_ENVIRONMENT=development`: in
production the session cookie is not kept over plain HTTP.

### Run programs on SSH Hosts

The server image contains the agent release whose program is uploaded to an SSH
Host before a run. A server built from source has none, so runs and facts on SSH
Hosts fail with `executor_unavailable`. Download the pinned release:

```bash
make executors
```

They go to `~/.local/share/machinarchy/executors` (another place:
`make executors EXECUTOR_DIR=/path`), and each file is checked against its
pinned checksum. Put the line it prints, `MACHINARCHY_EXECUTOR_DIR=...`, in `.env` and
restart the server. Run it again after an update that changes the pinned
version. A file that is missing or differs from
[`checksums.txt`](../../internal/hostaccess/executor/checksums.txt) stops the
server at startup. See [executor
upload](../operator/execution.md#executor-upload).

### Check the running server

`make run-api` and `make run-monolith` serve the API on `MACHINARCHY_LISTEN_ADDR` (default `:8080`). The API reference is at <http://localhost:8080/scalar> and the raw document at <http://localhost:8080/openapi.json>.

```bash
curl -i http://localhost:8080/healthz/live
curl -i http://localhost:8080/healthz/ready
curl -s http://localhost:8080/metrics
```

### Run the API and Control Manager separately

Use PostgreSQL for this; do not let two processes open the same SQLite file. Start the API with `make run-api`. The Control Manager serves only health and metrics, so on the same machine give it another port:

```bash
set -a
. ./.env
set +a
MACHINARCHY_LISTEN_ADDR=:8081 go run ./cmd/controlmanager
```

If `.env` sets `MACHINARCHY_METRICS_LISTEN_ADDR`, give that another port too. In separate containers or pods both can use the same ports.

## 6. Run tests

Start with the standard Go test suite:

```bash
make test
```

Run the standard local verification checks:

```bash
make verify
```

For additional coverage, use the targets below when their prerequisites are available:

```bash
make test-web        # Web UI tests; requires Node.js
make test-race       # Requires CGO_ENABLED=1 and a working C toolchain
make test-postgres   # Requires a reachable PostgreSQL test database
make security        # Requires gosec and govulncheck
make shellcheck      # Requires ShellCheck
make test-hooks      # Requires jq; tests the repository hooks
make verify-full     # Runs the extended checks above
```

The PostgreSQL test harness accepts `DATABASE_URL` and/or `MACHINARCHY_TEST_POSTGRES_URL`. See [Local Environment](local-environment.md) before configuring integration tests.

## 7. Build the binaries

```bash
make build
```

Binaries are written to `bin/`:

- `bin/machinarchy-api`
- `bin/machinarchy-controlmanager`
- `bin/machinarchy-monolith`
- `bin/machinarchy`

Container images are built with `make images`, or one at a time, for example `make image-monolith IMAGE_TAG=dev`.

After changing API annotations, regenerate the checked-in API contract with `make api-docs` (needs the `swag` tool, see [Prerequisites](prerequisites.md)).

Build an individual component with `make build-api`, `make build-controlmanager`, `make build-monolith`, or `make build-cli`. The agent is built from the separate `machinarchy-agent` repository.

## 8. Stop local services and clean generated artifacts

```bash
make dev-down
make ssh-servers-down
make clean
```

Only stop the SSH fixtures if you started them. `make clean` removes the local `bin/` directory and coverage output files; it does not remove the local database, `.env`, SSH fixture data, or Docker volumes.

## Next steps

- Read [Local Environment](local-environment.md) to understand configuration and service connectivity.
- Read [Troubleshooting](troubleshooting.md) if setup, database, Go modules, Git hooks, or Docker startup fails.
- Use the [operator guide](../operator/README.md) for operational guidance and [architecture](architecture.md) for the current system overview.
