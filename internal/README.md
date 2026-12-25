# Code map

Where things live under `internal/`. For how the processes fit together, see [the architecture notes](../docs/developer/architecture.md); for what the words mean, [the glossary](../docs/developer/glossary.md); for one request followed through the code, [the walkthroughs](../docs/developer/flows/README.md). A new top-level folder needs a row here; `architecture_test.go` fails without it.

## Core: rules and use cases

| Folder | What it is | Go here to… |
|---|---|---|
| [`domain/`](domain/) | Entities, rules and store interfaces; managed resources are in `domain/resource` | change what a Host, Operation or selector is or allows |
| [`service/`](service/) | Use cases: sign-in, members, tokens, audit, managed resources | change what a request does after the handler accepts it |
| [`eventing/`](eventing/) | Versioned event and command contracts, no transport or storage | change an event that goes through the outbox |

## Background work and host execution

| Folder | What it is | Go here to… |
|---|---|---|
| [`controlmanager/`](controlmanager/) | Controllers that reconcile resources, including the Operation lifecycle | change how a resource moves from wanted to actual state |
| [`dispatch/`](dispatch/) | Runs the attempts of Operations over SSH or through agents, and Host probes | change how work is scheduled, run or its outcome decided |
| [`hostaccess/`](hostaccess/) | SSH access to managed Hosts and the pinned executor sent to them | change how the controller talks to a Host over SSH |
| [`agentgateway/`](agentgateway/) | Controller side of the agent protocol: enrolment, leases, signed commands, results | change how agents connect and receive work |
| [`delivery/`](delivery/) | Port and engines (database or broker) that pick an agent's next command | change how queued agent commands are handed out |
| [`broker/`](broker/) | Message bus for the optional broker engine: NATS and RabbitMQ | change or add a message broker |
| [`agentkeys/`](agentkeys/) | Signing keys the agent gateway uses, and their rotation | change key rotation or what agents pin |

## Data, secrets and the API

| Folder | What it is | Go here to… |
|---|---|---|
| [`store/`](store/) | SQLite and PostgreSQL: connection, migrations, one repository set per area | change a query or add a migration |
| [`transport/`](transport/) | HTTP API (`http`) and the gRPC front of the agent gateway (`grpc`) | add or change an endpoint |
| [`secrets/`](secrets/) | Write-only secrets, resolved only for a stated purpose | change how a secret is stored, encrypted or used |
| [`platform/sessionkey/`](platform/sessionkey/) | Signs and verifies login-session tokens with a rotating keyring | change login-session signing |
| [`mailer/`](mailer/) | Sends the invitation email over SMTP | change the invitation email |

## Periodic jobs

| Folder | What it is | Go here to… |
|---|---|---|
| [`jobs/`](jobs/) | The periodic jobs (`auditanchor`, `factshistory`, `outputretention`, `sessionprune`); each runs on a timer | add or change a periodic job |
| [`auditanchor/`](auditanchor/) | Audit anchor records, sinks and store port (the periodic job is `jobs/auditanchor/`) | change audit anchoring |
| [`jobs/factshistory/`](jobs/factshistory/) | Prunes old Host fact history | change how long facts are kept |
| [`jobs/outputretention/`](jobs/outputretention/) | Clears stored output of old finished runs | change how long run output is kept |
| [`jobs/sessionprune/`](jobs/sessionprune/) | Deletes login sessions of all users that ended over 7 days ago, failed sign-ins that no longer count, and audit events that an owner's prune left behind | change how long ended sessions are kept |

## Process wiring and operations

| Folder | What it is | Go here to… |
|---|---|---|
| [`platform/`](platform/) | Helpers every binary shares: `bootconfig`, `runtimeconfig`, `telemetry`, `healthcheck`, `buildinfo`, `sessionkey`, `leasekeep` | change one of those helpers |
| [`bootstrap/`](bootstrap/) | Assembles adapters and components for the server binaries | wire in a new component or change startup and shutdown |
| [`platform/bootconfig/`](platform/bootconfig/) | Parses and validates startup settings (environment variables) | add or change a startup setting |
| [`platform/runtimeconfig/`](platform/runtimeconfig/) | Settings stored in the database and changed while running | change a setting that applies without a restart |
| [`platform/telemetry/`](platform/telemetry/) | OpenTelemetry setup, and the guard that keeps a panic in a background job from ending the process | change how traces and metrics are exported |
| [`platform/healthcheck/`](platform/healthcheck/) | The `healthcheck` subcommand used by container images | change the container health check |
| [`platform/buildinfo/`](platform/buildinfo/) | Version information built into the binaries | change what a binary reports about itself |
| [`platform/leasekeep/`](platform/leasekeep/) | Renews a lease while its work runs, and ends the work before the lease does | change how a lease is renewed or given up |

## CLI and tests

| Folder | What it is | Go here to… |
|---|---|---|
| [`cli/`](cli/) | The `machinarchy` command tree; talks to the server over its HTTP API | add or change a command |
| [`testutil/`](testutil/) | Shared test helpers: PostgreSQL, SSH server, fake executor | find or add a test fixture |

## Dependency rules

Each rule is checked by a test.

- Adapters do not import each other: `agentgateway`, `hostaccess`, `mailer`, `store`, `transport`, each engine in `broker/` and each engine in `delivery/`. Shared types go in `domain`, ports in their own package. The one exception is `transport/grpc` importing `agentgateway` ([`architecture_test.go`](architecture_test.go)).
- Controllers do no remote I/O: `controlmanager` does not import `agentgateway`, `broker`, `dispatch`, `hostaccess`, `mailer` or `transport` ([`architecture_test.go`](architecture_test.go)).
- Inside `agentgateway`, no code imports a NATS or RabbitMQ client library ([`agentgateway/imports_test.go`](agentgateway/imports_test.go)).
- The CLI reaches the server only through its public HTTP API: no services, store or database, and only `cli/api` speaks HTTP ([`cli/cli_test.go`](cli/cli_test.go)).
- The CLI's building blocks (`sanitize`, `msg`, `ui`, `group`, `clierr`) import only what the test lists, and the CLI binary links a fixed set of third-party modules ([`cli/imports_test.go`](cli/imports_test.go)).
