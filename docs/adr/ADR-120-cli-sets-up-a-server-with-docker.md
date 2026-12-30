# ADR-120: The CLI can set up a server on this computer with Docker

**Status:** Accepted 2026-12-24 (owner).
**Date:** 2026-12-24
**Amended by:** [ADR-136](ADR-136-cli-trusts-a-servers-own-authority-by-fingerprint.md) (2026-12-30, accepted): §4, Caddy hands out the certificate of its authority (built), and `init` prints the fingerprint (not built yet)
**Decides:** whether `machinarchy server init` exists, what it may start, and what the server it makes looks like
**Amends:** ADR-035 (one command group may start a local program and write server files; everything else stays a client of the HTTP API)
**Builds on:** ADR-008, ADR-035, ADR-099, ADR-117, ADR-118

## Context

- A new server starts from the source code today: `docker-compose.yml` builds the images and is for development only. Releases publish signed images, but no page or command leads to them.
- Two kinds of people come: beginners who want a working server from one command, and people who want to set every parameter.
- ADR-035 makes the CLI a client of the HTTP API. `TestCLIStaysAnAPIClient` (`internal/cli/cli_test.go`) refuses imports of server packages, `database/sql` and, outside the API package, `net/http`. It does not refuse `os/exec`: `configs_git.go` already starts `git` with fixed arguments.
- The server has no HTTPS of its own; a proxy in front of it has to provide it.
- **The published images cannot be pulled without signing in.** Checked 2026-12-24 for 0.52.0 of `machinarchy-monolith`, `-api` and `-controlmanager`: `ghcr.io` gives no anonymous token ("authentication required"), while it gives one for another project's public image.

## Decision

### 1. One command, three ways in

```text
machinarchy server init                     easy: one question, then "Start it? [Y/n]"
machinarchy server init --advanced          asks group by group; Enter keeps the value in brackets
machinarchy server init --file server.yaml  no questions
```

- All three write the same kind of files from one compose file built into the CLI. There is no separate beginner server.
- `--dir` picks the folder, `--dry-run` shows the files with secrets hidden and writes nothing, `--no-start` writes and does not start.
- `--file` takes every setting of `.env.example` except secret values; an unknown name is refused. Advanced can save its answers in this form.
- Secrets are never a flag and never in `server.yaml`: they are made at random, asked without showing them, or given as a path to a file.

### 2. The CLI may start `docker`, in one package only

