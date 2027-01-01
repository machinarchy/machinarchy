# ADR-138: `machinarchy doctor` says which of the server's own settings stand in the way

**Status:** Accepted 2027-01-01 (owner), as proposed 2026-12-31, with both recommended answers. Nothing is built yet.
**Date:** 2026-12-31
**Decides:** whether `machinarchy doctor` exists, where it checks, what it checks and who may ask
**Amends:** no ADR. It reverses fixed decision 11 of the [CLI specification](../reference/cli-spec/01-summary.md) for `doctor`; `fix` stays out (§8)
**Builds on:** ADR-025, ADR-035, ADR-099, ADR-116, ADR-118, ADR-123, ADR-126, ADR-131

## Context

- Decision 11 left `doctor` out, because every error carries a next step. That helps only after something has failed. With execution off a person learns it from the first refused run. Without executor builds the run is even accepted, and then fails on every SSH host with `executor_unavailable`.
- `check-config` (`cmd/monolith/main.go`) names every wrong setting at once, before the start. It cannot help here: these settings are **valid**. The server starts with them and only writes a warning to its log (`NewDispatcher` in `internal/bootstrap/runtime.go`).
- `hosts check` looks at one host and connects to it. It says nothing about the server.
- **The variables do not tell what holds.** `MACHINARCHY_EXECUTION_*` and `MACHINARCHY_SSH_*` fill a new database only. After that the runtime configuration decides (ADR-116, ADR-118).
- **No single process knows everything.** The API answers people. The Control Manager starts runs, checks the executor builds and serves agents. In the monolith both are one process; elsewhere they are several, each with its own environment. If `MACHINARCHY_EXECUTOR_DIR` is missing in the Control Manager, the API cannot see it.
- Each process already writes a row to the database every 30 seconds: its role and the revision of the runtime configuration it uses (`runtime_config_process_status`). A row counts for 2 minutes. The API and the monolith both write the role `application`, and the row says nothing about builds or agents.
- Turning execution on, or widening the network rules, needs a fresh code (ADR-123). An owner without a second factor cannot do it, and learns that at the last step.

## Decision

### 1. The server judges, the CLI shows

`machinarchy doctor` asks the server, like every other command (ADR-035). It works from any computer and reads no file of the server. It takes these steps, and stops where it cannot go on:

1. Connect to the saved server, with the usual check of the certificate.
2. `GET /healthz/ready`, which needs no sign-in and names what is not ready, the database first of all.
3. `GET /api/v1/server-check` with the saved sign-in: everything else.

### 2. One new route, for owners in a login session

- `GET /api/v1/server-check` answers one document, not a list, so the paging of ADR-126 does not apply. It changes nothing and is sent with `Cache-Control: no-store`.
- **Only an owner, and no API token**, the same as `GET /api/v1/runtime-config`. It gets its line in the authorization matrix (`ownerHuman`) and in the list of rights. Limited tokens stay refused, because a new route is closed to them.
- An operator or reader sees that the server answers, the database is there and the sign-in works. Then the usual refusal: "This needs the owner role." They could change none of these settings.
- With `MACHINARCHY_OWNER_SECOND_FACTOR=required`, an owner without a second factor is refused as everywhere, and the CLI says how to set one up.

### 3. Every process says what it can do

The row in the database gets a second part, written when a process has finished starting: whether it runs the Control Manager, the version of the checked executor builds or none, whether it serves agents, its Machinarchy version and the name of its machine or container. It holds no path, no address of the database and no secret. One migration, in both databases.

- The API reads these rows. It asks no other process, so no new port or trust between them is needed.
- A process that stops cleanly removes its row, so a corrected setting shows right after the restart. One that crashed counts for up to 2 minutes, and the answer says when it was last seen.
- A process that never finishes starting, for example because a build has the wrong checksum, does not count as running.
- An older process writes no second part. The answer is then "not checked" with that reason, never "ok".

### 4. What is checked

**Problem:** something this server needs or has turned on cannot work. **Warning:** it is off or limited, perhaps on purpose. Anything else is **ok**.

| Check | Problem | Warning | Names |
|---|---|---|---|
| Sign-in | the server refuses the saved sign-in (seen by the CLI) | this owner has no second factor, so cannot turn on execution or widen the networks | `machinarchy login`; *Two-factor sign-in* in the web UI |
| Database | `/healthz/ready` says it is not there | | `MACHINARCHY_DATABASE_URL_FILE`, or `MACHINARCHY_DATABASE_PATH` for SQLite |
| Control Manager | none is running, so runs wait; or a process could not apply the current revision | a process needs a restart for a changed setting | the process; for a restart, the fields that wait |
| Execution | | off | `operations.enabled`; also `operations.allowedPrograms` when that is empty |
| Allowed programs | | | nothing: it says how many entries there are, or "any program" |
| Executor builds | a Control Manager has none | Control Managers have different versions | `MACHINARCHY_EXECUTOR_DIR`, and which process |
| SSH ports | the list is empty: every port is refused | | `ssh.allowedPorts` |
| SSH networks | no address can be reached: production without a list and with private and loopback off, or every listed network is blocked too | | `ssh.allowedCIDRs`, `ssh.allowPrivate`, `ssh.deniedCIDRs` |
| Agent gateway | on, but without a port for agents; on in an API process only, which does not serve it; or off although an agent is enrolled | on, but the API knows no address to tell agents | `MACHINARCHY_AGENT_GATEWAY_ENABLED`, `_GRPC_ADDR`, `_URL` or `MACHINARCHY_PUBLIC_URL` |

