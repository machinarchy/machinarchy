# Deploy and high availability

Which processes to run, how replicas recover, and how to run them in containers and Kubernetes.

## Processes

| Binary | Serves | Background work |
|---|---|---|
| `machinarchy-api` | `/api`, `/install` with agents on, `/healthz*`, `/openapi.json`, `/scalar`; `/metrics` on `MACHINARCHY_METRICS_LISTEN_ADDR` | none |
| `machinarchy-controlmanager` | `/healthz*` only; `/metrics` on `MACHINARCHY_METRICS_LISTEN_ADDR`, or on the same port when that is not set | Controllers (outbox), dispatchers, agent gateway |
| `machinarchy-monolith` | everything the API serves | everything the Control Manager runs |

The monolith was called `monolit` before Phase 21. For one release the old names still work: `make build` also writes `bin/machinarchy-monolit` as a symlink, `make run-monolit`, `build-monolit` and `image-monolit` print a deprecation note, and the image build accepts `MACHINARCHY_COMMAND=monolit`. The Compose service is now `monolith`.

Run several API replicas behind a load balancer against PostgreSQL. Run the
Control Manager once per database for SQLite, and one or more for PostgreSQL
(fenced leases make replicas safe). Capability Operations on agent hosts are
carried out by a process that runs the agent gateway (Control Manager role or
the monolith); the standalone API only records them.

## High availability

On PostgreSQL, run two or more API replicas behind a load balancer and two or more Control Managers. They coordinate through fenced leases in the database. A replica that crashes (rather than stopping cleanly) leaves leases that block the others until they expire, which sets the recovery times below. The values were measured with `test/ha` (AUDIT/20).

