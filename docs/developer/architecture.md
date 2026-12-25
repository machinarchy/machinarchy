# Architecture and implementation status

This page describes the system as it is. Design history lives in [the ADRs](../adr/README.md) and [the archived phase documents](../history/archive/); `AUDIT` ids in docs and comments refer to audit notes that are not part of the repository.

## Runtime shape

One Go module, ports and adapters:

```text
cmd/{api,controlmanager,monolith}      cmd/machinarchy (CLI, HTTP client only)
        │                                      │
internal/bootstrap ── composes ───────────────┘ (via /api/v1)
        │
transport/http (Echo; httperr; v1 handlers)
        │
service (ManagedResourceService, auth, members, tokens, audit)
        │
domain + domain/resource (Host, AccessProfile, Operation, selectors)
        │
store: accounts · resources · runtimeconfig · secrets   ← dialect-neutral (store/sqldialect)
        │
SQLite (single node)  or  PostgreSQL (shared)
```

Adapters (`store`, `transport`, `hostaccess`, `agentgateway`, `mailer`, each broker engine) do not import each other: shared types live in `domain` and `domain/resource` (agents, enrolment tokens, signing keys and their store ports). The one exception is `transport/grpc`, the gRPC front of `agentgateway`. `internal/architecture_test.go` enforces this.

- **API** (`machinarchy-api`) serves `/api/v1` and health/metrics. It does SSH work in one case: the on-demand Host check (`POST /managed/hosts/{id}/check`) connects from this process and opens the Host's credential for it. Commands are executed by the Control Manager's dispatchers.
- **SSH tasks** (command runs, detached runs, `system.facts`) run through the pinned `machinarchy-agent` build as `exec --stdio`: `internal/hostaccess/executor` uploads, verifies and calls it with a signed request, and `internal/dispatch/ssh` decides outcomes (ADR-075). Command runs are SSH-only.
- **Control Manager** (`machinarchy-controlmanager`) runs the controllers from the transactional outbox and the dispatchers that execute Operations over SSH and through agents. Controllers do no remote I/O: Host checks are probes that report back to the Host controller, and `internal/architecture_test.go` forbids controller packages from importing adapters or transports ([ADR-074](../adr/ADR-074-one-reconcile-engine-and-dispatchers.md)).
- **Monolith** (`machinarchy-monolith`) runs both in one process.
- **CLI** (`machinarchy`) talks only to the public HTTP API (ADR-035, enforced by a test). One exception: `machinarchy server init` starts `docker` and writes the files of a server from `deployments/production/` (`internal/cli/commands/server`, [ADR-120](../adr/ADR-120-cli-sets-up-a-server-with-docker.md)).
- The host **agent** lives in a separate repository (`machinarchy-agent`, which also holds the wire protocol module `protocol/`). The controller reaches agents only through the agent gateway (gRPC, ADR-059); agent capabilities run as Operations (ADR-057).

## Resource model

- **Managed Host** (`managed_hosts`): name, labels, environment, desired presence, Access Profile binding, endpoint and trusted host keys; observed phase and conditions written by the Host controller. Revisions guard every write.
- **Access Profile** (`access_profiles`, immutable revisions): connector, username, authentication method and a version-pinned SecretRef. Binding a host to a profile, or changing a bound host's endpoint or trust, needs the workspace owner.
- **Host Group** (`host_groups`, `host_group_includes`; ADR-071): a saved selector and/or included groups of the same workspace. Managed through the API; target rules and the Host list resolve membership on each request, never storing it. Writes are serialized per workspace and refuse cycles and exceeded bounds.
- **Operation** (`operations`, `operation_targets`): an immutable spec holding one task (`exec.run` with argv and no shell, or an agent capability; ADR-081) with per-target state. Targets record their results with single-row forward-only writes. Cancellation is recorded and observed by the worker; the Operation controller dispatches each target attempt at most once, so uncertain executions become `Interrupted` and are never replayed (ADR-074).
- **Selectors** (`domain.Selector`): `key=value`, `!=`, `in`, `notin`, `key`, `!key` with `*`/`?` globs. For hosts, `id`, `name`, `environment`, `phase`, `presence` and `profile` are built in; `facts.*` keys read stored Host facts, including `facts.custom.<key>` (an unknown value satisfies no `!=`/`notin`); anything else is a label. `POST /managed/operations/preview` resolves a rule and returns a targets hash that a submission can require.

## Persistence

