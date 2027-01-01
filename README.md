<p align="center">
  <img src="docs/brand/assets/rivet-with-banner.svg" alt="Rivet, the Machinarchy mascot, holding the Machinarchy banner" width="180">
</p>

<h1 align="center">Machinarchy</h1>

<p align="center"><em>The machines have organized. They still ask first.</em></p>

<p align="center">
  <a href="https://github.com/machinarchy/machinarchy/actions/workflows/ci.yml"><img src="https://github.com/machinarchy/machinarchy/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/machinarchy/machinarchy/releases"><img src="https://img.shields.io/github/v/release/machinarchy/machinarchy" alt="Latest release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/machinarchy/machinarchy" alt="Apache 2.0 license"></a>
</p>

**Change control for your Linux servers. See exactly what will happen, and who said yes.**

Machinarchy is a self-hosted gate in front of your servers. Run a command, or
describe how your hosts should look: either way you see the change first, it can
wait for a second person, and everything is written down. Commands run over SSH;
configuration also works through an agent. You work in the browser, in the
terminal or through the API, and the same rules hold in all three.

**[Try it in your browser](https://machinarchy.github.io/machinarchy/demo/)** · [Run it on your computer](#run-locally) · [First command](#five-minute-path) · [Documentation](docs/README.md) · [What it can't do yet](#what-it-cant-do-yet)

<picture>
  <source media="(prefers-reduced-motion: reduce) and (prefers-color-scheme: light)" srcset="docs/brand/screenshots/hosts-light.png">
  <source media="(prefers-reduced-motion: reduce)" srcset="docs/brand/screenshots/hosts-dark.png">
  <source media="(prefers-color-scheme: light)" srcset="docs/brand/screenshots/demo-light.gif">
  <img src="docs/brand/screenshots/demo-dark.gif" alt="A run in 26 seconds: olena picks three hosts, types systemctl restart nginx and says why. She sees exactly what will run and where, and it waits; maria reads the same command on her phone and approves it; all three hosts report Done, and the page of the run keeps who asked, who agreed and why.">
</picture>

## Why Machinarchy

- **You see it before it runs.** The hosts, the program and every argument are on
  screen first. No shell reads them, so nothing hidden can slip in. For a
  configuration you see what would change on each host.
- **A second person can say yes.** Choose which programs, or how many hosts, need
  approval; it is off until you do. Nobody approves their own request.
- **Every action is written down.** The audit trail is append-only and each
  entry is chained to the one before, so a changed entry shows.
- **It tells you what is wrong.** A host that needs you says why, and what to do
  next.

<picture>
  <source media="(prefers-color-scheme: light)" srcset="docs/brand/screenshots/approval-light.png">
  <img src="docs/brand/screenshots/approval-dark.png" alt="An approval: who asked and why, the three hosts in production, the exact command, and the buttons Approve run and Reject">
</picture>

## What you can do

| | Browser | CLI |
|---|---|---|
| Add hosts, check their SSH keys, see their state | ✓ | ✓ |
| Run a command on many SSH hosts, follow it, retry the hosts that failed | ✓ | ✓ |
| Approve or reject a waiting change, also from a phone | ✓ | ✓ |
| Describe how hosts should look, find drift, plan and apply | ✓ | ✓ |
| Roll a change out in batches, with a canary and health checks | read, approve | ✓ |
| Templates, schedules, workflows, groups | read; run a template | ✓ |
| Policies and compliance reports | read | ✓ |
| Members: invite people, change roles, remove them | ✓ | ✓ |
| API tokens, secrets, audit | no | ✓ |

## What it can't do yet

Machinarchy is in development (0.x), and a release may change behaviour: read the
[upgrade notes](docs/operator/upgrade-notes.md).

- Managed hosts are Linux on `amd64` or `arm64`.
- No single sign-on. Put your company login in front of it
  ([how](docs/operator/deploy.md#company-login-in-front-of-owner-sign-in)).
- Approval looks at the program and the number of hosts, not yet at the
  environment or the arguments. It also trusts your owners: an owner can make
  somebody else an owner, who may then approve.
- Configuration needs a root helper on each host, and a list on that host of what
  it may touch ([how](docs/operator/execution.md#privileged-tasks)).
- No SSH through a jump host. The agent reaches such hosts for facts, services
  and configuration, but it runs no commands.
- Meant for up to about 500 hosts. The control plane was measured with 100; larger
  fleets and long use on real servers are not proven.

What is planned, and what is not: [What comes next](docs/product/next.md).
Ansible, Rundeck or plain SSH may fit you better: [Which tool when](docs/user/which-tool.md).

## Run locally

This starts a server on your computer, with a new owner account. You need Go
1.27.5+, Node.js 22.12+ and Git.

```sh
git clone https://github.com/machinarchy/machinarchy.git
cd machinarchy

install -m 600 .env.example .env
make executors >> .env
cat >> .env <<EOF
MACHINARCHY_SESSION_SIGNING_KEY=$(openssl rand -hex 32)
MACHINARCHY_ENCRYPTION_SECRET=$(openssl rand -hex 32)
MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=$(openssl rand -hex 12)
MACHINARCHY_EXECUTION_ENABLED=true
MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS='uptime,df -h,free -m,uname -a'
MACHINARCHY_SSH_ALLOW_PRIVATE=true
EOF
mkdir -p data && chmod 700 data

grep ADMIN_PASSWORD .env | tail -1
make web run-monolith
```

The last lines print the owner's password and start the server. Open
<http://localhost:8080> and sign in as `admin`. `make executors`
downloads the small program that runs commands on a host and checks it. The
API reference is at `/scalar`.

A new server runs nothing and reaches nothing until you allow it. The settings
above allow four read-only programs, SSH on port 22 and private addresses such as
`10.0.0.5`. How to allow more:
[execution policy](docs/operator/settings.md#execution-policy). The allowed
programs are read once, for a new database; later changes are made with
`machinarchy runtime-config`. For practice machines, the
[full user guide](docs/user/user-full-guide.md) starts three SSH servers in
Docker.

## Five-minute path

**In the browser,** the first page is a guide with four steps: add a host, check
its key, run `uptime`, and invite someone who can say yes. Pick an SSH key that is
there, or let the server make one. More in the [web UI guide](docs/user/web-ui.md).

**In the terminal,** it takes three commands. [Install the CLI](#install-the-cli)
first.

```sh
machinarchy login http://localhost:8080
machinarchy hosts add
machinarchy run --on web-01 -- uptime
```

`login` asks for your email or username and password. `hosts add` asks for a
name, an address and how to sign in, then shows the key it saw: compare it with
the one on the machine before you type `yes`. Each command prints the next one.
Every step explained, with tab completion:
[Install and start](docs/user/install-and-start.md). For scripts:
[CI](docs/user/ci.md). What this leaves on a host, and how to undo it:
[Remove Machinarchy from a host](docs/user/remove-from-host.md).

## Install the CLI

Release binaries are `machinarchy-<os>-<arch>` for Linux, macOS and Windows
(`.exe`), `amd64` and `arm64`, with a `checksums.txt` and a GitHub build
attestation.

On macOS and Linux, this downloads the
[latest release](https://github.com/machinarchy/machinarchy/releases) to a private
folder, checks the checksum and the attestation, and installs it only if both are
right. The attestation needs the [GitHub CLI](https://cli.github.com/), signed in;
[Install and start](docs/user/install-and-start.md#macos-and-linux) has the way without it.

```sh
(d=$(mktemp -d) && trap 'rm -rf "$d"' EXIT INT && cd "$d" &&
os=$(uname -s | tr '[:upper:]' '[:lower:]') &&
arch=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/') &&
file=machinarchy-$os-$arch &&
url=https://github.com/machinarchy/machinarchy/releases/latest/download &&
curl -fsSLO "$url/$file" &&
curl -fsSLO "$url/checksums.txt" &&
grep "  $file\$" checksums.txt | shasum -a 256 -c - &&
gh attestation verify "$file" --repo machinarchy/machinarchy \
  --signer-workflow machinarchy/machinarchy/.github/workflows/release.yml &&
sudo mkdir -p /usr/local/bin &&
sudo install -m 0755 "$file" /usr/local/bin/machinarchy)
```

On Windows, download the binary and `checksums.txt` from the latest release. Then,
in PowerShell:

```powershell
$file = 'machinarchy-windows-amd64.exe'
gh attestation verify $file --repo machinarchy/machinarchy `
  --signer-workflow machinarchy/machinarchy/.github/workflows/release.yml
$attested = $?
$dir = "$env:LOCALAPPDATA\Programs\machinarchy"
$want = (Select-String checksums.txt -Pattern "^([0-9a-f]{64})  $([regex]::Escape($file))$").Matches.Groups[1].Value
if ($attested -and $want -and (Get-FileHash $file -Algorithm SHA256).Hash -eq $want) {
  New-Item -ItemType Directory -Force $dir | Out-Null
  Move-Item -Force $file "$dir\machinarchy.exe"
  "${file}: OK"
} else {
  "${file}: FAILED, nothing is installed"
}
```

The Windows file is **not signed**: opened after a download with a browser, it can
show "Windows protected your PC" and "Unknown publisher".
[Install and start](docs/user/install-and-start.md#windows) says what to do, and
how to add the folder to your `PATH`. Only the CLI runs on Windows, not the server.

`checksums.txt` lists every published `machinarchy-<os>-<arch>` binary, written only after all six builds succeeded. A local `make checksums` writes the same manifest to `bin/`. Do not install a binary whose checksum does not match. `machinarchy version`
prints the version, commit, platform and Go version (`-o json` for scripts);
`machinarchy --version` prints its first line.

**Upgrade:** repeat the same steps with the new release, then run
`machinarchy version`. Saved servers and credentials stay as they are. If the
CLI answers "Update the CLI", the server is newer than the CLI; see
[supported servers](docs/user/commands.md). Release notes list breaking changes.

## How it works

<picture>
  <source media="(prefers-color-scheme: light)" srcset="docs/brand/assets/how-it-works-light.png">
  <img src="docs/brand/assets/how-it-works-dark.png" alt="A run in four steps: you ask in the browser, the terminal or through the API; you see the exact command and every host; someone else says yes when your rules ask for it; it runs over SSH. Configuration also works through an agent. Every action is written down.">
</picture>

The parts behind it:

```text
 browser ─┐
 CLI ─────┼─HTTP─▶ API ─┐                       ┌─▶ SSH ──▶ hosts
 scripts ─┘             ├─ SQLite / PostgreSQL ─┤
                        Control Manager ────────┘
                              └─ agent gateway ◀── gRPC ── agents on hosts
```

The API writes down what you asked for and never opens an SSH connection itself.
The Control Manager picks the work up from the database and does it, so your
request survives a restart.

| Binary | Role |
|---|---|
| `cmd/api` | HTTP API: accounts, inventory, Operations, configuration, secrets, agents. Writes intent; never runs SSH. |
| `cmd/controlmanager` | Background work: Host reconcilers driven by a transactional outbox, the dispatchers (Host probes, SSH and agent execution) and the agent gateway. Serves health and metrics only. |
| `cmd/monolith` | Both roles in one process (the easiest way to run it). |
| `cmd/machinarchy` | CLI; uses only the public HTTP API. |

No message broker is needed. NATS or RabbitMQ can carry agent commands if you
already run one. More: [architecture](docs/developer/architecture.md),
[code map](internal/README.md), [decisions](docs/adr/README.md).

## Deploy

- **One server:** the monolith with SQLite on a volume and HTTPS in front:
  [install the server](docs/operator/install.md).
- **Highly available:** two or more API replicas and Control Managers on
  PostgreSQL.
- **Images** are distroless and run without root. `make images` builds them;
  `docker compose up` starts a development stack.
- **Production mode is the default** and expects HTTPS in front, a list of SSH
  networks it may reach, and backups of the encryption secret.

For more, start with the [operator guide](docs/operator/README.md), then
[deploy](docs/operator/deploy.md), the [runbook](docs/operator/runbook.md) and the
[security assessment](docs/operator/threat-model.md).

<details>
<summary>The most important settings</summary>

Settings come from flags, environment variables, a JSON file (`--config FILE`)
and defaults, in that order. Secrets are read only from the environment or `0600`
files. [`.env.example`](.env.example) lists everything.

| Variable | Purpose |
|---|---|
| `MACHINARCHY_SESSION_SIGNING_KEY` / `_FILE` | Key that signs login sessions (old name `MACHINARCHY_OPERATOR_TOKEN`; required, 32+ characters). Rotate with `MACHINARCHY_SESSION_PREVIOUS_KEYS`; see [sessions](docs/operator/settings.md#login-sessions). |
| `MACHINARCHY_SESSION_TTL` | Login session lifetime, default `24h`. |
| `MACHINARCHY_LOGIN_FREE_FAILURES`, `_MAX_BACKOFF`, `_IP_MAX_FAILURES`, `_ACCOUNT_MAX_FAILURES`, `_FAILURE_WINDOW` | Failed-login throttling, defaults `5`, `15m`, `20`, `100`, `15m`. |
| `MACHINARCHY_ENCRYPTION_SECRET` / `_FILE` | Root key of the Secret Store. Keep it stable and backed up. |
| `MACHINARCHY_ENVIRONMENT` | `production` (default: secure cookies, explicit CORS, verified DB TLS, TLS to a configured broker) or `development`. |
| `MACHINARCHY_DATABASE_ENGINE`, `_PATH`, `_URL` | `sqlite` (default, `./data/machinarchy.db`) or `postgres`. |
| `MACHINARCHY_LISTEN_ADDR` | Default `:8080`. |
| `MACHINARCHY_METRICS_LISTEN_ADDR` | Address for `/metrics`, for example `:9090`. In production `/metrics` is not served without it. |
| `MACHINARCHY_API_DOCS_ENABLED` | `/openapi.json` and `/scalar`; on in development, off in production by default. |
| `MACHINARCHY_SHUTDOWN_TIMEOUT` | Total graceful-shutdown budget, default 25s. |
| `MACHINARCHY_EXECUTION_ENABLED`, `_ALLOWED_PROGRAMS` | Command execution is off by default. |
| `MACHINARCHY_SSH_*` | SSH egress policy. A new server allows port 22; `MACHINARCHY_SSH_ALLOWED_PORTS` replaces that list. Private and loopback addresses are denied by default. |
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

</details>

## Develop

```sh
make help
make build
make verify
```

`make help` lists every target, `make build` writes the web UI and the binaries to
`bin/`, and `make verify` runs format, vet, lint and tests before you push.

[Contributing](CONTRIBUTING.md) has the rules for a change, and
[Getting started](docs/developer/getting-started.md) the full setup.

<details>
<summary>All test targets</summary>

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

</details>

<details>
<summary>API routes</summary>

The OpenAPI document is made from the code (`make api-docs`) and served at
`/openapi.json` when `MACHINARCHY_API_DOCS_ENABLED` is on. Errors are
`{"error": "...", "code": "..."}`; lists are `{"items": [...], "nextCursor": "..."}`.

| Area | Routes |
|---|---|
| Auth | `POST /api/auth/signup`, `/login`, `/logout`; `GET /api/v1/me` |
| Managed hosts | `/api/v1/managed/hosts[/{id}[/labels]]` |
| Access Profiles | `/api/v1/managed/access-profiles[/{id}]` |
| Operations | `/api/v1/managed/operations[/preview|/{id}[/cancel]]` |
| Agents | `/api/v1/agents`, `/controller-key`, `/{id}/revoke`, `/enrollment-tokens[/{id}]`, `/signing-keys`; capability calls are Operations (`/api/v1/managed/operations`) |
| Workspace | `/api/v1/environments`, `/tokens`, `/members`, `/audit` |
| Owner only | `/api/v1/runtime-config`, `/api/v1/secrets` |

</details>

## License

The code is [Apache 2.0](LICENSE). The Machinarchy name, logo and Rivet mascot are not
covered by the code license; see the [brand book](docs/brand/README.md).