- **One bad process is enough for a problem.** Which Control Manager takes a run is chance, so "1 of 2 has no builds" means that runs sometimes fail.
- Each finding says whether the setting is a runtime setting, changed with `machinarchy runtime-config`, or a variable of a named process that needs a restart.
- A test holds that a new database with the default settings gives a warning for execution, and a server without builds a problem, before any run exists.

### 5. What it never does

- It shows no secret and no part of one: no database address, no path, no key, no error text of the database. A setting that holds a secret is only named.
- It changes nothing, not even with a flag.
- It connects to no host and says nothing about one. That is `hosts check`. It does not try whether agents reach the port from outside.
- It is not a security review: `*` as allowed program is shown, not judged.

### 6. What a person sees

```text
$ machinarchy doctor
https://ops.example.com as anna (owner), settings revision 14

  ok       Sign-in           accepted, with a second factor
  ok       Database          answers
  ok       Control Manager   2 running
  warning  Execution         off: this server runs no programs
           Set operations.enabled to true: machinarchy runtime-config publish
  ok       Allowed programs  4 entries
  problem  Executor builds   1 of 2 Control Managers has none (cm-2):
                             runs on SSH hosts can fail with executor_unavailable
           Set MACHINARCHY_EXECUTOR_DIR for cm-2 and restart it
  ok       SSH ports         22
  ok       SSH networks      10.0.0.0/8
  ok       Agent gateway     off

1 problem, 1 warning
```

- `-o json` prints `state`, `revision`, `checks` (`name`, `state`, `summary`, `settings`, `next`) and `processes`. The names and states are stable; the sentences are not. The document also comes when the server does not answer or refuses, with the checks that were not reached as `notChecked`.
- Exit codes are the existing ones (`internal/cli/clierr`):

| Code | When |
|---|---|
| 0 | no problem; warnings are allowed |
| 1 | at least one problem, as with `hosts check` |
| 3 | not signed in, the sign-in has ended, or no owner |
| 4 | the server does not answer, its certificate is not trusted, or its database is not there |
| 6 | the server is older and has no such route |

### 7. When the server does not answer

- The CLI says what it knows itself: the address, and whether the name was not found, the connection was refused, it took too long or the certificate is not trusted. Then what to do **on the server's machine**: read the log, and run `check-config` with the command from the [install page](../operator/install.md).
- It does not look for Docker or for files of a server, also not on the same machine. Only `machinarchy server` may start programs (ADR-120).
- With an older server it shows sign-in and database, and says that the rest needs a newer server. It does not judge the settings itself.

### 8. What changes with acceptance

- In `01-summary.md`, §6: the row "`doctor`, `fix`" becomes "`fix`", and a new decision in §5 records that `doctor` exists since this ADR. `02-commands.md` gets the command.
- ADR-102 §1 and the product vision call the connection test of a new host `machinarchy doctor`. That test is `hosts check` and stays so. The product vision gets the right name.
- The refusal "execution is disabled" and the text for `executor_unavailable` name `machinarchy doctor` for owners. The install page names it after the first sign-in.

## Consequences

- An owner sees before the first run that execution is off or the builds are missing, and which process it is.
- **A stolen account of an operator or reader learns nothing new.** A stolen owner session could read the runtime configuration already. New for it are the names and versions of the processes, whether builds exist and whether agents are served.
- The output names networks and machines. Whoever pastes it into a public ticket shows them.
- Reading is not audited, as with the runtime configuration. Refusals are, as everywhere. The usual limit of requests is enough: one call reads a few rows and connects nowhere.
- Monitoring cannot use it, because API tokens are never owners. `/healthz/ready` and the metrics stay the way for that.
- A new setting that can stand in the way needs a new row in §4. Nothing finds that by itself.

## Alternatives considered

- **Check on the server's machine, beside `check-config`:** works without a sign-in and when the server is down. But it sees the variables of one process and not the runtime configuration, so it would say "execution on" when it is off.
- **The CLI judges from `GET /runtime-config` and its status:** no new route. But the builds and the gateway are not in there, the rules would exist twice, and an older CLI would judge a newer server wrongly.
- **More in `/healthz/ready`:** everybody can read that without a sign-in, and a load balancer would take a server away because execution is off.
- **The API asks each Control Manager over HTTP:** always fresh, but the API does not know their addresses, and they would need a way to trust it.
- **Everybody may ask, and sees only ok or not:** an operator would know sooner why runs fail. But it shows a stolen account what the server can do, and only an owner can act on it.
- **A page in the web UI:** the route could feed one later. The first version is for the person who sets up the server, in the terminal.
- **`doctor --fix`:** the dangerous changes need a fresh code and a look at what is allowed. The variables of a process cannot be changed from outside at all.

## Owner decisions

2027-01-01, accepted as recommended:

1. Only owners may ask. The other way was to show operators the states without values (Alternatives).
2. "Execution off" is a warning, with exit code 0. It is the safe default, and some servers only look at hosts. As a problem, `doctor` would fail there for ever.