- Schema migrations per dialect (`store/migrations/*/`): the frozen baseline `000017_baseline.up.sql`, then one numbered file per change (ADR-055). A database that records a version the build does not ship is refused.
- `managed_host_facts` keeps the latest facts of each host from a `system.facts` run: reported by its agent, or, on SSH hosts, by the same provider run once through the uploaded executor (ADR-057 amendment, ADR-075) (a JSON document, so new fields need no migration; its lists are bounded on ingest). They are observations apart from the Host resource: never desired state, and removed with the Host.
- `managed_host_fact_history` keeps the changes of those facts, written in the same transaction, at most 100 entries per host; `MACHINARCHY_FACTS_HISTORY_RETENTION` prunes by age (`internal/jobs/factshistory`). It is not used by selectors.
- `managed_host_inventories` and `managed_host_packages` keep the latest package inventory of an agent host from `system.packages` (ADR-070): one header and one row per package, replaced in one transaction, no history. `MACHINARCHY_PACKAGES_REFRESH_INTERVAL` runs the same refresh controller as below for it; `operations.task_name` tells the two refreshes' earlier runs apart.
- With `MACHINARCHY_FACTS_REFRESH_INTERVAL` set, the Control Manager submits `system.facts` capability Operations with no creator (a zero `ActorRef`) for agent Hosts with stale facts, and with `MACHINARCHY_FACTS_REFRESH_SSH` for SSH Hosts. The refresh is an engine controller with one key per workspace, stepped once a minute under that key's lease; earlier Operations are its only record of attempts: a capability Operation with no creator is taken to be a refresh of that capability.
- With `MACHINARCHY_DRIFT_CHECK_INTERVAL` (default 15 minutes, `0` = off), the `drift-check` controller in `internal/controlmanager/drift_check.go` re-observes every `detect` assignment: one key per workspace, at most 20 checks per step, due by the last row of `config_reconciliations`. A check calls `ManagedResourceService.CheckConfigAssignment`, which makes an ordinary plan with no creator (audit source `drift-check`) and records it; a rule that cannot be planned is recorded as refused. A second pass of the same step checks early, after a 5 minute cooldown, assignments that changed or match a Host in `config_host_events` (one row per Host, written by agent enrolment, agent reconnect and changed facts), through `CheckTriggeredConfigAssignment`.
- `store/accounts` (users, memberships, API tokens, environments, audit chain), `store/resources` (managed resources, outbox, leases; split into `core`, `hosts`, `operations` and `configs`, composed by `resources.Store`) and `store/runtimeconfig` (runtime configuration revisions) and `store/secrets` (Secret Store) each have one implementation for both dialects; `store/sqldialect` holds the dialect, placeholder and error helpers. Timestamps are RFC 3339 text in both dialects.
- The audit trail is append-only (triggers) and hash-chained per workspace. Every sensitive change writes its event in the same transaction.
- **Locks (PostgreSQL).** Transactions of `store/resources` and `store/agents` run through `store/txn`, so that work on the same Host cannot end in a deadlock. They lock in one order: the row the work belongs to (schedule, assignment, rollout or workflow run, enrolment token); Hosts by ID; Access Profiles by ID; the lease and the agent; what hangs on a Host. The audit chain comes last: `txn.AuditLast` keeps the events of a transaction and writes them just before the commit. A transaction that PostgreSQL still ends for a deadlock runs again, at most 4 times in all, and then fails with `domain.ErrBusy` (503); so the function given to `txn.Run` must start from nothing on each try. `store/accounts`, `store/secrets` and `store/runtimeconfig` write their event themselves, after their rows.
- PostgreSQL uses the pgx driver, delivery claims with `SKIP LOCKED`, fenced per-resource leases and advisory locks for the audit chain and owner changes. SQLite is a single-manager profile with one connection.

## API conventions

- Errors: `{"error": "...", "code": "..."}` everywhere (`transport/http/httperr`), including the framework's own 404/405/413.
- Lists: `{"items": [...], "nextCursor": "..."}` with keyset pagination.
- `docs/api/swagger.json` (and `.yaml`) is generated by `make api-docs`; a test fails when a registered route is missing from it.

## Operations

- One shutdown budget (`MACHINARCHY_SHUTDOWN_TIMEOUT`, default 25s) covers HTTP drain, worker drain and runtime close; keep it below the orchestrator's grace period.
- Panics in background work are isolated: a target whose dispatch panics fails with `worker_panic` and its siblings continue. A panic in an agent gRPC call fails that call only (`internal/transport/grpc/panics.go`).
- `make smoke` runs the CLI end to end against a fresh monolith.

## Known limitations

- Agents reach the controller only through the agent gateway over gRPC ([ADR-059](../adr/ADR-059-agent-gateway-transport.md)). The gateway lives in `internal/agentgateway` (gRPC adapter in `internal/transport/grpc`, enrolment, leases; the Agent, enrolment token and signing key types are in `internal/domain/resource`) and is served from `internal/bootstrap/agentgrpc.go` on its own listener when configured. It delivers command rows through the `internal/delivery` port ([ADR-082](../adr/ADR-082-agent-delivery-port.md)): `delivery/database` (default; row claims, PostgreSQL `LISTEN/NOTIFY`, a 2 s poll) or `delivery/brokered`, which relays row IDs through `internal/broker` (`nats`, `rabbitmq`) when `MACHINARCHY_BROKER_ENGINE` names one. Rows are the source of truth with both, and only controller processes reach a broker. Kafka is not built. The agent itself lives in a separate repository.
- `RunSpec.Concurrency` bounds parallel targets per Operation (`internal/controlmanager/operation_controller.go`); targets are not otherwise scheduled across replicas.
- Metrics cover HTTP, the database pool, the control manager (`internal/controlmanager/metrics.go`: reconciles, duration, outbox deliveries, queue depth), the dispatchers' slots per work class (`internal/dispatch/slots`) and execution (`internal/dispatch/core/metrics.go`: operations in progress, targets, durations, detached launches/polls).
- One shared workspace; owners can list, re-role and remove members, but email invitations (`members invite`) and owner-added users (`members add`) are the ways in (ADR-060, one-time tokens, no temporary passwords).