- Only the package of `server init` starts `docker`, with fixed arguments and no shell. A new test names the packages of the CLI that may import `os/exec`: this one, and `configs` for `git`.
- What it may run: `docker version`, `docker compose version`, `docker context inspect`, `docker volume ls`, and for its own project only `docker compose` with `pull`, `run --rm --no-deps` (for `check-config`), `up --detach --wait`, `ps`, `logs` and `cp` (to fetch the proxy's certificate authority).
- It never removes a container, volume or image and never installs Docker. It says what is missing and where to get it.
- Docker must be on this computer. If the active context points to another machine, the command stops: "only on this computer" would otherwise open a port somewhere else.
- After the start, everything goes through the public API, as in ADR-035.

### 3. What runs

- The monolith image in exactly the CLI's own version, with SQLite on a named volume. A development build of the CLI has no matching image, so it says so and stops.
- Always `MACHINARCHY_ENVIRONMENT=production`, also when the server is only for this computer. There is one set of rules. One of them has to change first, see §4.
- The easy way sets:

| Setting | Value |
|---|---|
| Owner | `admin`, random password, shown once |
| Hosts it may reach | private networks (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`), port 22 |
| Host keys | a person approves the first key of each host |
| Programs it may run | `uptime`, `df -h`, `free -m`, `uname -a` |
| Off | sign-up, agents, mail, approvals |

### 4. The address

- **Only this computer** (the easy default): published on `127.0.0.1` only, plain HTTP, no proxy. The addresses with `127.0.0.1` and with `localhost` are both allowed origins.
- **The session cookie has to change for this first.** In production it is `Secure` with the `__Host-` prefix, and WebKit, the engine of Safari, drops such a cookie over plain HTTP, also on `127.0.0.1`. New rule in the server: when **every** allowed origin is `http://` to a loopback address, production uses the plain cookie (`auth_token`, not `Secure`, still `HttpOnly` and `SameSite=Lax`). One other origin in the list, and the cookie is `Secure` as today. The other production rules stay.
- **Other computers:** always HTTPS, from Caddy in the same compose file; the server's own port is not published. Caddy gets a public certificate for a public name. For an IP address or an inner name it makes its own certificate authority.
- With its own authority, `init` copies the authority's certificate (never its key) next to the compose file, says that browsers will warn until it is trusted, and prints `machinarchy login ... --ca-file`. The authority lives on its own named volume, so an update keeps it.
- The proxy image is pinned by digest in the built-in compose file and changes only with a CLI release.
- Advanced can use a certificate of your own, or a proxy that already exists; then `init` adds none.

### 5. Secrets

- They are kept in one file, `0600`, in a `0700` folder beside the compose file. Compose hands each one to the server as a file under `/run/secrets`, through `environment:` as the source of the secret, and the server reads it with its `_FILE` setting.
- The owner's password is in a second compose file that is used for the first start only. Once the owner can sign in, `init` starts the server again without it and deletes that file.
- The last lines say to copy the secrets file to a safe place: without the encryption secret every stored credential is lost.

### 6. It never overwrites, and it can be repeated

- A folder with other files in it, or an existing volume with the name, stops the command before anything is written. A new encryption secret would make stored credentials unreadable.
- Before it writes, it checks Docker, the ports and the free space.
- If the start fails, it shows the last lines of the log and keeps the files. The same command in the same folder goes on with the files and secrets that are there; it makes no new ones.

### 7. The server checks its own settings

- The monolith gets `check-config`: it loads the settings, names what is wrong, and ends without opening the database or a port. `init` runs it before the first start. The CLI keeps no copy of the rules.

### 8. Windows

- Not yet. The command says so, starts nothing and writes nothing.

## Consequences

- One command and one answer lead to a server, once the images can be pulled by everyone. **The owner has to make the `machinarchy-monolith` package public on GitHub first.** The code is public already, so this shows nothing new. The easy way must not be released before.
- The CLI depends on Docker's command line for this one group. Its tests use a fake `docker`; a real one is needed for the final check.
- Whoever may start Docker can already control the computer. The command adds no right, but a mistake in it weighs more than in the rest of the CLI.
- The server gets a small security change, the cookie rule of §4, with its own tests and security review, before the easy way is built. On one computer the plain cookie never crosses a network, but a program that already runs there could plant one more easily.
- `init` does not check the image's signature. It relies on HTTPS to the registry and the exact version. The install page tells how to check it.
- Ports that Docker publishes can bypass a firewall such as `ufw`. The second choice opens 80 and 443, and `init` says so.
- The server's container cannot have a read-only root file system, because Compose cannot place these secrets in one.
- Updating, backing up and removing a server stay on the install page. `server upgrade` and `server backup` need their own decision.
- `machinarchy demo` can use the same code with a project name and folder of its own.

## What was tried

On 2026-12-24, on macOS with Compose 5.7.1:

- **Production over plain HTTP on this computer.** The server starts and `machinarchy login` works. In Chrome 156 sign-in and the next request work for `127.0.0.1` and `localhost`. In WebKit (macOS 26.7.3) sign-in answers 200 and the next request 401, for both names; the same test against `development` gives 200 and 200. Safari itself and Firefox were not tried.
- **Secrets through Compose.** From `environment:` the file arrives with the asked owner and mode (`0400`, user 65532), its value is not in `docker inspect`, and an unset variable stops the start. With `read_only: true` Compose refuses. From `file:` Compose ignores owner and mode, so on Linux a `0600` file of the person would not be readable by the image's user 65532.
- **Not tried:** Caddy (its certificate for an IP address, and clients that send no server name), Linux, the oldest Compose version that works, and a full `init`. The step that builds each part has to check it.

## Alternatives considered

- **Only a page with commands:** no exception to ADR-035, but a beginner has to make secrets and edit files by hand. The page is still written, with the same compose file.
- **A shell script to download and run:** no change to the CLI, but it asks people to run an unread script and would be a second program to test and sign.
- **Docker's Go library instead of its command line:** many new dependencies in a CLI that links four modules, and it does not include Compose's file format.
- **`development` for "only this computer":** works in every browser tried and needs no server change, but it also trusts the first key of a host without a person and drops the required network list. A server that people keep would call itself a development server.
- **HTTPS on this computer too:** no cookie change, but a browser warning at the first look and a proxy, for traffic that never leaves the machine.
- **HTTPS inside the server:** no proxy needed, but certificates and their renewal would become our code.
- **Secrets as `file:`:** the usual form, but on Linux the files would have to be readable by others or owned by user 65532.
- **A server binary without Docker:** none is published, and each system would need its own service setup.

## Owner decisions

2026-12-24, all as proposed:

1. The CLI may start `docker` as in §2.
2. "Only this computer" uses `production` too, with the cookie rule of §4.
3. Caddy is the proxy.
4. `machinarchy-monolith` will be made public. The owner does this on GitHub, before the easy way is released.
5. Windows comes later, once somebody can test it there.

## Implementation notes

- 2026-12-24: the compose file is `deployments/production/docker-compose.yml`, with [Install the server](../operator/install.md). What trying it changed: the names in `.env` start with `INSTALL_`, because Compose prefers a variable of the shell to the one in `.env`, and a server would silently run with another encryption secret than the saved one; the server's own settings are in `server.env`; the first owner's password comes from the shell and is in no file; `/metrics` is on a port that is not published. Caddy's certificate for an IP address works, also for clients that send no server name (macOS, Compose 5.7.1; Linux and a public certificate are not tried).
- 2026-12-24: the cookie rule of §4 is built (`Config.SecureCookies`, `internal/platform/bootconfig/http.go`). It is stricter than §4 in one point: a trusted proxy (`MACHINARCHY_TRUSTED_PROXIES`) keeps the cookie `Secure`, because then others may reach the server. The check of the request's origin no longer follows the cookie: in production an `Origin` header with plain HTTP counts only when it is in the list. Browsers do not separate cookies by port, so another web server on the same computer can receive the plain cookie; `docs/operator/settings.md` says so.
- 2026-12-24: the easy way is built (`internal/cli/commands/server`) and the monolith has `check-config`. For this computer only, `deployments/production/this-computer.yml` is written as `docker-compose.override.yml`, so that a plain `docker compose` in the folder does the same as `init`. The first owner's password is in `first-start.env` (`0600`) until the owner can sign in, so that a second try can still show it; then this file and `first-start.yml` are deleted. `init` hands docker no `INSTALL_*`, `COMPOSE_*` or `MACHINARCHY_*` variable of the shell. Besides the commands of §2 it uses only their options, and `docker compose pull` with `--policy missing`. New flags for scripts: `--address` and `--port`.
- 2026-12-24: `--advanced` and `--file` are built. All three ways fill in the same answers (`answers.go`) and render the same files. `docker-compose.override.yml` is now made by the CLI and holds only what differs: `this-computer.yml` is gone. A setting `NAME_FILE` is the path of a file on the person's computer; its content goes into `.env` as `INSTALL_NAME` and from there into a Compose secret. The CLI knows the names of the settings, compared with the server's own by a test, and leaves the values to `check-config`. It refuses a value itself only where the server cannot see the mistake: a setting that the containers decide, a secret as a value, `localhost` for the database or mail server (that is the container), a port used twice, and a certificate that does not fit its key or the address. With a proxy of the person's own on the same computer the server trusts `172.31.250.1`, the address that Docker gives to connections from there. With `--file` an unfinished folder is written again and keeps its random secrets; once the server has run, another encryption secret is refused. Tried on macOS with Compose 5.7.1: PostgreSQL 16 with `verify-full` and an authority of its own, agents, metrics, an own certificate, and the proxy mode without a real proxy in front.