| Failure | What happens | Recovery |
|---|---|---|
| A Control Manager stops cleanly (`SIGTERM`) | It drains its queue, finishes running reconciles and releases its leases within `MACHINARCHY_SHUTDOWN_TIMEOUT` | Immediate: the others take over |
| A Control Manager crashes during a detached run | Commands keep running on the hosts | The others poll them once the leases expire, **2 minutes** at most (with the default target lease; see below); each target is launched once. A target whose launch was not yet recorded ends `Interrupted` (`dispatch_lost`) |
| A Control Manager crashes during an attached run | The SSH sessions it held are gone | Its targets end `Interrupted` (`dispatch_lost`) once their leases expire, **2 minutes** at most by default (`operations.targetLeaseSeconds`), and the Operation ends `Interrupted`; the commands may have run |
| A Control Manager crashes with capability Operations in flight | Commands and results are durable and any Control Manager delivers and stores them | No wait for commands not yet sent. One the dead replica was sending is offered again when its claim lapses, 30 s at most |
| A Control Manager crashes with host changes queued in memory | Their outbox events were already acknowledged | The next periodic resync re-reads every host. The resync lease lasts 1.25 × `controlManager.resyncSeconds`, and the others retry every quarter interval, so expect about **1.5 × the resync interval** (7.5 minutes with the default 300 s) |
| PostgreSQL restarts | Readiness fails during the outage (the "readiness failing" alert) | Back as soon as the database accepts connections (seconds); running Operations finish, if the outage is clearly shorter than the [target lease](#target-lease-and-ssh-keepalive) |
| One Control Manager loses the broker (broker delivery only) | Its readiness fails; agents keep working through the other gateways | It reconnects on its own |

The resync interval is `controlManager.resyncSeconds` (default 300). It is a restart-required setting: publish it through the runtime configuration and restart the Control Managers (see [restart-required settings](settings.md#restart-required-settings)). The 2-minute host lease is fixed.

### Target lease and SSH keepalive

`operations.targetLeaseSeconds` (default 120, 30–900) is how long a dispatched target stays with its Control Manager without a renewal; it is renewed every quarter of that. A renewal or a result that the database does not take, or does not answer, is tried again every few seconds; the Control Manager stops the command one eighth of the lease before the stored lease ends, and keeps trying to store a finished result until it ends. So a run survives a database outage that is clearly shorter than the lease (about 75 s with the default, or more just after a renewal). A target whose lease expires ends `Interrupted` (`dispatch_lost`) and is never run again. A shorter lease fails over sooner, but a database stall of that length marks healthy runs as lost and ends their sessions; a longer one tolerates a slow database and reports a crash later. It does not change how long polling of a host's detached runs waits after a crash (2 minutes).

`ssh.keepaliveSeconds` (default 30; 0 turns it off; 10–300) sends a keepalive on the SSH session of every command this often, for networks (NAT, firewalls) that drop quiet connections during long commands. If one cannot be sent, or stays unanswered for three intervals, the session is closed and the target fails like any other lost connection (`remote_execution_failed`); the command may still be running on the host. A command shorter than the interval sends none, nor do Host checks and agent connections.

A target is dispatched at most once: the Operation controller commits it as `Running` before anything is sent, and a `Running` target is never handed out again. An agent target becomes `Running` in the same transaction that stores its command, so a Control Manager crash does not strand it: it stays `Pending` for another replica, or its command is delivered. This holds for every task, SSH `system.facts` included: after a crash or a stop, submit again if the result is still needed. The one exception is a run marked with `retry`, whose own dispatcher makes the further attempts.

## Deployment profiles

| Profile | Database | Processes | Broker | Use when | Limits |
|---|---|---|---|---|---|
| Single node | SQLite on a local volume | `machinarchy-monolith`, one instance | `memory` (development) or none for SSH-only | One team, tens of hosts, a single host you can back up and restart | One writer; no failover; restart means short downtime. Never run two controllers on one file: a second one on the same machine fails at startup (it cannot lock `<database>.manager.lock`; leave that file in place). |
| Single node, agents | SQLite | Monolith or API + one Control Manager | None needed (database delivery); `nats` or `rabbitmq` with TLS optional | Same, plus `machinarchy-agent` hosts | The gateway (and a broker, if used) is a single point of failure. |
| High availability | PostgreSQL (managed, with PITR) | 2 or more API replicas behind a load balancer; 2 or more Control Managers | None needed (database delivery); `nats` or `rabbitmq` with TLS optional | Hundreds of hosts, an uptime goal | Recovery times in "High availability"; the 100-host measurements ([service objectives](maintenance.md#service-objectives) and `ChangeLogAI.md`) are control-plane only. |

Kubernetes is optional (ADR-051); the probes are in "Kubernetes probes".

### Audit anchors in production

Without an audit anchor, somebody who can write to the database can rewrite the
audit trail unseen. Every process in production warns about it at start and
starts all the same. Set `MACHINARCHY_AUDIT_ANCHOR_SINK` to `file` or `http`, on
storage that the database's administrators cannot change
([audit anchors](observability.md#audit-anchors)). Give the API replicas the same
settings as the Control Managers: the Control Manager (or monolith) writes the
anchors, but each process checks its own settings.

## Containers

```sh
make images   # api, controlmanager, monolith, cli
```

- Multi-stage BuildKit builds from digest-pinned bases; distroless, non-root
  (65532), `STOPSIGNAL SIGTERM`.
- Reproducible: `-trimpath -buildvcs=false`, version, commit and commit time
  through ldflags (`machinarchy version`, and `buildinfo` in logs).
- `HEALTHCHECK` runs `/machinarchy healthcheck`, which probes the process's
  own `/healthz/ready`. It finds the port the way the server does: the
  `--listen-addr` flag, `MACHINARCHY_LISTEN_ADDR`, the `--config` bootstrap
  file, then `:8080`. A container started with flags needs the same flags on
  the health check (`healthcheck --listen-addr :9090`, or `--config FILE`);
  with only the environment variable nothing changes.
- `/data` is created `0700` and owned by the runtime user; the SQLite store
  refuses looser permissions. Mount a volume there for SQLite.
- The agent protocol is a tagged module version in `go.mod` (ADR-068), so the
  build needs no sibling checkout, only network access to the Go module proxy.
- `/licenses` holds `LICENSE`, `NOTICE` and `THIRD_PARTY_NOTICES.txt`: the
  licenses of Go, the Go modules, the web packages and fonts, and the files of
  others in this repository. Not in it: the packages inside the bundle of the API
  reference (Scalar; its own license is there), and the base image, which
  keeps its licenses in `/usr/share/doc`. A release has the same three files
  for the CLI. `docker cp CONTAINER:/licenses .` copies them out.

`docker compose up` (`docker-compose.yml`) sets `stop_grace_period: 30s`.

## Kubernetes probes

```yaml
livenessProbe:
  httpGet: {path: /healthz/live, port: 8080}
readinessProbe:
  httpGet: {path: /healthz/ready, port: 8080}
terminationGracePeriodSeconds: 30   # > MACHINARCHY_SHUTDOWN_TIMEOUT
```

Liveness only reports whether the process is stopping. Readiness checks the
database and, where they run, the Control Manager's startup recovery and the
agent gateway's command delivery (the database poll, or the broker
connection): an outage makes the pod unready without restarting it.

## Company login in front of owner sign-in

An owner can add a second factor, and `MACHINARCHY_OWNER_SECOND_FACTOR=required` asks every owner for one: see [login sessions](settings.md#login-sessions). An owner without one has only a password between the internet and every host. On a server that the whole internet reaches, also put your company's own login in front of the web page and the sign-in route. A reverse proxy that does single sign-on, such as oauth2-proxy, can do this:

- Require the company login for the web UI and for `POST /api/v1/auth/login` and `POST /api/v1/auth/signup`. Someone who is not signed in to the company login then cannot reach the password form at all.
- Leave the rest of `/api/v1` reachable from the places that need it, because the CLI, API tokens and automation send a bearer token and cannot complete a browser login. Those requests are still checked by machinarchy, and a token is never an owner (see the [threat model](threat-model.md#workspace-authorization-and-api-tokens)). If the CLI must sign in by password from a laptop, allow that route from your VPN or office network instead of through the browser login.
- Agents reach the agent gateway directly; do not put the company login in front of it.
- Terminate TLS at the proxy, set `MACHINARCHY_TRUSTED_PROXIES` to the proxy's address so login throttling sees the client's address, and allow only the proxy to reach machinarchy on the network.

This does not replace a second factor: without one, a stolen password still works for anyone who passes the company login. This guide names no specific proxy product as tested; the proxy setup has not been tried against machinarchy here.

## Security headers

Every response carries `X-Content-Type-Options: nosniff`,
`X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, same-origin
`Cross-Origin-Opener-Policy` and `-Resource-Policy`, and a deny-all
`Content-Security-Policy`. In production, responses also carry
`Strict-Transport-Security` (one year, subdomains): terminate TLS in front of
machinarchy and do not serve it on plain HTTP. Responses under `/api` add
`Cache-Control: no-store`.

The API reference page (`/scalar`) has its own policy. It allows only scripts
from this origin and no inline scripts. The Scalar bundle is vendored in the
binary (`internal/transport/http/scalar`, served at
`/scalar/api-reference-1.75.0.js` with a one-year immutable cache and gzip when
the client accepts it), so the page contacts no third-party host: Scalar's web
fonts and telemetry are turned off.
