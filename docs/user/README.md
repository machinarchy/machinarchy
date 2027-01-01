# Machinarchy CLI

The `machinarchy` CLI connects to a Machinarchy API and lets you inspect and manage resources using a kubectl-style command structure. It remembers the servers you have signed in to and keeps their credentials in a private file.

New to the CLI? Start with [Install and start](install-and-start.md). Verifying who built a release binary is described in the project [README](../../README.md#install-the-cli).

## Build and run

Run from the repository root with Go installed:

```sh
go run ./cmd/machinarchy --help
```

Or build the executable:

```sh
make build
./bin/machinarchy --help
```

Or through `make` (it loads `.env` first; exported variables such as
`MACHINARCHY_CONFIG` still apply):

```sh
make run-cli ARGS="hosts"
make run-cli ARGS="hosts add web-01 10.0.0.5 --access deploy --no-input --tag tier=web"
make run-cli ARGS='run --on web-01 --yes -- uptime'
```

All CLI arguments go in `ARGS`, quoted as one value; quotes inside it are
kept.

The CLI does not start the API. Start the API or monolith separately; the project [README](../../README.md#run-locally) describes local server setup.

## Quick setup

Sign in. The command asks for what it needs; the password is typed without echo:

```sh
go run ./cmd/machinarchy login http://localhost:8080 --name local
go run ./cmd/machinarchy whoami
go run ./cmd/machinarchy hosts
```

A server with an IP address or an inner name signs its own certificate. The CLI then shows a fingerprint to compare, or takes the one that `machinarchy server init` printed, so there is no file to copy:

```sh
machinarchy login https://192.168.1.20 --ca-fingerprint 4F:0A:…:C2
```

On a terminal it also offers to "stay signed in" with a 90-day device token. With an API token instead of a password (for example one from `machinarchy tokens create`), read it from stdin so it does not appear in shell history or process arguments:

```sh
printf '%s' "$TOKEN" | go run ./cmd/machinarchy login http://localhost:8080 --name local --with-token
```

In a script or CI, set `MACHINARCHY_SERVER` and `MACHINARCHY_TOKEN` instead; nothing is saved. See [configuration](configuration.md) for the files, which credential a command uses, and the precedence rules.

## Command overview

```text
machinarchy hosts [--status ready|attention|all] | hosts show|tag|remove NAME | hosts add|enroll|trust ...
machinarchy hosts import FILE [--format yaml|csv|ssh-config|ansible] [--access NAME]
machinarchy hosts join-tokens | join-tokens create NAME --access ENTRY --max N | join-tokens revoke NAME
machinarchy login [SERVER] [--with-token] [--name NAME] [--email EMAIL --password-stdin] [--stay-signed-in] [--ca-fingerprint FINGERPRINT]
machinarchy logout [--everywhere]
machinarchy password [--revoke-tokens] [--password-stdin]
machinarchy sessions | sessions end ID
machinarchy whoami
machinarchy switch [SERVER]
machinarchy tokens | tokens create NAME --role reader|operator [--expires 90d] [--out FILE] | tokens revoke NAME
machinarchy hosts trust NAME [--replace] [--fingerprint SHA256:...]
machinarchy hosts trust --all-pending [-l TAGS]
machinarchy run --on TARGET [--except TARGET] [--timeout 60s] [--detach] -- PROGRAM [ARG...]
machinarchy run --on TARGET --do CAPABILITY [KEY=VALUE...]
machinarchy run | run ID | run ID --host NAME [--follow] | run ID --retry-failed | run ID --cancel
```

`run` waits by default and shows the result grouped (hosts that printed the same are one line); exit 0, 8 (some failed) or 9 (all failed). It is **detached** with `--detach` or a `--timeout` above 15 minutes:

- each host's command starts under a supervisor (`systemd-run` when usable, otherwise `setsid`) and the SSH session ends at once, so a command may run up to 24 hours (`--timeout`);
- the controller polls the hosts, and a controller restart loses nothing; Ctrl+C while watching only stops the watching;
- `run ID --follow` watches it, `run ID --host NAME --follow` prints one host's output as it arrives;
- a stream keeps its first and last 15 KiB, and a skipped middle part shows as one `[… N bytes omitted …]` line.

When a reply is lost, the CLI shows the `--idempotency-key KEY` that makes it safe to send the same run again.

`--retry N [--retry-backoff DURATION]` tries a failed host again, up to N tries in all; use it only for a program that is safe to run twice. Attached runs only.

Reading output needs the right to run commands: readers see states and exit codes, not output. Where the server allows it, a reader can [ask an owner for a run](commands.md#running-programs). The full description is in [commands.md](commands.md#running-programs).

On a host with the agent, `hosts trust NAME` settles that
[two machines used one identity](../operator/agents.md#two-machines-with-one-identity).

`hosts trust` (owner only) shows the SSH host keys the controller observed for a
host. On a terminal you are asked about each key: type `yes` after comparing it
with the key on the machine, press Enter to leave it out, or `no` to trust
nothing; the `--yes` flag never answers this. In a script, pass `--fingerprint
SHA256:...` for each key you checked; each must be one the controller saw, and
exactly these are trusted. One trusted key is enough to connect. A host that
already trusts keys is changed only with `--replace`: type the first 8
characters of each new key and the host's name (`--confirm NAME` in a script),
and check the key out of band first. A host in a locally protected env also
needs the env's name. `--all-pending` asks about each waiting host in turn, needs
a terminal and is refused with `--no-input`. Hosts whose Access Profile uses
`tofu` or `ca` need no approval (see
[execution](../operator/execution.md#ssh-host-keys)).

The `hosts` command supports table, JSON, and YAML output. `--env` / `-n` filters by Machinarchy environment name or numeric ID. The current API does not support server-side environment filtering, so the CLI fetches hosts and environments and filters the hosts locally.

The CLI refuses to send its token over plain `http://` to a host that is not
loopback (`localhost`, `*.localhost`, `127.0.0.0/8`, `::1`): use `https://`.
For a trusted lab network, opt in per server with `login --insecure-http`. The
opt-in belongs to that saved server: an address given with `--server` or
`MACHINARCHY_SERVER` never inherits it, and a saved credential is never sent to
an address that is not a saved server.

**New here?** Follow the five-minute path in the [README](../../README.md#five-minute-path), or the [full user guide](user-full-guide.md): a lab with three SSH servers, from login to hosts, host-key trust, detached runs, cancel and cleanup. Scripts: [CI](ci.md). Coming from the old commands: [migration](migration.md). Every error and what to do: [messages](messages.md).

The design record is in [the CLI specification](../reference/cli-spec/) (see `M1-notes.md` to `M6-notes.md` for what was built and where it differs); where they disagree, these pages and `--help` describe the implemented behaviour.

See [commands and flags](commands.md) for details and the [examples](#examples) below.

## Examples

These run from the repository root against a running API or monolith.

### Sign in without a terminal

Without a terminal, give everything it would ask for. The password comes from stdin:

```sh
printf '%s' "$ADMIN_PASSWORD" | go run ./cmd/machinarchy login http://localhost:8080 --name local --email admin --password-stdin
```

### List and inspect hosts

```sh
# Default table
go run ./cmd/machinarchy hosts

# Select one host by its name or ID
go run ./cmd/machinarchy hosts show web-01

# JSON for scripts
go run ./cmd/machinarchy hosts -o json
go run ./cmd/machinarchy hosts -o json | jq '.[].name'

# YAML output
go run ./cmd/machinarchy hosts -o yaml
```

### Filter by environment

```sh
# Environment name, case-insensitive
go run ./cmd/machinarchy hosts --env production

# Short flag and numeric environment ID
go run ./cmd/machinarchy hosts -n 3

# Filter and print JSON
go run ./cmd/machinarchy --server local hosts -n production -o json
```

### Add and switch between servers

```sh
go run ./cmd/machinarchy login https://api.staging.example.com --name staging
go run ./cmd/machinarchy switch               # list the servers; choose the active one
go run ./cmd/machinarchy switch staging
go run ./cmd/machinarchy logout               # end the session and forget it on this computer
```

Use another saved server for only one command without changing the active one:

```sh
go run ./cmd/machinarchy --server local hosts
```

### Use a separate config file

```sh
export MACHINARCHY_CONFIG="$PWD/.machinarchy-dev.yaml"
go run ./cmd/machinarchy config path
go run ./cmd/machinarchy --config "$PWD/.machinarchy-staging.yaml" switch
```

The credentials are saved next to the config file (`.machinarchy-dev.credentials.yaml`). Add both to `.gitignore` before creating them.

### API tokens for scripts

```sh
go run ./cmd/machinarchy tokens create ci-deploy --role operator --expires 90d   # shown once
go run ./cmd/machinarchy tokens
go run ./cmd/machinarchy tokens revoke ci-deploy
```

In CI, give the token and the server by environment; nothing is saved to disk:

```sh
MACHINARCHY_SERVER=https://machinarchy.example.com MACHINARCHY_TOKEN="$CI_TOKEN" machinarchy hosts
```

### Use environment overrides

```sh
MACHINARCHY_SERVER=staging go run ./cmd/machinarchy hosts
MACHINARCHY_ENV=production go run ./cmd/machinarchy hosts
MACHINARCHY_OUTPUT=json go run ./cmd/machinarchy hosts
MACHINARCHY_VERBOSE=true go run ./cmd/machinarchy hosts
```

`MACHINARCHY_SERVER` picks a saved server (or an address for one command) and `MACHINARCHY_TOKEN` is an API token used before any saved credential. A saved credential is never sent to an address that is not a saved server. Avoid exporting long-lived credentials into shared or logged environments.

### See what is saved and debug

```sh
# See who you are signed in as, and what is saved (secrets are shown as ***)
go run ./cmd/machinarchy whoami
go run ./cmd/machinarchy config show

# Enable structured debug logs on stderr
go run ./cmd/machinarchy --verbose hosts
```

For common authentication, connection, environment, and config errors, see [troubleshooting](troubleshooting.md).

## Security notes

- A password or a token is never a flag: it is typed without echo or read from stdin. A credential prints as `***` in every error, log and output format; `tokens create` shows a new token once.
- Credentials live in their own file (`config.credentials.yaml`, mode `0600`, in a `0700` directory), apart from the settings. The CLI refuses a credentials file that other users can read. Protect backups and any copied config files accordingly.
- A saved credential is sent only to the server it was saved for, over TLS with certificate verification that cannot be switched off (`login --ca-fingerprint` or `--ca-file` trusts a private CA for one server). Plain `http://` to a host that is not on this computer needs `--insecure-http`.
- Commands that act as the owner use the login session only: an API token can never be an owner, and the CLI says so before sending anything.
- Text that comes from a server or a remote host (host names, command output, error messages) is cleaned of terminal escape sequences and control characters before it is printed, so a remote command cannot clear your screen or write to your clipboard. `-o json` and `-o yaml` escape control characters instead.
- Treat `--verbose` output as operational logs. Debug logging records the selected server and environment, never a credential.

## Extending the command tree

The root command accepts `cli.CommandGroup` values through `cli.Options`. Add a command builder to a group in `internal/cli/commands/registry.go` or supply an additional group from another application entry point. Command implementations should receive the shared `*cli.Factory`, depend on the narrow interfaces they need, use `command.Context()` for I/O, and write results through Cobra's injected output streams.

For example, a future `apply` command can be registered in the core group without adding resource behavior to the root command. Mutation commands should define explicit validation and confirmation behavior before being exposed.

## Further reading

- [Full user guide: a three-host SSH lab](user-full-guide.md)
- [Configuration, servers and credentials](configuration.md)
- [New servers that add themselves](join.md)
- [Remove Machinarchy from a host](remove-from-host.md)
- [Commands and flags](commands.md)
- [Troubleshooting](troubleshooting.md)
- [API walkthrough: SSH host registration and execution](api-walkthrough.md)
