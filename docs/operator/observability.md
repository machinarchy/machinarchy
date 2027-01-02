# Observability

Metrics, queues, audit anchors, and the facts and packages reported by hosts.

## Metrics

`/metrics` needs no sign-in. The API and the monolith serve it on
`MACHINARCHY_METRICS_LISTEN_ADDR`, an address of its own such as `:9090`. When
that is not set, production does not serve `/metrics` and logs a warning at the
start; development serves it on the API port. The value `api` keeps it on the
API port in production too: then block `/metrics` for the outside at your proxy.

The Control Manager serves `/metrics` on that address too, and then only there.
When it is not set, or `api`, `/metrics` is on the Control Manager's own
`MACHINARCHY_LISTEN_ADDR`, in production too: that port serves the health checks
and nothing else. Never make it public.

| Metric | Meaning |
|---|---|
| `machinarchy_http_requests_total`, `_http_request_duration_seconds` | API traffic by method, route template, status. |
| `machinarchy_db_connections_*`, `_db_connection_waits_total` | Database pool. Rising waits: pool too small or slow queries. |
| `machinarchy_controlmanager_reconciles_total{controller,outcome}` | `success`, `retry` (re-queued with backoff), `permanent_error`. |
| `machinarchy_controlmanager_reconcile_duration_seconds` | Per-controller latency. |
| `machinarchy_controlmanager_queue_depth{controller}` | Keys waiting in a controller's queue; sustained growth means reconciles are slower than changes. |
| `machinarchy_controlmanager_queue_wait_seconds{controller}` | Time from enqueue (or a retry falling due) to step start. |
| `machinarchy_controlmanager_queue_dropped_total{controller}` | Keys refused by a full queue. They are not lost: the event is redelivered, or the resync waits for room. |
| `machinarchy_controlmanager_outbox_deliveries_total{outcome}` | `claimed`, `quarantined` (invalid events). |
| `machinarchy_controlmanager_host_key_events_total{event}` | Hosts entering `pending_approval` or `changed` (an untrusted key), and TOFU pins (`tofu_pinned`); once per transition, not per retry. |
| `machinarchy_dispatch_slots_in_use{class}`, `_slot_wait_seconds{class}`, `_refused_total{class}` | Dispatcher slots by work class: `probe`, `plan`, `run`. See [dispatcher classes](#dispatcher-classes). |
| `machinarchy_operationworker_operations_in_progress`, `_targets_total{state}`, `_target_duration_seconds`, `_panics_total` | Command execution by the dispatcher (the `operationworker` prefix is its old name, kept). |
| `machinarchy_operationworker_running_targets`, `_detached_launches_total{outcome}`, `_polls_total{outcome}`, `_poll_duration_seconds`, `_lost_targets_total` | Detached runs: targets running on hosts; launches `confirmed`, `unconfirmed`, `relaunched` or `failed`; polls `ok` or `unreachable`, or `unreadable` when what is stored of a run cannot be read; targets ended `Lost`. |
| `machinarchy_approvals_pending`, `_hosts{state}`, `_schedules_suspended`, `_oldest_queued_run_age_seconds`, `_oldest_undelivered_event_age_seconds`, `_backlog_collection_success` | What waits, read from the database: see [what waits](#what-waits). |
| `machinarchy_authz_denied_total{target}`, `machinarchy_audit_anchors_total`, `_audit_anchor_failures_total`, `_audit_anchor_refused_total`, `_audit_anchor_lag_seconds` | Authorization denials (every one, not deduplicated); audit anchors acknowledged and failed, and of the failed those the sink refused for good (check its address and token); age of the oldest audit head the sink has not acknowledged. |
| `machinarchy_agent_gateway_registrations_total{outcome}`, `_lease_renewals_total{outcome}`, `_results_total{status}`, `_commands_total{type,outcome}`, `_secret_requests_total{outcome}` | Agent traffic; `invalid` counts unauthenticated messages, `error` those that could not be checked or stored because the database did not answer (the agent is told to try again), `limited` renewals over the agent's own rate limit, `clock` renewals sent more than 2 minutes away from the server's time. |
| `machinarchy_agent_gateway_grpc_refused_total{reason}` | Calls and connections the agent listener refused at a limit: `rate`, `pending`, `address_pending`, `connections`, `address_connections`. See [agent gRPC service](agents.md#agent-grpc-service). |
| `machinarchy_agent_gateway_certificate_not_after_seconds{certificate}` | When the certificate of the agent port ends, as a Unix time: `own` (made by the server, renewed daily) and `files`. See [the certificate of the agent port](agents.md#the-certificate-of-the-agent-port). |
| `machinarchy_agent_gateway_grpc_panics_total{method}` | Agent calls that ended with a panic, which is a bug. Only that call fails; the log has the stack. |
| `machinarchy_join_tokens_needing_attention{reason}` | Join tokens that `ends_soon` (the last quarter of their life, at most seven days), are `full` or have `refused` a server. See [new servers that add themselves](../user/join.md). |
| `machinarchy_join_hosts_forgotten_total`, `machinarchy_join_forget_failures_total`, `machinarchy_join_forget_held_total` | Hosts removed by `--forget-after`, passes of that job that failed, and passes that counted nothing because no other host reached the same way (over SSH, or by its agent) answered or most watched hosts were silent. Alert on the last: a network may be down, or hosts that are gone for good wait to be removed by hand. |
| `machinarchy_job_panics_total{job}` | Passes of a background job that ended with a panic, which is a bug: also steps of a controller (`reconcile`), handled events (`outbox-dispatch`) and Host checks. The job runs again at its next interval. The log has the stack and the type of the value, not the value, which can quote a row or a secret. |
| `machinarchy_agent_delivery_queued{engine,kind}`, `_oldest_seconds` | Commands (`command`) and result acknowledgements (`ack`) not yet delivered, and the age of the oldest whose agent holds a live lease. Every replica reports the same totals: do not sum them. |
| `machinarchy_agent_delivery_sends_total{engine,kind}`, `_undeliverable_total`, `_claim_wait_seconds` | Sends to agent streams; commands given up after the fifth send; time from queueing to the first send. |
| `machinarchy_agent_delivery_broker_given_up_total{engine="nats"}` | Commands that NATS stopped offering after 20 deliveries that failed on the server, for example because the command could not be signed. Such a command is not sent again and ends as expired. The log names the command and the agent. A server that stops during the last delivery does not count it. |

### Alerts

[`deployments/prometheus/machinarchy.rules.yml`](../../deployments/prometheus/machinarchy.rules.yml)
holds alert rules for Prometheus, ready to load. The
[runbook](runbook.md#alerts) says for each alert what to do.

1. Scrape every process (API replicas, Control Managers, monolith) at least
   every 30 seconds. Any job name will do.
2. Put the file beside `prometheus.yml` and name it there:

   ```yaml
   rule_files:
     - machinarchy.rules.yml
   ```

3. Give the severities `critical`, `warning` and `info` a receiver in
   Alertmanager.

The limits are starting points. Change them in your copy where another number
is normal for you, for example `MachinarchyHostsUnreachable` when some hosts
are switched off at night, and `MachinarchyAuditAnchorLate` when
`MACHINARCHY_AUDIT_ANCHOR_INTERVAL` is not 5 minutes. After a change,
`promtool check rules machinarchy.rules.yml` says whether Prometheus can read it.

The rules cannot see everything:

- **Readiness** is known when something asks `/healthz/ready`: the image does so
  every 15 seconds, a load balancer or a probe elsewhere. A process without the
  API (Control Manager) does not count these answers. Watch it with the `up`
  metric of Prometheus or a probe; when none runs, `MachinarchyRunsNotStarting`
  and `MachinarchyEventsNotHandled` fire.
- **One process of several** that is gone: use `up == 0` for your job.
- **Agent, dispatcher and audit anchor alerts** read metrics that exist only
  where that part runs.
- **The database and the backups** are outside Machinarchy. Rules for them are
  below.

The same file keeps the [service objectives](maintenance.md#service-objectives)
as numbers (`machinarchy:...`), so you can look back over weeks.

**Database size and backup age.** Machinarchy knows neither. These examples use
the [PostgreSQL exporter](https://github.com/prometheus-community/postgres_exporter)
and the [node exporter](https://github.com/prometheus/node_exporter); other
tools have other names. Set the size to what your disk holds.

```yaml
- alert: MachinarchyDatabaseLarge        # PostgreSQL
  expr: pg_database_size_bytes{datname="machinarchy"} > 50e9
  for: 1h
- alert: MachinarchyDiskFillsUp          # SQLite, or the disk of PostgreSQL
  expr: predict_linear(node_filesystem_avail_bytes{mountpoint="/data"}[1d], 7 * 86400) < 0
  for: 1h
- alert: MachinarchyBackupOld            # more than the interval of your backups
  expr: time() - machinarchy_backup_last_success_timestamp_seconds > 26 * 3600
- alert: MachinarchyBackupUnknown
  expr: absent(machinarchy_backup_last_success_timestamp_seconds)
  for: 1h
```

The backup script writes that last metric when the backup worked, for the
textfile collector of the node exporter
(`--collector.textfile.directory=/var/lib/node_exporter`):

```sh
f=/var/lib/node_exporter/machinarchy_backup.prom
echo "machinarchy_backup_last_success_timestamp_seconds $(date +%s)" > "$f.tmp" && mv "$f.tmp" "$f"
```

With `umask 077` in the script, add `chmod 644 "$f.tmp"` before the `mv`, or the
exporter cannot read the file.

### What waits

Every process, the API too, reads these from the database when scraped (at
most once in 10 seconds), so the two ages keep growing while no Control
Manager or dispatcher runs.

| Metric | Meaning |
|---|---|
| `machinarchy_approvals_pending` | Runs that wait for an approval. |
| `machinarchy_hosts{state}` | `healthy`, `checking`, `key_check`, `key_changed`, `unreachable`, `attention`, as the web UI names them. |
| `machinarchy_schedules_suspended` | Suspended schedules. |
| `machinarchy_oldest_queued_run_age_seconds` | Wait of the oldest queued run, counted from its approval if it needed one; 0 when none waits. |
| `machinarchy_oldest_undelivered_event_age_seconds` | Age of the oldest event the Control Manager has not handled; 0 when none waits. Quarantined events are not counted. |
| `machinarchy_backlog_collection_success` | 0 when the database could not be read; the other metrics of this table are then left out. |

No label holds a name, and the numbers cover all workspaces. With several
processes (API replicas, several Control Managers) every one reports the same
totals: combine them with `max`, never `sum`.

### Dispatcher classes

Dispatchers do all remote work. Each work class has its own slots, so a full
class takes none from another (ADR-074 §4). `MachinarchySlotWaitLong` fires when
a class's p95 `machinarchy_dispatch_slot_wait_seconds` stays above its bound for
10 minutes:

| Class | What holds a slot | Slots (default, range) | p95 wait bound | Setting to change |
|---|---|---|---|---|
| `probe` | one Host check or key scan | 16 (1–128) | 30 s | `MACHINARCHY_HOST_PROBE_SLOTS` (restart) |
| `plan` | one plan or apply Operation (none exist yet) | 4 | 60 s | none yet |
| `run` | one Operation with targets in this process | `controlManager.workers`, 4 (1–128) | 60 s | `controlManager.workers` (restart) |

`refused_total` counts work turned away from a full class. A refused run is
offered again within a second; a refused probe (more than
`workQueue.capacity` Hosts waiting) within five seconds.

A Host's `Ready` and `Reachable` are written when its probe reports. A new or
changed Host shows `ProbePending` (or `NotObserved`) until then and is probed
before periodic re-checks, which keep the last result in place. With no result
for twice `controlManager.resyncSeconds`, both become `Unknown` with reason
`ProbeOverdue`. One check is bounded by `reconciliation.timeoutSeconds`.

How often a Host is checked again:

| Host | Next check |
|---|---|
| `Ready` over SSH (`SSHVerified`) | `reconciliation.sshHostCheckSeconds` after its last check (default 10 minutes), plus a fixed share of up to a tenth of that per Host, so checks spread out |
| `Ready` through its agent | every `controlManager.resyncSeconds`; nothing is sent to the host |
| Not `Ready` | after `reconciliation.managedHostResyncSeconds` |

A new or changed Host, a changed Access Profile and a host-key failure on a run
are checked at once. So is an agent host whose agent comes back after its lease
ran out. One server looks every 15 seconds for leases that ended, so a host
whose agent is gone says `AgentDisconnected` about 20 seconds after that, and
counts as `unreachable`. When very many agents go at once, the checks follow
`workQueue.ratePerSecond` (20 a second by default). For one lease time
(`MACHINARCHY_AGENT_GATEWAY_LEASE_TTL`, one minute) after a start, a server does
not call a ready host's agent gone. The last check time is `status.lastObservedAt` (the
`CHECKED` column of `machinarchy hosts`), so restarts do not recheck every Host.
For a `Ready` SSH Host, `ProbeOverdue` starts twice
`controlManager.resyncSeconds` after the check was due, not after the last one.

**Limitations.** `Ready` can be as old as the interval: an idle SSH Host that
became unreachable, changed its key or lost its credential shows up to about 11
minutes late with the default. Each check is one login in the log of the server. A run
still verifies the host key and signs in itself. A rotated secret does not
trigger a check; use `machinarchy hosts check` (which stores nothing) or lower
the interval. A Control Manager that crashes between receiving a recheck event
and finishing the check leaves that Host to its interval.

### 2,000 agent hosts

Measured on 2026-12-30 with 2,000 simulated agents (heartbeat 15 s, lease one
minute, command streams open, no runs), the server, the agents and PostgreSQL 16
in Docker on one Intel i7-9750H laptop, against 0.62.1, which has no status
check of its own for agents. Read the figures as a size, not as a promise.

| | 0.62.1 | 0.63.0 and the fixes after it |
|---|---|---|
| Database statements a second, all connected | about 1,550 | about 1,800 |
| Hosts called gone although their agent was back, after a restart (server away 90 s, three restarts) | 281 to 302 | none |
| Server ready after a restart | 62 to 65 s | 68 to 69 s |
| The last agent back after the server started | 31 to 33 s | 31 to 32 s |
| Every agent gone at once: the last Host says so after | 8 minutes | 3.5 minutes |

The added statements are mostly the start and end of the transaction a lease
renewal now is. Most of the load in both is one read of the agent's row, by the
command streams and the renewals. Execution time varied too much between runs on
the shared machine to compare. Agents reach the gateway as soon as the server
starts, before it is ready for the API, so a slow start does not by itself get
hosts called gone. The measurement is `TestAgentFleetStatusLoad` in
`test/bench`.

### Controller queues

Each controller has its own bounded queue, workers, rate limit and step
timeout, so one kind cannot take another's capacity (ADR-074 §2).
`MachinarchyQueueWaitLong` fires when a controller's p95 queue wait stays above
its bound for 10 minutes:

| Controller | p95 queue wait bound |
|---|---|
| `host` | 60 s |
| `schedule` | 30 s |
| `facts-refresh`, `packages-refresh` | 60 s |

`schedule` and the refreshes have one worker each and fixed settings; the
table below is about `host`.

What to change in the runtime configuration (all need a restart). The
defaults need no change on a small fleet.

| Symptom beside the long wait | Setting (default, range) |
|---|---|
| `reconcile_duration_seconds` normal, many keys queued | `workQueue.ratePerSecond` (20, 1-10000): steps started per second |
| Steps are slow (slow hosts) | `controlManager.workers` (4, 1-128); or lower `reconciliation.timeoutSeconds` (30, 1-3600) |
| `queue_dropped_total` rising | `workQueue.capacity` (1024, 1-100000) |

A large fleet queues every Host at each startup and resync; at the default
rate 1,000 Hosts take about 50 s, so a short spike is expected.

Traces: HTTP spans through OpenTelemetry when `OTEL_EXPORTER_OTLP_ENDPOINT`
is set. Logs: JSON (`log/slog`) on stdout; every error log carries the cause
under `"error"`.

### Leak alerts and the soak

Every process exports `go_goroutines` and `process_resident_memory_bytes`. A leak shows as a line that only rises. `MachinarchyGoroutinesRising` and `MachinarchyMemoryRising` of the [alert rules](#alerts) look for it.

Tune the 1.2 factor to your normal daily swing. Take a goroutine dump and a heap profile (below) when either fires.

Before a release that touches leases, dispatch, the agent gateway or brokers, the owner runs `make test-soak` (default 2 h, `SOAK=30m` for a shorter run; needs Docker). It drives steady Operations and reconnects an agent every 10 minutes, samples both API replicas and both Control Managers every 30 s, and fails when the last quarter's average goroutines or memory is above the first quarter's by more than 25% plus 20 goroutines, or 50% plus 32 MiB (the first tenth is ignored as warm-up). Memory is resident memory, or `go_memstats_sys_bytes` where the process does not export it (macOS). The margins are loose and will be tightened with data. Agents do not serve `/metrics`, so their reconnects are judged through the gateway. `MACHINARCHY_HA_SOAK_HOSTS=500 make test-soak` runs the soak with that many SSH hosts (a multiple of 10), all assigned a configuration in detect mode, and also fails when a drift check is late or incomplete.

## Profiling

`MACHINARCHY_PPROF_ENABLED=true` (default `false`) serves Go's `/debug/pprof/`
on the metrics listener, next to `/metrics`. It needs an address in
`MACHINARCHY_METRICS_LISTEN_ADDR`: without one, or with `api`, startup fails,
and the API listener never serves profiles. The Control Manager does the same
on its metrics listener. Off, `/debug/pprof/` is a 404.

```sh
go tool pprof "http://<metrics-addr>/debug/pprof/profile?seconds=30"   # CPU
go tool pprof "http://<metrics-addr>/debug/pprof/heap"                 # memory in use
curl -o goroutines.txt "http://<metrics-addr>/debug/pprof/goroutine?debug=2"
```

The metrics listener has no authentication. Keep it on an internal network
only (loopback, a pod network, or a firewall rule), and turn profiling off
when done. A CPU profile costs CPU for its duration. A heap profile and a
goroutine dump describe internals, and a heap profile can contain secret bytes
that are in memory (tokens, keys, plaintext secrets): treat the file as a
secret and do not attach it to a ticket.

## Metrics cardinality

Reviewed 2026-12-01 against every `prometheus.New*Vec` in the tree. Each label takes values from a fixed set, so series count does not grow with hosts, users, Operations or requests:

| Metric | Labels | Value set |
|---|---|---|
| `http_requests_total`, `_duration_seconds` | `method`, `route`, `status` | The nine standard HTTP methods, any other as `other` (also in the request log and in traces); the router's route template (never the URL, so IDs do not appear; unmatched paths collapse into `unmatched`); status codes. About routes x methods x a few statuses. |
| `controlmanager_queue_depth`, `_queue_wait_seconds`, `_queue_dropped_total` | `controller` | Registered controllers (a handful). |
| `controlmanager_reconciles_total`, `_duration_seconds` | `controller`, `outcome` | Registered controllers (a handful); 3 outcomes. |
| `controlmanager_outbox_deliveries_total` | `outcome` | `claimed`, `quarantined`. |
| `controlmanager_host_key_events_total` | `event` | 3 events. |
| `operationworker_targets_total`, `_launches_total`, `_polls_total` | `state` / `outcome` | Target states; launch and poll outcomes. |
| `agent_gateway_*_total` | `outcome`, `status`, `type` | Fixed protocol enums; unauthenticated input maps to `invalid`, never to a label value. |
| `agent_gateway_grpc_refused_total` | `reason` | The five limits; never the address. |
| `agent_gateway_grpc_panics_total` | `method` | The five methods of the service. |
| `agent_gateway_certificate_not_after_seconds` | `certificate` | `own` or `files`. |
| `agent_delivery_*` | `engine`, `kind` | Three engines, `command` or `ack`; never the agent (ADR-044). |
| `agent_delivery_broker_given_up_total` | `engine` | `nats` only. |
| `job_panics_total` | `job` | `agent-delivery`, `agent-gateway`, `audit-anchor`, `facts-history`, `host-probe`, `join-forget`, `outbox-dispatch`, `outbox-prune`, `output-retention`, `reconcile`, `resync`, `session-prune`, `work-retention`. |
| `authz_denied_total` | `target` | A permission name, `human_session_required`, `owner_only`, `scoped_token_route`, `limited_token_route` or `cross_origin`. |

No label carries a host, user, account, workspace, token, command, address or error text. Keep it so: add such identifiers to logs and the audit trail, not to metrics. A new label needs a bounded value set stated in the pull request, and an unknown value must be mapped to a fixed bucket.

## Audit events for environments and access profiles

| Action | Target | Details |
|---|---|---|
| `environment.created` | `environment` (its ID) | `name`, `protected` |
| `environment.protection_changed` | `environment` | `name`, `protected` |
| `environment.default_access_changed` | `environment` | `name`, `access_profile_id` (empty: none) |
| `environment.deleted` | `environment` | `name`, `member_roles_removed`, `token_scopes_removed` (rows that went with it) |
| `access_profile.created`, `access_profile.revised` | `access-profile` | `revision`, `checksum` |
| `access_profile.deleted` | `access-profile` | `action` (`tombstoned`) |

Join tokens add `join_token.created` and `join_token.revoked`, a server that came in with one `resource_host.joined`, and one that `--forget-after` removed `resource_host.forgotten` (`name`, `token_name`, `forget_after`, `unanswered`).

Each event is written in the same transaction as the change, and the actor is the caller. Access Profile deletions made before this list existed were recorded as `resource_host.updated` with `{"action":"tombstoned"}`; they keep that name, so a filter over history needs both.

## Audit anchors

The audit trail is hash-chained inside the database, so a database
administrator can rewrite it or cut its newest events without `audit verify`
noticing. With an anchor sink the Control Manager (or monolith) writes the
head hash of each workspace's chain to storage outside the database
([ADR-063](../adr/ADR-063-audit-anchor-sink.md)). Records hold hashes and counters
only and chain to each other.

- `MACHINARCHY_AUDIT_ANCHOR_SINK=file` appends JSON lines to
  `MACHINARCHY_AUDIT_ANCHOR_FILE` (absolute path, created `0600`, fsynced).
  Make it tamper-resistant yourself: an append-only mount or `chattr +a`, a
  separate OS user, or a shipper to WORM storage. The file is only as strong as
  that.
- `MACHINARCHY_AUDIT_ANCHOR_SINK=http` POSTs each record to
  `MACHINARCHY_AUDIT_ANCHOR_URL` (https; plain http only in development) with
  an optional bearer token (`_TOKEN_FILE`, 0600, or `_TOKEN`) and an
  `Idempotency-Key` of the record's `anchorHash`. A 2xx answer acknowledges it;
  redirects are not followed. Delivery is at least once. When an answer is lost,
  the next record for the same head has a later time and so another
  `anchorHash`; keep both, `audit verify --anchors` accepts them.
- A workspace is anchored when its head changed, at most once per
  `MACHINARCHY_AUDIT_ANCHOR_INTERVAL` (default `5m`, minimum `10s`), and at once
  after a prune. Audited work is never blocked by the sink; failures are retried
  with backoff, up to 5 minutes, and show in the metrics above. After a refusal
  that will not change by itself (4xx except 408 and 429) the next try is 5
  minutes later, for all workspaces.
- `events` in a record is the count of the last anchor plus the events since,
  less what was pruned; the server does not count the whole trail again. If an
  `audit export` holds fewer, events were removed without a prune.
- `MACHINARCHY_AUDIT_ANCHOR_REQUIRED=true` makes an owner's `audit prune`
  answer 409 while the newest anchor is older than twice the interval and the
  head is not yet anchored.
- Check the sink against the server with
  `machinarchy audit verify --anchors FILE` (the lines your sink holds). It
  reports edited or missing anchors, a rewritten event, and anchored events the
  server no longer has (a removed tail). Anchors older than a prune checkpoint
  are counted but cannot be re-checked.
- Not covered: a compromised controller can write false anchors; anchors are
  not signed. Run the verification from a machine that is not the server.

## Host fact refresh

`system.facts` results are stored on their host: OS, kernel, architecture,
CPUs, memory, root filesystem and, from agents with protocol v0.1.1 on Linux
outside a container, up to 16 mounted local disks and 16 network interfaces
(8 addresses each). Interface addresses and MACs are visible to everyone who
can read the host.

### Custom facts

Put static `key=value` files in `/etc/machinarchy/facts.d/*.facts` on a host
(ADR-070). They are read as data, never executed.

- The directory and each file must be owned by root and not writable by group
  or others; files must be regular files, not symbolic links. On SSH hosts the
  access account must be able to read them.
- One `key=value` per line; blank lines and `#` comments are ignored; no
  quoting or escapes. Files are read in name order and a later key wins.
- Keys: `[a-z0-9]([a-z0-9_.-]*[a-z0-9])?`, at most 50 bytes. Values: 1 to 128
  bytes of UTF-8 without control characters.
- At most 16 files, 8 KiB each, 32 facts. Anything else is left out and the
  facts are marked incomplete (`customTruncated`). SSH hosts also leave out
  lines over 400 bytes and stop after about 12 KB of fact lines.
- Do not put secrets in them: everyone who can read the host can read them, and
  run output and fact history keep them.
- A value that differs at nearly every collection uses up the fact history.

Select them with `facts.custom.<key>`. Agent hosts need an agent built with
protocol v0.1.2; older agents report none.

SSH hosts answer `system.facts` too (`machinarchy run --on TARGET --do
system.facts`), through the same [executor](execution.md#executor-upload) and provider as
agent hosts, so the facts are the same. It works while command execution is
disabled and nothing you type reaches the host, but it does write to the host:
a missing executor build is uploaded first, and the executor keeps a ledger and
a task log. The host must meet the executor's requirements.

The Control Manager can ask hosts for their facts again so they do not go
stale:

- `MACHINARCHY_FACTS_REFRESH_INTERVAL` (suggested `24h`; minimum `1h`; empty or
  `0` = off, the default). Agent hosts need the agent gateway in the Control
  Manager process.
- `MACHINARCHY_FACTS_REFRESH_SSH` (default `false`) also refreshes SSH hosts at
  that interval: the controller then logs in to each of them. It has no effect
  without the interval, and needs no agent gateway. With neither a gateway nor
  this, a warning is logged and nothing is refreshed.
- Once a minute, managed hosts bound to an unrevoked agent on an enabled agent
  Access Profile (and, with the SSH setting, hosts on an enabled SSH profile)
  whose facts are missing or collected longer ago than
  the interval, are put into one `system.facts` run per workspace of at most
  200 hosts. Further hosts follow in the next minutes.
- A host is asked at most once per interval, and not while an earlier refresh
  of it is unfinished, so offline or failing hosts are not retried sooner.
- The refreshes are ordinary runs with no creator: they appear in the run list
  and are kept like any run (output retention applies to their output). Their
  `operation.created` audit event has no actor and the source `facts-refresh`.
- Collecting facts reads the host (on SSH hosts it may first upload the
  executor), so it happens whether or not command execution is enabled, and
  includes protected environments.
- Metrics: `machinarchy_facts_refresh_operations_total`,
  `machinarchy_facts_refresh_targets_total`,
  `machinarchy_facts_refresh_failures_total`.

## Drift checks

Phase F1 of the [product vision](../product/product-vision.md): the Control
Manager observes the hosts of every [configuration assignment](../user/commands.md)
in `detect` or `enforce` mode again and again, so drift is found without anyone asking for a
plan. A check is an ordinary plan: it runs `config.observe` on the matched
hosts and changes none. It reports through the same plan, so its results are
read like those of a requested plan.

What the latest check found is classified, per assignment and per host, by
`machinarchy assignments drift NAME` / `GET /api/v1/managed/config-assignments/{id}/drift`
and `machinarchy hosts drift NAME` / `GET /api/v1/managed/hosts/{id}/drift`
(`inventory:read` and `operations:read`; statuses, item IDs and error classes
only, no file content):

| Class | Meaning |
|---|---|
| `compliant` | every observed item matches |
| `drift` | an observed item differs; wins over `error` on the same host |
| `error` | the check could not observe (refused rule, unreachable or excluded host, failed item). Transient: tried again at the next check, and says nothing about drift |
| `acknowledged` | the assignment was edited after the check, so the result describes the previous rule; the next check replaces it |
| `checking` | the check's plan is still running |
| `unknown` | no check yet, or output retention cleared its results |

A host's class is the one that needs attention first across the assignments
whose latest check matched it (`drift`, `error`, `checking`, `acknowledged`,
`compliant`). A host is reported only for assignments whose latest check
matched it, and at most 200 assignments are read per request.

- `MACHINARCHY_DRIFT_CHECK_INTERVAL` (default `15m`, the interval of decision
  D6 for about 500 hosts; minimum `1m`; `0` = off) is the time between two
  checks of one assignment. A value below the minimum stops the process at
  start.
- The Control Manager steps once a minute, one key per workspace under its
  lease, and makes at most 20 checks per step. An assignment is due when its
  last recorded check is older than the interval, so a restart or a second
  replica repeats nothing. An assignment whose previous plan is still running
  is skipped and tried at the next step; it never gets two plans at once.
- An assignment is also checked before its interval when it changed, or when a
  host it matches had an event: its agent enrolled, its agent renewed a lease
  that had run out (a reconnect), or its facts changed (including the first
  facts collected). An early check waits until 5 minutes after the previous
  check, and any number of events in that time lead to one check. So a host
  gets at most one early check per assignment every 5 minutes. It covers all
  the assignment's hosts and counts against the same 20 checks per step, after
  the checks the interval makes due. With an interval of 5 minutes or less,
  events change nothing.
- A check that cannot be planned (the rule matches no host or more than
  `maxTargets`, or the revision is gone) is recorded as `refused` with its
  reason and is tried again only after the interval, never in a loop. Other
  failures, such as a database error, are retried at the next step.
- A check reads no host at all, and is recorded as `refused` with the missing
  environments, when the roles of the assignment's last editor do not cover
  every host it matches now, for example after a production host joined the
  rule of a staging operator or the editor left
  ([ADR-112](../adr/ADR-112-environment-roles-and-existing-work.md) §4). Someone
  with the role in all of them saves the assignment again, or the rule is made
  narrower. An API token that ran out does not stop the checks.
- Every check is a row in `config_reconciliations` (outcome `observing` with
  the plan ID, or `refused`). The plan, its Operations and its audit event are
  those of a requested plan, with no creator and the audit source
  `drift-check`. A plan whose hosts need an owner's acceptance (secret
  references) observes only the accepted hosts, as a requested plan does.
- Limitation: the history row is written after the plan, not in the same
  transaction. A failure between the two leaves a plan without a row; the next
  step sees it running, skips the assignment, and checks it after it finishes.
- Cost: every check is a stored, audited plan with one Operation per distinct
  item set, so 500 hosts at 15 minutes make about 2000 host observations an
  hour. Measure before lowering the interval.
- Metrics: `machinarchy_drift_checks_total{outcome}` (`observing`, `refused`,
  `skipped`) and `machinarchy_drift_check_failures_total`.

### Enforce mode

Phase F2 (ADR-078). An assignment in `enforce` mode (`assignments create --mode
enforce`, or `update`) is checked like a `detect` one. When a check's plan is
complete, the Control Manager applies the items it found drifted, through the
same apply path as a person: the planned fingerprints (a Host that changed
since refuses with `stale_plan`), allow lists, host scope, `maxTargets`, audit
and output retention all apply. The Operations are created by the assignment's
last editor, rebuilt from storage each time; if that member left, lost
`runs:execute` or their token expired, nothing is applied.

- **Bounded.** One item on one Host is applied at most 3 times per assignment
  version. The wait before the next attempt is one check interval after the
  first, two after the second. After the third the item is not applied again
  until the assignment is edited (that starts counting again) or the item has
  been compliant for 8 intervals, so drift that keeps coming back after a
  successful apply is counted too. An item that needs a held-back item
  (`requires`) is held too. Only a check no older than one interval is
  enforced, and each check at most once.
- **Standing approval (ADR-078 §3).** Where the policy holds `config.apply`
  (`MACHINARCHY_RUN_APPROVAL_*`, counted at the assignment's `maxTargets`), or a
  matched Host is in a protected environment, an `enforce` assignment is saved
  but acts as `detect` until an owner other than the one who last changed it
  (or the [only owner](execution.md#a-workspace-with-one-owner), with a fresh code)
  runs `assignments approve NAME` (`POST
  /api/v1/managed/config-assignments/{id}/approval`, owner login session only).
  The approval is bound to the assignment's `resourceVersion`, the revision's
  document SHA-256 and `maxTargets`; any edit, another revision or a different
  `maxTargets` ends it, and so does the approver losing `runs:approve` or
  leaving. While it holds, the Operations are not held again. In protected
  environments it also names the exact Hosts the owner was shown (those that
  match at approval time): a Host that newly matches there is observed but not
  enforced until an owner approves again. `assignments show` and the API's
  `enforcement` field say whether the assignment acts (`active`,
  `awaiting_approval`, `approval_outdated`, `held`). Each approval is a
  `config_assignment.enforcement_approved` audit event
  (`enforcement_confirmed` for the only owner); the row is in
  `config_standing_approvals`.
- **Fails closed.** Without a valid approval the check is recorded as `held`
  with the reason and the assignment acts as `detect`. A revision with secret
  references is never enforced yet (it also needs its Hosts accepted, ADR-079).
  A protected environment must also be confirmed in the assignment's
  `confirmEnvironment`, as for any apply.
- **Audited.** Each apply is a `config_assignment.applied` event with the audit
  source `drift-enforce`, and its Operations are readable like those of a
  manual apply. Each handled check is a row in `config_enforcements`
  (`applying`, `nothing_to_apply`, `held`, `skipped` and the reason); counts are
  in `config_enforcement_attempts`.
- Metric: `machinarchy_drift_enforcements_total{outcome}`.
- Suspension (F3): an item that drifts again after its third apply is
  suspended once, with a reason and the time (`suspended_at`,
  `suspended_reason` in `config_enforcement_attempts`, migration `000025`). It is
  not applied again until the assignment is edited or the item stays compliant
  for the calm period. The assignment's drift API (`GET .../drift`, field
  `suspended`) and `machinarchy assignments drift` list suspended items. This
  covers both an apply that fails and drift that returns after a successful one;
  the two are not told apart.
- Maintenance windows and suppression (F3, migration `000026`, table
  `config_enforcement_pauses`): a pause keeps the controller from applying drift
  of one assignment for a bounded time. Drift is still checked and reported; no
  attempt is counted; the check is recorded as `held` with the reason, and the
  assignment shows `paused` while one holds. A **window** is set ahead
  (`startsAt`, `endsAt`, at most 7 days long, starting within a year) and covers
  the whole assignment. A **suppression** starts when it is set (`endsAt` at
  most 30 days away) and covers the assignment or one Host (`hostId`). An
  assignment holds at most 20 pauses that have not ended; ended ones are
  dropped when the next is set. A reason of 1 to 200 characters is required.
  Setting and ending one are audited (`config_assignment.enforcement_paused`,
  `config_assignment.enforcement_resumed`, with the reason and times). Anyone
  who may edit assignments (`inventory:write` and `runs:execute`) may set or end
  one: a pause only lowers what the controller does, and an editor can already
  switch an assignment to `detect`. Edits to the assignment do not end a pause.
  `GET|POST /api/v1/managed/config-assignments/{id}/pauses`, `DELETE .../pauses/{pauseId}`;
  `machinarchy assignments pause|resume`; `assignments drift` lists them.
  Times are absolute UTC instants: there is no recurrence or time zone.
- Agent-local convergence (F4, `localConvergence`; migrations `000027` to
  `000029`): the controller signs a short-lived catalog per Host, which the
  agent re-applies until it expires (at most 4 h after it was signed), also while
  offline. A pause or suspension
  sends `catalog.remove`; an offline Host runs its catalog until it expires.
  The drift API (field `local`) and `assignments drift` show per Host the
  catalog's delivery state, `notConvergingLocally`, the last local run, and
  `catalogSuspended` when the agent stopped re-applying it. The agent starts
  over with the next catalog the controller signs, so while it is connected that
  stop lasts at most half the validity. Each run is stored once, by
  `operation_id`; the newest 20 per assignment and Host are kept, with item IDs,
  statuses and error classes only. Local runs are not audited and do not count
  as enforce attempts.
- Limitations: no API or CLI shows the attempt counts; a pause covers an
  assignment or a Host, not one item; no notification when a pause ends; a
  check counts its attempts before the apply is stored, so an apply that fails
  to start (for example because the previous apply still runs) still uses one.

## Host fact history

Besides the latest facts, the controller keeps what changed, for each host:

- An entry is added when stored facts differ from the host's newest entry. The
  collection time, the available bytes of memory and disks, and list order do
  not count. Anything else does, including network interfaces and mounted
  disks that come and go.
- Each host keeps at most 100 entries; a new one drops the oldest.
- `MACHINARCHY_FACTS_HISTORY_RETENTION` (for example `2160h`; minimum `24h`;
  empty or `0` = off, the default) also prunes older entries, in a Control
  Manager sweep (hourly, idempotent, safe with several replicas). A host's
  newest entry is kept whatever its age. Metrics:
  `machinarchy_facts_history_pruned_total` and
  `machinarchy_facts_history_prune_failures_total`.
- Read it with `GET /api/v1/managed/hosts/{id}/facts/history` (newest first;
  the permission that reads the host). There is no CLI command yet.
- History is removed with the host. It starts empty on upgrade: the first facts
  stored afterwards are the first entry.

## Package inventory

Agent hosts report their installed packages through the read-only
`system.packages` capability (ADR-070), read from `dpkg` or `rpm`. SSH hosts
and agents running in a container do not offer it.

```bash
machinarchy run --on web-01 --do system.packages
```

```bash
machinarchy hosts packages web-01
```

- The controller keeps the latest inventory of each host and replaces it as a
  whole. There is no package history, and it is removed with the host. A
  failed or unusable collection leaves the stored one; an empty list is never
  stored.
- At most 5000 packages and 200 KiB, **or the agent's own output limit**,
  which is 64 KiB by default: about 750 packages. Raise
  `MACHINARCHY_AGENT_OPERATION_MAX_OUTPUT_BYTES` on the agent (to `204800`
  for the full bound) on hosts with more. An inventory that left a package out
  says so (`truncated`); even at the full bound a large server can exceed it.
- The run itself keeps only the first 64 KiB of the output, as every run does,
  so a larger one is cut and no longer valid JSON. Read the inventory with
  `hosts packages` or `GET /api/v1/managed/hosts/{id}/packages` (the
  permission that reads the host), not from the run.
- Select agent hosts by package with `facts.package.<name>` (see
  [package selectors](../user/commands.md#package-selectors)). Only the named
  packages are read. One preview over 100 hosts with 1000 packages each took
  about 1.4 ms on SQLite and 4 ms on PostgreSQL 16 for one name, 6 ms and
  14 ms for ten (2026-12-03, i7-9750H, local Docker,
  `BenchmarkPackageSelectors`).
- `MACHINARCHY_PACKAGES_REFRESH_INTERVAL` (suggested `24h`; minimum `6h`;
  empty or `0` = off, the default) makes the Control Manager collect again,
  like the fact refresh above: once a minute, one run per workspace of at most
  200 hosts with an inventory missing or older than the interval, at most one
  try per host per interval. Only hosts bound to an unrevoked agent that
  offers `system.packages` are asked, and the Control Manager process needs
  the agent gateway. The runs have no creator; their audit source is
  `packages-refresh`. Metrics:
  `machinarchy_packages_refresh_operations_total`,
  `machinarchy_packages_refresh_targets_total`,
  `machinarchy_packages_refresh_failures_total`.
- Storage grows with hosts times packages (100 hosts with 1000 packages is
  100,000 rows).
