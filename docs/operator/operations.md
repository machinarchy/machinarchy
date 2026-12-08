# Operations guide

How to configure, deploy, observe and stop Machinarchy. For failure diagnosis
see the [runbook](runbook.md).

## Processes

| Binary | Serves | Background work |
|---|---|---|
| `machinarchy-api` | `/api`, `/healthz*`, `/metrics`, `/openapi.json`, `/scalar` | none |
| `machinarchy-controlmanager` | `/healthz*`, `/metrics` only | Controllers (outbox), dispatchers, agent gateway |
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
| PostgreSQL restarts | Readiness fails during the outage (the "readiness failing" alert) | Back as soon as the database accepts connections (seconds); running Operations finish |
| One Control Manager loses the broker (broker delivery only) | Its readiness fails; agents keep working through the other gateways | It reconnects on its own |

The resync interval is `controlManager.resyncSeconds` (default 300). It is a restart-required setting: publish it through the runtime configuration and restart the Control Managers (see "Restart-required settings" below). The 2-minute host lease is fixed.

### Target lease and SSH keepalive

`operations.targetLeaseSeconds` (default 120, 30–900) is how long a dispatched target stays with its Control Manager without a renewal; it is renewed every quarter of that. A target whose lease expires ends `Interrupted` (`dispatch_lost`) and is never run again. A shorter lease fails over sooner, but a database stall of that length marks healthy runs as lost and ends their sessions; a longer one tolerates a slow database and reports a crash later. It does not change how long polling of a host's detached runs waits after a crash (2 minutes).

`ssh.keepaliveSeconds` (default 0, off; 10–300) sends a keepalive on the SSH session of an attached run this often, for networks (NAT, firewalls) that drop quiet connections during long commands. If one cannot be sent, or stays unanswered for three intervals, the session is closed and the target fails like any other lost connection (`remote_execution_failed`); the command may still be running on the host. Host checks, detached launches and polls, facts collection and agent connections send none.

A target is dispatched at most once: the Operation controller commits it as `Running` before anything is sent, and a `Running` target is never handed out again. An agent target becomes `Running` in the same transaction that stores its command, so a Control Manager crash does not strand it: it stays `Pending` for another replica, or its command is delivered. This holds for every task, SSH `system.facts` included: after a crash or a stop, submit again if the result is still needed. The one exception is a run marked with `retry`, whose own dispatcher makes the further attempts.

## Configuration

Configuration comes from environment variables, a JSON file (`--config FILE`)
and non-secret flags; precedence is flags, environment, file, defaults.
Everything is validated at startup and the process exits with a message
naming the setting. `.env.example` lists every setting.

Secrets are accepted only from the environment or from files with permissions
`0600` or stricter, never from flags or the JSON file:
`MACHINARCHY_OPERATOR_TOKEN`, `MACHINARCHY_ENCRYPTION_SECRET[_FILE]`, the
keyring file, and the agent gateway key and enrollment token.

| Setting | Notes |
|---|---|
| `MACHINARCHY_AUDIT_ANCHOR_SINK` (`off`, `file`, `http`), `_FILE`, `_URL`, `_TOKEN_FILE` / `_TOKEN`, `_INTERVAL`, `_REQUIRED` | Audit anchors ([ADR-063](../adr/ADR-063-audit-anchor-sink.md)); see "Audit anchors" below. Off by default. |
| `MACHINARCHY_SMTP_HOST`, `_PORT`, `_TLS`, `_USERNAME`, `_PASSWORD_FILE`, `_FROM`, `MACHINARCHY_PUBLIC_URL` | Mail for `members invite` ([ADR-060](../adr/ADR-060-member-onboarding.md)); off unless `_HOST` is set, then `_FROM` and `MACHINARCHY_PUBLIC_URL` (the address invitees are told to use) are required. `_TLS` is `starttls` (default, port 587; the server must offer it), `tls` (implicit, 465) or `none` (loopback hosts only). The password comes from a `0600` file (`_PASSWORD_FILE`) or `MACHINARCHY_SMTP_PASSWORD`. Without mail, `members invite` answers 501; accepting, listing and revoking still work. |
| `MACHINARCHY_ENVIRONMENT` | `production` (default) enforces secure cookies, explicit `MACHINARCHY_CORS_ALLOWED_ORIGINS`, PostgreSQL `sslmode=verify-full` and TLS to a configured broker. |
| `MACHINARCHY_KMS_PROVIDER` | Root of trust for the Secret Store: `local` (default, built in: root keys from `MACHINARCHY_ENCRYPTION_SECRET[_FILE]` and the keyring file). External KMS providers are optional adapters added later. New key IDs are written as `local:<MACHINARCHY_ENCRYPTION_KEY_ID>`; IDs stored without the prefix keep working. |
| `MACHINARCHY_METRICS_LISTEN_ADDR` | Serve `/metrics` only on this address (for example `:9090`), not on the API port. Recommended in production; scrape this port from inside the cluster only. |
| `MACHINARCHY_API_DOCS_ENABLED` | Serve `/openapi.json` and the `/scalar` reference. Default `true` in development, `false` in production. |
| `MACHINARCHY_CORS_ALLOWED_ORIGINS` | Comma-separated exact browser origins (`https://console.example.com`). Required in production; in development the console dev server (`http://localhost:5173`, `http://127.0.0.1:5173`). The earlier name `CORS_ALLOWED_ORIGINS` still works. |
| `MACHINARCHY_TRUSTED_PROXIES` | Reverse proxies whose `X-Forwarded-For` is believed: IPs or CIDRs. Empty (default): the TCP peer is the client. See [behind a reverse proxy](#behind-a-reverse-proxy). |
| `MACHINARCHY_RATE_LIMIT_RPS`, `_BURST` | Requests per second and burst per client network on `/api`, defaults `20` and `30`. See [rate limits](#rate-limits). |
| `MACHINARCHY_HTTP_MAX_BODY_BYTES` | Largest request body, default `1048576` (1 MiB). |
| `MACHINARCHY_HTTP_REQUEST_TIMEOUT` | Deadline of one `/api` request, default `25s` (1s–5m). The listener's write timeout is 5s longer. |
| `MACHINARCHY_SESSION_TTL` | Login session lifetime, default `24h` (5m–168h). See [sessions](#login-sessions). |
| `MACHINARCHY_LOGIN_FREE_FAILURES`, `_MAX_BACKOFF`, `_IP_MAX_FAILURES`, `_FAILURE_WINDOW` | Failed-login throttling, defaults `5`, `15m`, `20`, `15m`. See [sessions](#login-sessions). |
| `MACHINARCHY_SESSION_PREVIOUS_KEYS` | Secret. Earlier `MACHINARCHY_OPERATOR_TOKEN` values (comma-separated) still accepted to verify existing sessions during a key rotation. |
| `MACHINARCHY_SHUTDOWN_TIMEOUT` | One budget (default 25s) for HTTP drain, worker drain and closing the database. Keep it below the orchestrator grace period. |
| `MACHINARCHY_EXECUTION_ENABLED` / `_ALLOWED_PROGRAMS` | Operations stay disabled until both are set. The list holds [argument templates](#execution-policy), comma-separated. It seeds the runtime configuration of a new database only; afterwards the policy is changed in the runtime configuration. It is re-checked when each Operation runs. |
| `MACHINARCHY_HOST_PROBE_SLOTS` | Host checks one Control Manager runs at once, default `16` (1–128). See [dispatcher classes](#dispatcher-classes). |
| `MACHINARCHY_EXECUTOR_DIR` | Absolute directory of the pinned executor builds; set by the server image. Empty: command runs and facts on SSH hosts fail with `executor_unavailable`. See [executor upload](#executor-upload). |
| `MACHINARCHY_SSH_*` | Egress policy: private ranges, loopback and all ports are denied unless allowed. |
| `MACHINARCHY_SSH_HOST_KEY_POLICY` | Host-key trust for profiles without their own policy: `tofu` (development default), `approve` (production default) or `pinned`. See [SSH host keys](#ssh-host-keys). |
| `MACHINARCHY_AGENT_GATEWAY_*` | See [agent gateway](#agent-gateway). Off unless `MACHINARCHY_AGENT_GATEWAY_ENABLED=true`. |

### Execution policy

The execution policy allows commands, not just programs (D-11). Each entry is a template: the program, then one pattern per argument.

| Entry | Allows |
|---|---|
| `uptime` | `uptime` with no arguments |
| `systemctl is-active {unit}` | exactly `systemctl is-active` and one unit name |
| `df -h {path}` | `df -h` and one absolute path without `..` |
| `journalctl -u {unit} -n {int}` | those words, a unit name and a number |
| `backup.sh *` | `backup.sh` with any arguments |
| `*` | any program with any arguments |

- A literal must equal the argument.
- Placeholders are `{unit}` (letters, digits, `@ _ . : -`), `{word}` (letters, digits, `_ . -`), `{int}` (digits), `{path}` (absolute, no `..`) and `{any}` (any one argument).
- No placeholder matches an argument that starts with `-`, so an option cannot be slipped in where a value is expected.
- A final `*` allows any further arguments: an explicit choice for scripts you trust.
- A program can have several entries; a command must match one of them.
- A literal can't contain spaces, and an entry for one path (`/usr/bin/df`) doesn't cover another (`df`).

A refused command gets HTTP 403 with code `execution_not_allowed`. The message names the program and its allowed entries, never the arguments.

To change the policy on a running deployment, an owner publishes a new runtime configuration revision. Restarting with a different `MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS` does nothing once the database has a configuration:

```sh
curl -s https://machinarchy.example/api/v1/runtime-config -H "Authorization: Bearer $OWNER_SESSION" |
  jq '{expectedRevision: .revision, changeNote: "allow systemctl is-active",
       config: (.config | .operations.allowedPrograms += ["systemctl is-active {unit}"])}' |
  curl -s -X PUT https://machinarchy.example/api/v1/runtime-config -H "Authorization: Bearer $OWNER_SESSION" \
    -H 'Content-Type: application/json' --data-binary @- | jq '{revision, allowed: .config.operations.allowedPrograms}'
```

**Upgrading from a version before Phase 18:** a bare program name used to allow any arguments. It now allows none. If your commands pass arguments, add templates for them, or `PROGRAM *` to keep the old behaviour for that program. Do this before upgrading, or with the command above afterwards.

### Behind a reverse proxy

Behind a load balancer or ingress every connection comes from the proxy, so
without help all clients share one address: one client's failed logins or
burst would block everyone. List the proxies in `MACHINARCHY_TRUSTED_PROXIES`
(for example the ingress pods' CIDR `10.42.0.0/16`). Then:

- `X-Forwarded-For` is read only on connections from a listed proxy;
- it is read from the right, skipping listed proxies, and the first address
  that is not one is the client, so a client cannot choose its address by
  sending the header itself;
- loopback and private ranges are not trusted unless listed.

List only the proxies' own addresses: a range that includes clients lets those
clients pick their address. Configure the proxy to append to, not pass
through, `X-Forwarded-For`. The client address is used for rate limits,
login throttling and the session list.

### Rate limits

Each client network has a token bucket on `/api`: `MACHINARCHY_RATE_LIMIT_BURST`
requests at once, refilled at `MACHINARCHY_RATE_LIMIT_RPS` per second. IPv6
clients count per /64. A request without a token gets 429 with `Retry-After`
(seconds until the next token); there is no escalating ban, so a client that
slows down is served at once.

These counters are in memory, **per replica**: with N replicas a client can
make up to N times as many requests. Failed-login throttling is different: it
is kept in the database and shared (see [sessions](#login-sessions)).

### Login sessions

Every login creates a session on the server. The session token (cookie or
bearer) carries the session's ID and is accepted only while that session is
active, so ending a session takes effect at once:

| Action | API | Effect |
|---|---|---|
| Log out | `POST /api/auth/logout` | Ends the session of the token sent and clears the cookie |
| List my sessions | `GET /api/v1/sessions` | Active sessions with time, client IP and user agent; `current` marks this one |
| End one session | `DELETE /api/v1/sessions/{id}` | E.g. a lost laptop |
| Log out everywhere | `DELETE /api/v1/sessions` | Ends every session of the caller, this one included |
| Change my password | `POST /api/v1/me/password` | Needs the current password; ends every session of the caller |

These need a login session: API tokens are refused, and they are not
affected by logout or a password change (revoke them with
`DELETE /api/v1/tokens/{id}`). A user keeps at most 50 active sessions; a new
login past that ends the oldest. Logout, session ends and password changes
are audited (`auth.session_revoked`, `auth.sessions_revoked`,
`user.password_changed`).

**Failed logins are throttled**, never locked, so an attacker cannot lock an
owner out:

- **Per account:** after `MACHINARCHY_LOGIN_FREE_FAILURES` (5) failures within
  `_FAILURE_WINDOW` (15 min), each attempt must wait 1 s, doubling up to
  `_MAX_BACKOFF` (15 min). The correct password waits too.
- **Per client network:** `_IP_MAX_FAILURES` (20) failures across all accounts
  block that network until the window ends. IPv6 clients count per /64.
- **Unknown accounts** count exactly like real ones, and cost the same bcrypt
  time, so neither the timing nor the throttle reveals which usernames exist.
- A wrong current password on `POST /api/v1/me/password` counts as a failed
  login.

The client receives 429 with `Retry-After`. Counts are kept in the database,
so every replica enforces the same limits. An account entering backoff is
audited once per window (`auth.login_throttled`, outcome `denied`). The first
failed login of an existing account per window is audited as
`auth.login_failed` (outcome `denied`; details `network`, `reason`; never the
password or submitted name), so a guessing loop adds one event per account per
window. Unknown accounts have no workspace chain: the first failure per name
per window is a `Warn` log line with the client network only. A successful
login clears the account's count.

**Rejected tokens.** A token refused with 401 is counted in
`machinarchy_auth_token_rejected_total{reason}`; the response does not say why.
If the token belongs to a workspace, it is audited as `auth.token_rejected`
(outcome `denied`; no actor; target is the API token, or the user for a
session; details `reason`, `network`, `session` or `user`, `suppressed`; never
the token): a validly signed session that is no longer active
(`session_ended`), or a stored API token (`api_token_revoked`,
`api_token_expired`, `api_token_refused`). At most one event per API token, or
per user for sessions, and reason per 15 minutes. Other rejections (`invalid`, which includes a session
token past its signed expiry or signed with a dropped key,
`api_token_unknown`, `api_token_cookie`) have no audit chain: one `Warn` log
line per reason and client network per 15 minutes. Both tables are per process
and bounded to 4096 entries; once the log table is full, new networks are only
counted. Requests with no token at all are not recorded. A removed member's API
tokens are deleted, so they report `api_token_unknown`.

**Denied requests.** A signed-in user or API token refused by a permission,
owner-only, or human-session rule is audited as `authz.denied` (outcome
`denied`; target is the permission name, `owner_only`, or
`human_session_required`; details `method`, `route`, `role`, `via`). The first
denial per actor, rule, and route is recorded, then at most one more per 15
minutes carrying `suppressed`, so a refusal loop cannot grow the chain. The
table is per process: with several API replicas each records its own first
denial. The counter `machinarchy_authz_denied_total{target}` counts every
denial. Service-level refusals are not audited; for 401s see "Rejected
tokens" above.

**Rotating the signing key.** Sessions are signed with
`MACHINARCHY_OPERATOR_TOKEN`, and each token names its key (`kid`).

1. Set a new `MACHINARCHY_OPERATOR_TOKEN`.
2. Set `MACHINARCHY_SESSION_PREVIOUS_KEYS` to the old value, and restart.
   Existing sessions keep working, and new ones use the new key.
3. After `MACHINARCHY_SESSION_TTL` has passed, remove the old value and
   restart.

To end every session at once instead, rotate without listing the old key.

**Upgrading to this release ends existing sessions once:** tokens issued before
it carry no session ID. Log in again.

### Agent gateway

The gateway is on when `MACHINARCHY_AGENT_GATEWAY_ENABLED=true`. By default it
delivers commands from the database and needs no other server; see
[command delivery](#command-delivery). The pre-broker names
`MACHINARCHY_AGENT_GATEWAY_NATS_*` are rejected at startup with the new name. Its
signing key is generated at the first start and kept in the Secret Store;
see [rotating the controller signing key](#rotating-the-controller-signing-key).

| Variable | Purpose |
|---|---|
| `MACHINARCHY_AGENT_GATEWAY_ENABLED` | `true` turns the gateway on. Default `false`. |
| `MACHINARCHY_BROKER_ENGINE` | Empty (default): deliver from the database. `nats` or `rabbitmq`: deliver through that broker. Refused while the gateway is off; every replica must use the same value. |
| `MACHINARCHY_BROKER_NATS_URL` | `tls://host:4222` (production) or `nats://` (development). No credentials in the URL. |
| `MACHINARCHY_BROKER_RABBITMQ_URL`, `_RABBITMQ_CA_FILE` | `amqps://host:5671` (production) or `amqp://`; no credentials in the URL. Optional CA bundle. |
| `MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE` | Optional. The controller signing key lives in the Secret Store. This file (a base64 32-byte Ed25519 seed) is imported once, at the first start after upgrading, so enrolled agents keep working; without it a key is generated. Remove the setting afterwards. The public key agents pin is at `GET /api/v1/agents/controller-key`. |
| `MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE` | **Development only** (refused in production): a shared token any host can enrol with. Normally hosts use per-host tokens; see [enrolling a host](#enrolling-a-host). |
| `MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE`, `_NATS_CA_FILE`, `_NATS_CERT_FILE`, `_NATS_KEY_FILE` | The controller's NATS authentication and TLS. Production needs the credentials file or a client certificate. |
| `MACHINARCHY_AGENT_GATEWAY_LEASE_TTL` / `_HEARTBEAT` | Default 60s / 15s; the heartbeat must be at least 5s and at most half the TTL. |
| `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR` | Listen address (`host:port`) of the agent-facing gRPC service (ADR-059). Off when empty. The service speaks HTTP/2; behind a proxy it must pass gRPC through. |
| `MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE` / `_KEY_FILE` | TLS certificate and key for that listener, set together. **Required in production**; without them the listener is plaintext (development only, logged as a warning). |
| `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` | `optional` (default) or `required` (needs the TLS files above). See [agent client certificates](#agent-client-certificates). |

#### Agent gRPC service

Agents reach the controller through one gRPC service (`machinarchy.agent.v1.AgentGateway`) and never see the database or a broker. `Register` (single-use, hostname-bound enrolment token) and `Renew` return signed leases; `Commands` is a stream the agent opens with a signed request that names its current lease, then receives signed commands and acknowledges each one; `SendResult` carries signed results and needs a live lease. A revoked agent's stream is closed, an expired lease is refused, an agent only ever receives its own commands, and calls are rate limited per client address and per agent (messages are capped at 512 KiB, open streams at 10000). Commands queued while an agent is away are delivered when it reconnects. Released agents use only this service; they refuse to start with the old `MACHINARCHY_AGENT_NATS_*` settings.

#### Agent client certificates

An agent can authenticate the TLS connection with a self-signed certificate for
its identity key (ADR-069). There is no CA, and the certificate's names and
dates are ignored: its key must be the key of the agent that signed the call. A
certificate with any other key is always refused.

With `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=optional` a call without a
certificate is accepted, so mutual TLS is **not enforced**. With `required` it
is refused. **Released agents do not present a certificate yet**: `required`
locks them out. Once an agent release does:

1. Upgrade the controller, then every agent.
2. Check `GET /api/v1/agents`: every agent that is not revoked must show
   `"clientCertificate": true` (the state of its last registration or lease
   renewal). `machinarchy_agent_gateway_client_certificates_total` counts calls
   by method and outcome (`presented`, `missing`, `mismatch`).
3. Set `required`. To roll back, set `optional`.

A proxy in front of the listener must pass TLS through: one that terminates TLS
hides the certificate and only works with `optional`. The setting covers the
gRPC listener only, which is the only way an agent reaches the controller.

#### Rotating the controller signing key

The gateway signs everything it sends to agents with the **active** key,
whose private half is a Secret Store secret (protected by
`MACHINARCHY_KMS_PROVIDER`). Agents pin its public key and can pin two
during a rotation, so a key changes without stopping anything. Owner
actions, each audited (`agent.signing_key_*`):

| Step | Action | Effect |
|---|---|---|
| 1 | `POST /api/v1/agents/signing-keys/next` | Generates the next key; `GET /api/v1/agents/controller-key` returns `publicKeys` with both |
| 2 | On every agent: `MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=<publicKeys, comma-separated>`, restart the agent | Agents accept either key; identity and lease survive the restart |
| 3 | `POST /api/v1/agents/signing-keys/next/activate` | The next key signs; the old one retires. Other controller replicas follow within 5 s. No restart. |
| 4 | Later, on every agent: pin only the new key | — |

`DELETE /api/v1/agents/signing-keys/next` discards a staged key;
`GET /api/v1/agents/signing-keys` lists all keys (never key material). An
agent that skipped step 2 logs `discarding unauthenticated or malformed
command` after step 3: pin both keys on it and restart it.

`test/e2e/rotation_test.go` runs these steps with real binaries: import of
the old key file, stage, pin, activate without a restart, and a restart
without the file. Commands keep succeeding and the same agent process stays
up.

#### Command delivery

Every command and result acknowledgement is a database row; the rows are the
source of truth with every engine ([ADR-082](../adr/ADR-082-agent-delivery-port.md)).
Commands of one agent are delivered in order, one at a time. The agent has 30 s
to acknowledge. A command sent 5 times without an acknowledgement is given up
(`undeliverable`) so it no longer holds back the agent's queue. A request that
was never sent fails its target; one that was sent may be running, so its
target waits for the result and ends `Lost` without one.

**Database (default).** The replica that holds an agent's stream claims the
oldest queued row, signs it with the current key and sends it. On PostgreSQL a
`NOTIFY` (carrying the agent ID only) wakes that replica; each replica also
polls every 2 s with one query for all its agents. The listener needs a
session-level connection: behind PgBouncer in transaction pooling mode, or any
proxy that drops `LISTEN`, delivery still works but waits for the poll.

**Broker (optional).** A relay publishes row IDs, never command contents, to
NATS JetStream or RabbitMQ, and the replica holding the stream takes them from
there. Only controller processes connect to the broker: do not expose it to
agent hosts. Results never go through it.

**Changing the engine** needs every replica stopped: a replica refuses to start
while another one seen in the last minute uses a different engine
(`another control manager uses a different agent delivery engine`). Commands
already queued in a broker are not moved; their targets end as above.

**Upgrading from an earlier build.** Add
`MACHINARCHY_AGENT_GATEWAY_ENABLED=true`. Remove
`MACHINARCHY_BROKER_NATS_ACCOUNT`,
`MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE` and
`MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL` (startup refuses them). The `memory`
engine is gone. Unset `MACHINARCHY_BROKER_ENGINE` to drop the broker. The
database must be recreated ([upgrades and schema](#upgrades-and-schema)), and
RabbitMQ queues from before are not reused.

#### NATS in operator mode

When delivery goes through NATS, run it in operator (JWT) mode with TLS and give
the controller its own credential. Generate a setup once:

```sh
go run ./deployments/nats/generate -out ./nats-auth
docker run -d --name nats -p 4222:4222 -v "$PWD/nats-auth:/etc/nats:ro" \
  nats:2.15.3-alpine -c /etc/nats/nats-server.conf
```

It writes, all `0600`:

| File | Use |
|---|---|
| `nats-server.conf` | Operator, system account and the `MACHINARCHY` account (JetStream on), preloaded in a memory resolver. Enable the `tls` block for production. |
| `controller.creds` | The controller (`MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE`). The only credential: agents get none. |
| `machinarchy.env` | The settings above, ready to copy. |
| `keys/*.nk` | Keep offline; needed only to change accounts or issue another controller credential. |

If you create the user with `nsc` instead, it needs to publish
`machinarchy-agent.v1.>` and `$JS.API.>` and to subscribe to
`_INBOX_CONTROLLER.>` (`ControllerPermissions` in `internal/broker/nats`), plus
allow responses (1 message): acknowledgements go to the reply subject of a
fetched command, and without it no agent receives more than its first one.
The gateway provisions the `MACHINARCHY_AGENT_COMMANDS` JetStream stream (file
storage, 24h max age, 15 min duplicate window) and one durable consumer per
agent; JetStream must be enabled on the server.

#### Enrolling a host

A host reached through its agent is a managed host on an Access Profile with
the `agent` connector. Such a profile takes no username, credential, host-key
or execution settings, and its hosts need no endpoint:

```sh
curl -s -X POST https://machinarchy.example/api/v1/managed/access-profiles \
  -H "Authorization: Bearer $OWNER_SESSION" -H 'Content-Type: application/json' \
  -d '{"name":"agents","spec":{"connectorKind":"agent","enabled":true}}' | jq -r .id
machinarchy hosts add web-01 --agent --tag tier=web
```

An owner then issues one token per host. It is single-use, expires after 1
hour by default (at most 24 hours), can be bound to the host's name, and with
`hostId` binds the agent that enrols with it to that managed host:

```sh
curl -s -X POST https://machinarchy.example/api/v1/agents/enrollment-tokens \
  -H "Authorization: Bearer $OWNER_SESSION" -H 'Content-Type: application/json' \
  -d '{"hostname":"web-01.example","hostId":"<host id>","ttlSeconds":3600}' | jq -r .token
```

Enrolling with a host-bound token replaces any earlier binding of that host
(a replaced machine takes over its host) and is audited as
`agent.host_bound`. A revoked agent no longer serves its host. A token for a
host that does not exist is refused.

The secret (`mae_...`) is shown only in that response; only its SHA-256 is
stored. Put it on the host as `MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE`
(`0600`). The agent uses it once; retries of the same registration need no
new token. `GET /api/v1/agents/enrollment-tokens` lists tokens with their
state (never the secret), and `DELETE /api/v1/agents/enrollment-tokens/{id}`
revokes an unused one. Issuing and revoking are audited, and an agent's
`agent.registered` event names the token it used.

**Installing the agent.** Supported hosts are Linux with systemd on amd64 or arm64; no
distribution is tested or certified. `machinarchy hosts add NAME --agent` and `hosts enroll NAME`
print the install blob (server URL, controller public key, one-time token) and one command to run
on the machine:

```sh
curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 --remote-name https://github.com/machinarchy/machinarchy-agent/releases/latest/download/install.sh && sudo bash install.sh --blob-stdin --start
```

The blob's agent address is the CLI's server URL unless `--agent-url https://HOST[:PORT]` is
given. Give it when agents reach `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR` at another address, that
is, unless a proxy serves the API and the gRPC service on the same URL.

Paste the blob and press Ctrl-D, or save it to a file and use `--blob-file FILE`. After the agent
registers, delete `/etc/machinarchy-agent/enrollment.token` and any blob file.

The command needs an agent release that publishes `install.sh`; **no release does yet** (v0.1.0
does not). It runs the script as root trusting HTTPS and the agent repository; the agent
repository's `docs/deployment/systemd.md` shows how to verify the script first.

The controller does not serve agent downloads. For a release without `install.sh`, download
`machinarchy-agent_<tag>_linux_{amd64,arm64}.tar.gz` and the `checksums.txt` of the **same tag**
from <https://github.com/machinarchy/machinarchy-agent/releases>, then verify before installing:

```sh
grep -F "  machinarchy-agent_<tag>_linux_amd64.tar.gz" checksums.txt | sha256sum --check -
gh attestation verify machinarchy-agent_<tag>_linux_amd64.tar.gz --repo machinarchy/machinarchy-agent
```

Then follow `INSTALL.md` in the archive, adding the decoded blob (`base64 -d`) to the agent's
environment file. Controllers up to v0.2.0 also put `MACHINARCHY_AGENT_NAME` in the blob: remove
that line, or the agent refuses to start. Use an agent release whose protocol the controller
supports; a version mismatch shows up when the agent registers.

#### Capability Operations

Agent work is an Operation like an SSH run ([ADR-057](../adr/ADR-057-capability-operations.md)):
`POST /api/v1/managed/operations` with the capability as the task name
([ADR-081](../adr/ADR-081-operations-carry-tasks.md)), or

```sh
machinarchy run --on tier=web --do service.status service=nginx.service
```

It needs the same permission as a run, every target must be on an `agent`
profile (and a run's targets on an `ssh` profile; `system.facts` and
[`executor.probe`](#privileged-tasks) run on both), and the capability input
is hidden from readers like a run's argv. Each target gets one durable
command, delivered as described in [command delivery](#command-delivery). Results are stored before
the agent's result is acknowledged, so a controller restart in the middle of
an Operation loses nothing. Cancelling sends `operation.cancel` to running
targets, whose final state then comes from the agent.

| Agent result | Target |
|---|---|
| `succeeded` | `Succeeded`, with the agent's output |
| `failed`, `rejected` | `Failed`; the error class is the agent's code |
| `timed_out` / `cancelled` | `TimedOut` / `Cancelled` |
| `unknown` | `Interrupted` (`outcome_unknown`): the agent cannot tell whether it ran; never retried |
| no result by lifetime + timeout + 2 min | `Lost` (`no_result`) |
| any result after the host was rebound or the agent revoked | `Interrupted` (`stale_assignment`): no output or facts are stored |

All targets of a capability Operation are dispatched at once, since each agent runs on its own host. The number of targets per Operation bounds the load.

Targets that cannot be dispatched fail with these error classes:
- `agent_not_bound`: no agent is enrolled for the host.
- `not_an_agent_host`: the host's profile is not an agent profile.
- `access_profile_unavailable`: the profile is missing or disabled.
- `host_snapshot_stale`: the host changed after submission.
- `agent_gateway_unavailable`: this process does not run the gateway.
- `agent_command_undelivered`: the command was never sent to the agent before it expired.
- `assignment_superseded`: the host was rebound or the agent revoked before the command was delivered.

A command is tied to the host binding it was issued under (ADR-069). Enrolling
again for the host, even with the same agent key, starts a new binding, so the
outcome of outstanding work is reported as unknown. A command that was already
published can still **run** on a replaced machine until it expires; only its
result is refused. Revoke a replaced agent.

An agent host's `Ready` condition reports `AgentConnected`,
`AgentDisconnected`, `AgentNotEnrolled` or `AgentGatewayDisabled`.
Machinarchy never contacts such a host over SSH. Enrolling or revoking its
agent queues the host for reconciliation, so `Ready` follows within seconds.
An agent losing its lease is noticed at the next host resync (5 minutes by
default). Dispatch does not wait for `Ready`.

### Restart-required settings

Most runtime settings apply to every running process at once (SSH policy, allowed programs, log level, signup). These are read once at process start, so a change applies only after each process restarts:

| Setting | Meaning |
|---|---|
| `controlManager.workers`, `controlManager.resyncSeconds` | Control Manager workers; full resync interval |
| `workQueue.capacity`, `retryBaseSeconds`, `retryMaxSeconds`, `ratePerSecond` | Reconcile queue and its retry and rate limits |
| `reconciliation.timeoutSeconds` | Reconcile and Host check budget |
| `reconciliation.managedHostResyncSeconds` | How soon a Host that is not `Ready` is checked again |
| `reconciliation.sshHostCheckSeconds` | How often a `Ready` SSH Host is checked again (default 604800, one week; 300–2592000) |
| `ssh.connectTimeoutSeconds`, `ssh.maxConcurrent` | SSH dial timeout; concurrent SSH sessions |
| `ssh.keepaliveSeconds` | Keepalive on attached run sessions (default 0, off; 10–300) |
| `operations.targetLeaseSeconds` | How long a dispatched target stays with its Control Manager without a renewal (default 120; 30–900) |
| `operations.workers`, `operations.timeoutSeconds` | Operation workers and timeout |

Publishing a revision that changes one of them succeeds: the revision is stored, the response lists the settings in `restartRequired`, and any hot-reloadable change in it applies at once. Restart the processes one at a time (a rolling restart keeps the service up). Until then `GET /api/v1/runtime-config/status` shows `restartPending: true` for every process that started with other values (`startedRevision` is the revision it read at startup), and the flag clears when the process has restarted or the settings are rolled back.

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
  redirects are not followed. Delivery is at least once: dedupe on `anchorHash`.
- A workspace is anchored when its head changed, at most once per
  `MACHINARCHY_AUDIT_ANCHOR_INTERVAL` (default `5m`, minimum `10s`), and at once
  after a prune. Audited work is never blocked by the sink; failures are retried
  with backoff and show in the metrics below.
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

## Run approval

By default every run starts as soon as an operator or owner confirms it. You can
make some runs wait for a second person (ADR-066). Both rules are off unless set:

- `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS` (`0` = off, otherwise 1-200): a run on
  more hosts than this waits. For agent capabilities, this rule skips the
  read-only ones (`runtime.info`, `system.facts`, `service.status`,
  `system.packages`) and covers
  every other name, such as `service.control`.
- `MACHINARCHY_RUN_APPROVAL_PROGRAMS`: comma-separated program names or paths;
  a run whose first argument is one of them (or has that base name) waits.
  No spaces or wildcards. A capability run waits when its exact name is listed
  (for example `service.control`), read-only or not. Listing `exec.run` holds
  every program run.
- `MACHINARCHY_RUN_APPROVAL_TTL` (default `1h`, `1m` to `168h`): a run nobody
  decided in this time is cancelled (state `Cancelled`, approval decision
  `expired`) by the Control Manager, checked every 30 seconds.

A held run has the state `PendingApproval`; the Operation controller only
starts queued runs, so it cannot start. `POST /api/v1/managed/operations/{id}/approve`
(or `/reject`) needs the owner-only permission `runs:approve` and is refused for
the person who started the run, even an owner. Approving queues the run exactly
as submitted; rejecting cancels it. Each outcome is a chained audit event
(`operation.approved`, `operation.rejected`, `operation.approval_expired`; the
creation event carries `approval: required`). A host with a waiting run cannot be
deleted. The controller's own fact refresh is never held.

Upgrading: a server that already sets `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS`
starts holding large `service.control` runs; automation that expects them to
start at once gets `PendingApproval` (CLI exit code 10).

Not covered: notifications of waiting runs (list them with `machinarchy run
--state PendingApproval`), approval by more than one person, and changing the
rules without a restart.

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
- Keys: `[a-z0-9](../[a-z0-9_.-]*[a-z0-9])?`, at most 50 bytes. Values: 1 to 128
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
system.facts`), through the same [executor](#executor-upload) and provider as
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

## Run output retention

Finished runs keep their captured output (stdout/stderr, encrypted) forever by
default. Output can contain secrets a command printed, so you can expire it
(ADR-066):

- `MACHINARCHY_RUN_OUTPUT_RETENTION` (for example `720h`; minimum `24h`; empty
  or `0` = keep forever, the default). A Control Manager sweep (every 10
  minutes, idempotent, safe with several replicas) clears the output of runs
  that finished longer ago than this.
- Only finished runs are touched. The run, its state, each target's state, exit
  code and error class, and the audit events stay. A cleared target reports
  `outputExpired: true`. Clearing is permanent: export what you need first.
- Each sweep that clears output writes one audit event, `operation.output_expired`
  (counts and the cutoff, never output), and increments
  `machinarchy_run_output_swept_total`; failures increment
  `machinarchy_run_output_sweep_failures_total`.
- Export before output expires: `machinarchy run ID --export FILE` or
  `GET /api/v1/managed/operations/{id}/export` (execute permission; audited as
  `operation.exported`; finished runs only).
- Deleting the Operation rows themselves, and the argument list of an old run,
  are not covered.

## Key management

Everything sensitive at rest is sealed the same way: each value has its own
data key, and the **key provider** (`MACHINARCHY_KMS_PROVIDER`, the root of
trust) wraps that data key under a named root key. Covered:

| Data | Where |
|---|---|
| Secrets (SSH keys, passwords) | Secret Store |
| The agent-gateway signing key | Secret Store (system secret) |
| Operation specs, per-host output, live progress of detached runs | `operations`, `operation_targets` |

Every value records its key ID (`local:<id>`) and is bound to its row
(AAD), so a value copied to another row does not decrypt. Operation data
written before key IDs existed is still read, and the rewrap reseals it.

**Built-in provider (`local`, default).** Root keys are derived from
`MACHINARCHY_ENCRYPTION_SECRET[_FILE]` under `MACHINARCHY_ENCRYPTION_KEY_ID`.
Earlier secrets go in the keyring file (`MACHINARCHY_ENCRYPTION_KEYRING_FILE`,
JSON `{"<old key ID>": "<old secret>"}`, `0600`). Prefer the `_FILE` form:
environment variables are visible in `docker inspect` and process listings.

### Rotating the root key (drill)

Only data keys are rewrapped; the data itself is not re-encrypted.

1. Write the current secret into the keyring under its key ID, e.g.
   `{"bootstrap-v1": "<current secret>"}`.
2. Set a new `MACHINARCHY_ENCRYPTION_SECRET[_FILE]` and a new
   `MACHINARCHY_ENCRYPTION_KEY_ID` (e.g. `v2`); restart every replica.
   New values use `local:v2`; old ones still open through the keyring.
3. Rewrap until done (owner session):
   `machinarchy secret rewrap --old-key-id bootstrap-v1` and repeat while the
   result has `"done": false`. It covers secrets and Operation data
   (`operationData.remaining`).
4. Remove the old entry from the keyring and restart.
5. Keep the old secret until your **database backup retention** has passed:
   older backups hold data keys wrapped by it.

If step 3 answers 503, a value did not open with any configured key: keep the
keyring entry and check that the secrets in it are the ones that were in use.

### Switching to an external KMS (future)

Optional providers (Vault, AWS, GCP, Azure) plug into the same interface and
pass the same contract suite (`internal/secrets/providertest`). Switching is
the same drill with two providers configured at once: the new one current,
the old one previous; rewrap until done; then remove the old one. Their key
IDs name the provider (`vault:…`), so both can be configured together.

## SSH host keys

A Host does not need a hand-entered fingerprint. The Host controller scans its
SSH host keys before anything authenticates; the scan sends no credential and
follows the egress policy. The Access Profile's `hostKeyPolicy` then decides:

| Policy | What happens | Use |
|---|---|---|
| `tofu` | The keys seen on first contact (every algorithm the host offers) are pinned automatically and audited as `resource_host.host_key_trusted` with `source=tofu`. Allowed only with private-key authentication; a password profile falls back to `approve`. | Networks you trust at enrolment time |
| `approve` | The Host waits with `HostKeyPendingApproval` and `status.observedHostKeys`. An owner runs `machinarchy hosts trust NAME` (typed check of the key, or `--fingerprint` in a script), or `--all-pending [-l TAGS]` to be asked about each host in turn; `--yes` never approves a key. | Production default |
| `ca` | Hosts present SSH host certificates signed by a CA listed in the profile's `hostCertificateAuthorities` (authorized_keys format), for the dialed host name. No per-host data. | Fleets with an SSH CA |
| `pinned` | Only fingerprints set in `spec.accessTarget.trust` are trusted, and nothing is scanned. | Keys verified out of band |

A profile without a policy uses `MACHINARCHY_SSH_HOST_KEY_POLICY`: `tofu` in
development and `approve` in production by default, or `pinned`.

**Safety rules:**
- **A changed key is never accepted automatically.** If a host presents a key
  that is not trusted, the Host becomes `HostKeyChanged`, and the condition
  names both the presented and the trusted fingerprints. Nothing is sent to
  the host. An owner must check the change out of band and run
  `machinarchy hosts trust NAME --replace`.
- **Moving a Host clears its trust.** Changing a Host's endpoint (owner only)
  clears its trusted keys, unless new ones are sent with the change, and the
  new endpoint is scanned again.
- **Approval names exact keys.** It sends the exact fingerprints the owner
  reviewed and the spec generation they saw, so a key that changed in the
  meantime is not trusted by mistake.
- **A scan is all or nothing.** It opens one connection per key type
  (Ed25519, ECDSA, RSA). If one of them still fails after a retry, the scan
  fails and nothing is pinned or offered for approval. An incomplete set would
  break later connections that negotiate the missing type.

**Scans are rate limited.** Each scan connection ends before authentication.
OpenSSH 9.8 and later (`PerSourcePenalties`, `noauth`) penalises an address
that makes many such connections and then refuses all of them for a while,
including real logins.

The controller therefore reuses a Host's last scan for 10 minutes while the
Host waits for approval or reports `HostKeyChanged`. A spec change, such as
an approval or a new endpoint, triggers a fresh scan right away.

If a Host shows `ConnectionFailed`, and sshd logs `srclimit_penalise` for the
controller's address, wait out the penalty. Do not restart the controller in a
loop. To exempt the controller, use `PerSourcePenaltyExemptList` in
`sshd_config`.

## Detached execution

A run with `detach: true` (the CLI's `run --detach`, and any run with a timeout over 15 minutes) does not keep an SSH session open.

**How it runs:**
- Short sessions per host install the executor if needed and start the command under a supervisor.
- The worker's poller then reads the state and output with short sessions, one per target, every 5 s for the first minute, then less often, up to every 30 s.
- A run may last up to 24 hours (`timeoutSeconds` up to 86400; attached runs keep 900 s).
- Targets launch `concurrency` at a time, so 200 hosts × a 5-minute command take about 5 minutes.

The command is started by the uploaded executor, which keeps one owner-only
directory per target under `<state root>/exec/ops/`, holding `stdout` and
`stderr` (each capped at the profile's `execution.maxOutputFileBytes`, 100 MiB
by default) and the exit status. A finished target's directory is removed once
the controller has read it; the executor sweeps leftovers after 7 days.

### Executor upload

Every command run and `system.facts` run on an SSH host goes through the
`machinarchy-agent` executor (`exec --stdio`, ADR-075). The server image
carries the pinned builds for Linux amd64 and arm64. Before a task starts
(each attempt of an attached retry, and each detached launch), the controller:

1. checks the platform and the SHA-256 of the executor on the host;
2. if it is missing or differs, uploads it gzipped (about 5 MB) to a temporary
   name, checks the checksum on the host and renames it;
3. keeps this build and one older one.

It is stored as `<state root>/executor/machinarchy-agent-<version>-<sha256>`
(directory and file mode `0700`); the state root is the profile's
`execution.stateRoot`, by default `$HOME/.local/state/machinarchy`. A failed
upload or a checksum mismatch **fails the target** and sets the Host's
`Executor` condition (see the runbook). Host checks upload nothing; a host no
run has reached has no `Executor` condition.

**Host requirements:** Linux amd64 or arm64; a POSIX `sh` with `sha256sum`,
`gzip` and `mktemp`; a state directory owned by the login user on a filesystem
that allows execution; a clock within 2 minutes of the controller's. Other
hosts can be inventoried but not run on.

The server loads the builds from `MACHINARCHY_EXECUTOR_DIR`, set in the image.
A missing build or one that differs from the pinned checksum stops the process
at startup. Empty (the default of a binary built from source) means SSH command
and facts runs fail with `executor_unavailable`.

### Privileged tasks

A privileged task runs only in the host's **root executor service** (ADR-075 §4,
agent 0.4.0): systemd Linux amd64 or arm64. The controller marks the task in its
signed request; the resident agent, or the uploaded executor over SSH, forwards
it to `/run/machinarchy/executor.sock` and never runs it itself. Which tasks are
privileged is fixed by task name. The one you can submit is `executor.probe`,
which writes the command ID to `/var/lib/machinarchy-executor/probe` as root and
returns the service's version. `config.observe` and `config.apply` are also
privileged, but only the controller may create them, and nothing does yet; they
need agent 0.6.0 and a root executor of that version. Use the probe to check an
installation:

```sh
machinarchy run --on tier=web --do executor.probe
```

It needs the same permission and approval as any task that changes a host. It
is sent once and never retried.

**Install**, once per host, as root:
- agent hosts: the agent's `install.sh --privileged --host-id ID` (see the agent
  repository's systemd guide); it adds the agent's user to `machinarchy-exec`;
- SSH hosts: [`hosts prepare`](#preparing-an-ssh-host), or the same files from
  your own tooling with the login user added to `machinarchy-exec`.

`ID` is the host's ID in the controller. The service trusts the keys in
`/etc/machinarchy/executor/trusted-keys`; update it when the
[signing key is rotated](#rotating-the-controller-signing-key), or privileged
tasks fail with `bad_signature`.

**Allow list.** `/etc/machinarchy/executor/allow` holds one task name per line
and is empty after installation: the service runs nothing until the host owner
adds a name. Add only what the host needs. `executor.probe` is harmless;
`exec.run` allows any command as root and the controller does not submit it as
privileged; leave `executor.upgrade` off unless the root executor may be
replaced remotely. Configuration tasks take scope lines instead of a bare name
(`config.apply file /etc/myapp/`, see the agent repository's systemd guide).
`hosts prepare` cannot write such lines and replaces the list on every run.

#### Preparing an SSH host

`hosts prepare` installs the service over SSH without the agent (ADR-075 §4.4):

```sh
machinarchy hosts prepare web-01 --access sudo-admin --allow executor.probe
machinarchy run ID --approve   # another owner
```

`--access` names a second SSH access entry whose login can run `sudo -n`
(passwordless `sudo` for `sh`, which is full root). It must not be the host's own
entry. The host's own login needs no `sudo`; it only joins `machinarchy-exec`.
The host's pinned SSH keys apply to both. The task, `executor.prepare`:

- is submitted by an owner and **always** waits for another owner, whatever the
  approval settings say, so a workspace with one owner cannot use it;
- cannot be scheduled or retried;
- sends the pinned build straight into a root-owned directory, checks its
  SHA-256 there, then writes the host ID, the controller's current public key,
  the allow list and the unit files, and enables the socket;
- **replaces** the allow list on every run (`--allow ''` allows nothing), and
  upgrades the build and key at the same time. Run it again after a signing key
  rotation;
- with `--remove`, stops and deletes the service and takes the login out of
  `machinarchy-exec`. The task ledger in `/var/lib/machinarchy-executor` and the
  group are kept;
- refuses a host that has the `machinarchy-agent` unit: use the agent's
  installer there;
- records an `executor.prepare` audit event (host, version, key fingerprint,
  allow list, login user, requester, approver) before it changes anything.

Needs systemd, Linux amd64 or arm64, and `sudo`; `su` and `doas` are not
supported. A failure before the root step changes nothing. One during it can
leave some files written; the socket is enabled last, and running the task again
completes the change. Error classes are in the
[runbook](runbook.md#privileged-task-errors).

**Host condition.** `RootExecutor` shows what the last privileged task found
(present with its version, missing or denied). Host checks send nothing
privileged, so a host no privileged task has run on has no such condition, and
the condition is not updated by installing or removing the service.

**How a command runs.** The controller sends one signed request on the
session's stdin; no argument you typed is on the SSH command line. The program
is started with `execve`, **without a shell**: shell syntax and builtins need
an explicit `sh -c` (which the execution policy must allow). It starts in the
login user's home directory with umask `077`, no stdin, and the session's
`PATH` plus the standard system directories. The request is signed with the
controller key (the one agents pin) and names the host, Operation, target and
attempt.

An attached run keeps up to 128 KiB of each stream, the first 15 KiB and the
tail, and the stored result keeps its usual 64 KiB bound.

**Supervisor** of a detached run, chosen by the executor: `systemd-run` as root
with a running system manager; otherwise `systemd-run --user` when the user has
lingering on (`loginctl enable-linger USER`) and a reachable user manager;
otherwise `setsid`. The Access Profile's `execution.supervisor` values `auto`,
`systemd` and `setsid` no longer change this; `attached` still refuses detached
runs with `detached_disabled_by_profile`.

Under systemd, cancel and timeout also kill processes that left the command's
process group (a daemon that double-forks), through the unit's cgroup. Under
`setsid` such processes survive; this is a known limitation. With `setsid` and
logind's `KillUserProcesses=yes` a detached run stops with the session: enable
lingering.

**Timeouts and cancel** are enforced twice:
- on the host, by the executor (TERM, then KILL after 10 s) and systemd's `RuntimeMaxSec`;
- by the poller, which sends a cancel if a detached command is still running 60 s past its deadline.

**Lost.** A target ends `Lost` when its outcome cannot be known. It is never retried:

| Error class | Cause |
|---|---|
| `supervisor_lost` | The supervisor died without recording an exit: a reboot, the OOM killer, or the unit stopped |
| `state_missing` | The target directory disappeared |
| `unreachable` | The host stayed unreachable past the deadline plus 5 minutes |
| `unreachable_during_cancel` | The host stayed unreachable for 5 minutes after a cancel |

**Restarts are safe.**
- Commands keep running on the hosts while workers restart. Nothing is marked `Interrupted`, and the poller picks the targets up again.
- A worker killed after a target became `Running` but before its launch was recorded sent nothing; the target ends `Interrupted` (`dispatch_lost`) and is not launched.
- A launch whose reply was lost is adopted if the command started, and launched again (up to 3 attempts) if it provably did not.
- A command never starts twice: the executor refuses a repeated command ID and adopts an existing target directory.

**Output.**
- Each stream keeps its first and last 15 KiB plus the total size.
- `GET …/operations/{id}/targets/{hostId}/output?stream=&from=` serves it by byte offset, live while the command runs. `machinarchy run ID --host NAME --follow` uses it.
- New output appears at the poll interval: 5 s for the first minute, then up to 30 s.
- Only callers allowed to run commands can read output; readers see the `progress` sizes only.

**Avoid changing a Host during a run.** A change to the Host's spec (endpoint, trust) means the credential check no longer matches the Operation, so polls stop and the target ends `Lost`.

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

## Metrics

Every process serves `/metrics`: on the API port by default, or only on
`MACHINARCHY_METRICS_LISTEN_ADDR` when that is set (API and monolith). The
Control Manager's operations listener is never public.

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
| `machinarchy_operationworker_operations_in_progress`, `_targets_total{state}`, `_target_duration_seconds`, `_panics_total` | Command execution. |
| `machinarchy_operationworker_running_targets`, `_detached_launches_total{outcome}`, `_polls_total{outcome}`, `_poll_duration_seconds`, `_lost_targets_total` | Detached runs: targets running on hosts; launches `confirmed`, `unconfirmed`, `relaunched` or `failed`; polls `ok` or `unreachable`; targets ended `Lost`. |
| `machinarchy_authz_denied_total{target}`, `machinarchy_audit_anchors_total`, `_audit_anchor_failures_total`, `_audit_anchor_lag_seconds` | Authorization denials (every one, not deduplicated); audit anchors acknowledged and failed; age of the oldest audit head the sink has not acknowledged. Alert on a sustained lag above twice the anchor interval or any rise in failures. |
| `machinarchy_agent_gateway_registrations_total{outcome}`, `_lease_renewals_total{outcome}`, `_results_total{status}`, `_commands_total{type,outcome}` | Agent traffic; `invalid` counts unauthenticated messages. |
| `machinarchy_agent_delivery_queued{engine,kind}`, `_oldest_seconds` | Commands (`command`) and result acknowledgements (`ack`) not yet delivered, and the age of the oldest whose agent holds a live lease. Every replica reports the same totals: do not sum them. |
| `machinarchy_agent_delivery_sends_total{engine,kind}`, `_undeliverable_total`, `_claim_wait_seconds` | Sends to agent streams; commands given up after the fifth send; time from queueing to the first send. |

Suggested alerts: readiness failing for 5 minutes; `queue_depth` above 1000
for 10 minutes; a controller's queue wait above its bound (below); any increase of `operationworker_panics_total`; a rate of
`agent_gateway_*_total{outcome="invalid"}` above zero (forged or misconfigured
agents); `lease_renewals_total{outcome="error"}` above zero; any increase
of `host_key_events_total{event="changed"}`; any increase of
`lost_targets_total`; a sustained rate of `polls_total{outcome="unreachable"}`;
`agent_delivery_oldest_seconds` above 150 (30 s acknowledgement timeout × 5
sends); any increase of `agent_delivery_undeliverable_total`.

### Dispatcher classes

Dispatchers do all remote work. Each work class has its own slots, so a full
class takes none from another (ADR-074 §4). Alert when a class's p95
`machinarchy_dispatch_slot_wait_seconds` stays above its bound for 10 minutes:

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
| `Ready` over SSH (`SSHVerified`) | `reconciliation.sshHostCheckSeconds` after its last check (default one week), plus a fixed share of up to a tenth of that per Host, so checks spread out |
| `Ready` through its agent | every `controlManager.resyncSeconds`; nothing is sent to the host |
| Not `Ready` | after `reconciliation.managedHostResyncSeconds` |

A new or changed Host, a changed Access Profile and a host-key failure on a run
are checked at once. The last check time is `status.lastObservedAt` (the
`CHECKED` column of `machinarchy hosts`), so restarts do not recheck every Host.
For a `Ready` SSH Host, `ProbeOverdue` starts twice
`controlManager.resyncSeconds` after the check was due, not after the last one.

**Limitations.** `Ready` can be as old as the interval: an idle SSH Host that
became unreachable, changed its key or lost its credential shows late. A run
still verifies the host key and signs in itself. A rotated secret does not
trigger a check; use `machinarchy hosts check` (which stores nothing) or lower
the interval. A Control Manager that crashes between receiving a recheck event
and finishing the check leaves that Host to its interval.

### Controller queues

Each controller has its own bounded queue, workers, rate limit and step
timeout, so one kind cannot take another's capacity (ADR-074 §2). Alert when a
controller's p95 queue wait stays above its bound for 10 minutes:

| Controller | p95 queue wait bound |
|---|---|
| `host` | 60 s |
| `schedule` | 30 s |
| `facts-refresh`, `packages-refresh` | 60 s |

```promql
histogram_quantile(0.95, sum by (le) (rate(machinarchy_controlmanager_queue_wait_seconds_bucket{controller="host"}[10m]))) > 60
```

The same query with another `controller` label and bound covers the others.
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

## Timeouts

| Bound | Value |
|---|---|
| HTTP read header / read / write / idle | 5s / 15s / request timeout + 5s / 60s |
| API request context (database and gateway calls) | `MACHINARCHY_HTTP_REQUEST_TIMEOUT`, default 25s |
| One database statement | Request timeout − 5s (at least half of it): 20s by default. PostgreSQL `statement_timeout` on every connection; the SQLite busy timeout. Migrations are exempt and bounded by `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT` |
| Agent capability call | `timeoutSeconds` of the Operation (default 60s, max 3600s); no result by command lifetime + timeout + 2 min makes the target `Lost` |
| Per-host command | `timeoutSeconds` of the Operation: max 900s attached, 86400s detached |
| Reconcile | runtime configuration `reconciliation.timeoutSeconds` |
| Shutdown | `MACHINARCHY_SHUTDOWN_TIMEOUT` |

## Backup and restore

What must be backed up, and what cannot be recovered without it:

| Item | Where | Backed up how |
|---|---|---|
| Database (hosts, users, Operations, audit, secret ciphertext, outbox) | SQLite file or PostgreSQL database | Below. The authoritative copy. |
| Encryption key set (`MACHINARCHY_ENCRYPTION_SECRET[_FILE]`, key ID, keyring file) | Your secret manager or file | **Separately** from the database, under separate access (ADR-046). A database backup without the matching keys cannot decrypt stored credentials; a backup that holds both defeats the separation. |
| Controller signing key, agent gateway keys | Secret Store (in the database) | With the database; agents pin the public key. |
| Audit archives and anchor sink | Where `audit export` and the anchor sink wrote them | Already off-database; keep them past the database backup retention. |
| NATS/RabbitMQ state | Broker | Not backed up. The broker carries notifications; the outbox in the database is the source of truth and is replayed. |

**SQLite.** Never copy the `.db` file while the server runs: committed data can still be in the `-wal` file. Take a consistent copy with SQLite itself, on a host that has the `sqlite3` CLI and the file (the distroless image has none; use a sidecar or the volume's host):

```sh
sqlite3 /data/machinarchy.db "VACUUM INTO '/backups/machinarchy-$(date -u +%Y%m%dT%H%M%SZ).db'"
chmod 600 /backups/machinarchy-*.db
```

It reads one snapshot, applies the WAL, and is safe with the server running. Restore by stopping the controller, placing the copy at the configured path (mode `0600`, directory `0700`; the store refuses looser permissions), and starting it.

**PostgreSQL.** Either logical dumps (`pg_dump --format=custom`; restore with `pg_restore` into an empty database) or, for a lower RPO, base backups with WAL archiving (point-in-time recovery) as your platform provides. The `pg_dump` major version must be at least the server's. Stop every controller replica before restoring so no old process writes to the restored database, then start one and check readiness before starting the rest.

**After any restore**, run through this list (it is what `TestRestoreExercise` automates):

1. The process starts: the schema is accepted (a database the build cannot run, such as one from an incompatible schema, is refused at startup; see "Upgrades and schema").
2. `machinarchy audit verify` is valid and its `headHash` and event count match what you recorded, or an off-database anchor and `audit export` archive. Events written after the backup are gone; the anchor shows how many.
3. A stored secret resolves: run `machinarchy hosts check NAME` for a host that uses a stored credential. A `decrypt` error means the key set does not match the backup (see "Rotating the root key" and the runbook).
4. Undelivered outbox events are delivered again (they are claimable by the Control Manager), and delivered ones are not repeated. The next periodic host resync repairs anything else.
5. Operations that were running at backup time have lost their leases: they end `Interrupted`, and detached targets are polled again once leases expire (2 minutes at most; see "High availability"). The commands may have run.

**Restore exercise.** `go test -run TestRestoreExercise -v ./internal/store/` takes a backup with the procedure above (SQLite `VACUUM INTO`; PostgreSQL `pg_dump --format=custom` and `pg_restore` into an empty database), restores it, and checks items 1 to 4 on a database with audit events, a canary secret and a mix of delivered and pending outbox events. It also proves that opening the restored copy with a different key does not decrypt the canary. Run it against PostgreSQL with `MACHINARCHY_TEST_POSTGRES_URL` set and `pg_dump`/`pg_restore` on `PATH` (or `MACHINARCHY_TEST_PG_BIN_DIR`); whether CI has `pg_dump` is not verified, so the PostgreSQL half skips there unless `MACHINARCHY_REQUIRE_POSTGRES_TESTS` makes the missing tool a failure. Repeat the exercise by hand on a copy of production data before relying on a backup, and after every major version upgrade; record the date, the backup age, the elapsed time and the audit head.

### Recovery objectives

These are targets the design supports, not guarantees from the product: the backup schedule is yours.

| Mode | RPO (data lost) | RTO (time to serve again) |
|---|---|---|
| SQLite, one process | The backup interval (nothing is streamed). Daily is a common choice; hourly if the audit trail matters. | Minutes: copy the file back and start. The exercise restores a small database in under a second; time grows with file size and copy speed. |
| PostgreSQL, scheduled dumps | The dump interval. | Dump size and restore speed, plus up to 2 minutes for leases to expire. |
| PostgreSQL with PITR | Seconds to the last archived WAL segment (platform dependent). | Base-backup restore and WAL replay time, plus the lease wait. |
| Key set | None may be lost: losing it makes stored credentials unrecoverable. | Immediate from the secret manager; re-enter SSH credentials (`access rotate`) if truly lost. |

Alert on backup age and on the age of the last restore exercise; the application does not know when you take a backup. ### Measured backup and restore times

`MACHINARCHY_RESTORE_HOSTS=500 go test -count=1 -timeout 90m -run TestRestoreExercise -v ./internal/store/` runs the restore exercise on a large dataset and logs the timings; set the PostgreSQL variables above for that half.

The size is an assumption: 500 hosts is the proposed, unconfirmed scale profile (`docs/product/product-vision.md`, decision D6). The dataset is 7,300 Operations (20 a day for a year) of 50 targets with 4 KiB of random output each, 200,502 audit events and 375,000 package rows (750 per host). Not included: fact history, groups, schedules and approvals.

Measured 2026-12-03, one run per engine, on an Intel i7-9750H laptop (12 threads, 16 GiB), macOS 26.7.3, Go 1.27.4. SQLite was on the local disk. PostgreSQL 16.16 ran in a Docker 29.9.3 container (3 CPUs, 6 GB, default settings), with `pg_dump` and `pg_restore` run inside it. All post-restore checks of the exercise passed.

| Step | SQLite | PostgreSQL |
|---|---|---|
| Database size | 1,772 MiB | 2,240 MiB (tables with indexes) |
| Backup size | 1,761 MiB | 1,109 MiB (custom format) |
| Backup | 28 s (`VACUUM INTO`) | 77 s (`pg_dump`) |
| Restore | 3.4 s (file copy, same disk) | 39 s (`pg_restore`, one job, empty database) |
| Open the restored database | under 0.1 s | under 0.1 s |
| `audit verify` (check 2) | 1.3 s | 1.7 s |

What this means for the objectives above:

- **RTO** at this size: the restore, process start and the checks, plus up to 2 minutes for leases to expire. The database part took seconds on SQLite and under a minute on PostgreSQL. Fetching the backup from where it is stored, deciding to restore and moving the key set are not included and are likely to dominate.
- **RPO** with dumps or copies: the backup interval plus the time one backup takes, because a backup holds the data as of its start. An interval shorter than a few minutes is not worthwhile at this size; use PITR instead.

Not measured: PITR and WAL replay, a managed or remote PostgreSQL, network or object-storage transfer, backups while the server is writing, cold file cache, parallel `pg_restore`, and more than 500 hosts.

## Deployment profiles

| Profile | Database | Processes | Broker | Use when | Limits |
|---|---|---|---|---|---|
| Single node | SQLite on a local volume | `machinarchy-monolith`, one instance | `memory` (development) or none for SSH-only | One team, tens of hosts, a single host you can back up and restart | One writer; no failover; restart means short downtime. Never run two controllers on one file: a second one on the same machine fails at startup (it cannot lock `<database>.manager.lock`; leave that file in place). |
| Single node, agents | SQLite | Monolith or API + one Control Manager | None needed (database delivery); `nats` or `rabbitmq` with TLS optional | Same, plus `machinarchy-agent` hosts | The gateway (and a broker, if used) is a single point of failure. |
| High availability | PostgreSQL (managed, with PITR) | 2 or more API replicas behind a load balancer; 2 or more Control Managers | None needed (database delivery); `nats` or `rabbitmq` with TLS optional | Hundreds of hosts, an uptime goal | Recovery times in "High availability"; the 100-host measurements (below and in `ChangeLogAI.md`) are control-plane only. |

Kubernetes is optional (ADR-051); the probes are in "Kubernetes probes".

## Service objectives

Starting points for a runbook; adjust to your fleet. Measurements are from one laptop, SQLite and PostgreSQL, a fake connector (`test/bench`), so they bound control-plane overhead only, not SSH or agent latency. See "100-host baseline on PostgreSQL"; for figures that include SSH and an agent (local containers), see "SSH and agent baseline on local containers".

| Objective | Target | Signal |
|---|---|---|
| API available | 99.5% of 1-minute windows ready | `/healthz/ready`; `machinarchy_http_requests_total{status=~"5.."}` against all requests |
| API read latency | p95 under 250 ms for list and show | `machinarchy_http_request_duration_seconds` by `route` (a 100-host list took 1.4 ms on SQLite and 3.7 ms on PostgreSQL in the benchmark) |
| Control Manager keeps up | `queue_depth` under 1000 and p95 queue wait under its bound for 10 minutes | `machinarchy_controlmanager_queue_depth`, `_queue_wait_seconds` |
| Operations start | A queued run starts within 5 seconds | The worker scans every 500 ms; the benchmark's 100-target run was dominated by that tick |
| Host drift repaired | Within 1.5 x `controlManager.resyncSeconds` | See "High availability" |
| Audit anchored | Anchor lag under twice the interval | `machinarchy_audit_anchor_lag_seconds` |
| Backups | Newest backup younger than the RPO; newest restore exercise under 90 days | Your backup system |


### 100-host baseline on PostgreSQL

`MACHINARCHY_TEST_POSTGRES_URL=postgres://… go test -run '^$' -bench Fleet100 -benchtime 30x ./test/bench/` runs the 100-host benchmark on a disposable PostgreSQL server (each fleet in its own schema; without the variable it runs on SQLite). Measured 2026-12-02 on an Intel i7-9750H laptop (12 threads), macOS, Go 1.27.4, PostgreSQL 16.16 in a local Docker container (default settings, loopback, pool of 8), fake connector with no network time, one run on one machine. The two runs below are the full set of PostgreSQL runs; 0 errors in either (the benchmark fails on any error). Latencies are milliseconds, p50 / p95.

| Scenario (100 hosts) | PostgreSQL run 1 | PostgreSQL run 2 | SQLite (5 runs, 2026-12-02) |
|---|---|---|---|
| Bulk import | 455 / 841 | 472 / 597 | 83 / 100 |
| List by selector | 3.8 / 4.4 | 3.6 / 4.1 | 1.5 / 1.8 |
| Host check, 10 at a time (per check) | 0.9 / 1.6 | 1.0 / 1.6 | 0.5 / 1.9 |
| Operation on 100 targets, end to end | 912 / 1143 | 504 / 1006 | 510 / 602 |

The import and operation numbers vary between runs (the operation includes the 500 ms worker tick). Import is about five times slower on PostgreSQL because each statement is a network round trip, still under one second for 100 hosts. Not measured: a remote or managed PostgreSQL (network latency adds to every statement), replicas, or fleets above 100 hosts.

### SSH and agent baseline on local containers

`make bench-real-hosts` starts the SSH fixtures and a throwaway monolith, registers the three SSH fixtures (`deployments/testing/`) and one agent container, and runs `BenchmarkRealHosts` (`test/bench`) through the public API, so SSH, agent delivery and the command are included. The benchmark alone works against any control plane; its variables are listed in `test/bench/real_test.go`.

Measured 2026-12-03 on an Intel i7-9750H laptop (12 threads, 16 GiB), macOS 26.7.3, Go 1.27.4, monolith with the memory broker and a plaintext agent gateway (development settings), Docker 29.9.3 (3 CPU VM), OpenSSH 10.3p1 with default `MaxStartups 10:30:100`, `ssh.maxConcurrent` 32, 4 workers, run concurrency 10, 20 iterations, one run each. **These are containers on one machine, not real hosts**: no network distance, shared CPU, and each "30 host" fleet is 3 servers registered 10 times. Latencies are milliseconds, p50 / p95.

| Scenario | SQLite, 30 SSH records | PostgreSQL 16, 30 SSH records | SQLite, 3 SSH records |
|---|---|---|---|
| Host check, 10 at a time (per check) | 126 / 1106 | 130 / 1127 | 45 / 1044 |
| `uptime` on all SSH hosts, end to end | 900 / 1081 | 1013 / 1141 | 519 / 1534 |
| 8 such Operations at once, per Operation | 3436 / 5304 | 5462 / 7567 | 1114 / 2165 |
| Failed targets in those | 879 of 4800 | 684 of 4800 | 0 of 480 |
| `system.facts` on 1 agent, end to end | 518 / 1468 | 497 / 550 | 518 / 1471 |

With 3 records, 16 Operations at once also failed 0 of 960 targets (p50 / p95 2072 / 3120). Operation times include the 500 ms worker tick. The p95 values near 1 s and 1.5 s were not investigated.

The failed targets (`remote_execution_failed`) go with `sshd` refusing connections: its log shows `drop connection ... Maxstartups`. With 10 records per server, one Control Manager opens up to 32 sessions across 3 servers, above the 10 unauthenticated connections each accepts before it starts dropping.

**Fleet-wide SSH admission: not added.** `ssh.maxConcurrent` already bounds one process, and nothing here showed the control plane or a distinct server running out. The limit that was hit belongs to a single server. There is no per-host limit across Operations: if several records or many replicas reach one server, expect drops unless its `MaxStartups` is raised or `ssh.maxConcurrent` lowered. Runs are not retried unless submitted with `--retry`.

Not measured: real hosts or networks, more than 3 servers or 1 agent, several replicas, an external broker, TLS on the agent connection.

## Metrics cardinality

Reviewed 2026-12-01 against every `prometheus.New*Vec` in the tree. Each label takes values from a fixed set, so series count does not grow with hosts, users, Operations or requests:

| Metric | Labels | Value set |
|---|---|---|
| `http_requests_total`, `_duration_seconds` | `method`, `route`, `status` | HTTP methods; the router's route template (never the URL, so IDs do not appear; unmatched paths collapse into `unmatched`); status codes. About routes x methods x a few statuses. |
| `controlmanager_queue_depth`, `_queue_wait_seconds`, `_queue_dropped_total` | `controller` | Registered controllers (a handful). |
| `controlmanager_reconciles_total`, `_duration_seconds` | `controller`, `outcome` | Registered controllers (a handful); 3 outcomes. |
| `controlmanager_outbox_deliveries_total` | `outcome` | `claimed`, `quarantined`. |
| `controlmanager_host_key_events_total` | `event` | 3 events. |
| `operationworker_targets_total`, `_launches_total`, `_polls_total` | `state` / `outcome` | Target states; launch and poll outcomes. |
| `agent_gateway_*_total` | `outcome`, `status`, `type` | Fixed protocol enums; unauthenticated input maps to `invalid`, never to a label value. |
| `agent_delivery_*` | `engine`, `kind` | Three engines, `command` or `ack`; never the agent (ADR-044). |
| `authz_denied_total` | `target` | A permission name, `human_session` or `owner_only`. |

No label carries a host, user, account, workspace, token, command, address or error text. Keep it so: add such identifiers to logs and the audit trail, not to metrics. A new label needs a bounded value set stated in the pull request, and an unknown value must be mapped to a fixed bucket.

## Upgrades and schema

The schema is a baseline (`000017_baseline.up.sql`) followed by numbered
migrations, one set per dialect (`internal/store/migrations`), applied at
startup (ADR-055). A database at version 17 or later is upgraded in place. One
at an earlier version, which includes every database from release 0.7.0 or
earlier, is refused (`ErrIncompatibleSchema`) and must be recreated (delete the
SQLite file, or drop and recreate the PostgreSQL database). There is no
downgrade: a build refuses a database that records a migration it does not
ship. Back up before any upgrade, and stop all old replicas before starting the
new build.

Migrations run at startup within `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT`
(10 minutes by default), separately from `MACHINARCHY_DATABASE_CONNECT_TIMEOUT`.

Some future migrations will rewrite tables on SQLite, which cannot change a
CHECK constraint in place; those take time proportional to the stored output
(an 834 MB database took 3 minutes on a laptop in a test). Raise the timeout
for larger databases. PostgreSQL changes constraints in place.

`managed_host_labels` is an indexed copy of every host's labels that label
selectors query. The API still returns labels from `managed_hosts`; both are
written in one transaction.

**Selectors at scale.** Label requirements (`tier=web`, `role in (a,b)`,
`tier!=legacy`, `canary`, `!canary`) run in the database, so neither a host
listing nor a preview scans the inventory, and an inventory over 10,000 hosts
no longer makes previews fail. Built-in fields and wildcards are checked on
the candidates. A selector with no label requirement (`name=web-*`) still
reads the whole inventory: 1.3 s on SQLite and 1.9 s on PostgreSQL for 50,000
hosts on a laptop, within the 25 s request deadline. A preview may match at
most 10,000 hosts.

`facts.` requirements are checked on the candidates like built-in fields, with
one facts read per page of 500 hosts. A selector with only `facts.` or built-in
requirements therefore reads the whole inventory; add a label requirement to
narrow it. This path has not been benchmarked.

**Host groups.** A rule or list that names groups reads the workspace's group
definitions once. A preview then runs one query per distinct selector the
groups reach (at most 20), or, if any of them has no label requirement, one
pass over the inventory that checks all of them. A preview reaching 20 distinct
selectors over 10,000 hosts took about 53 ms on SQLite and 82 ms on PostgreSQL
16 with label selectors (500 hosts matched), and 136 ms and 187 ms with name
wildcards (2,000 matched) (2026-12-03, i7-9750H, local Docker,
`BenchmarkGroupSelectors`). Facts and package selectors inside groups were not
benchmarked. A Host list filtered by a group with several selectors reads pages
of the inventory until the requested page is full, like a selector without
labels.

## Scheduled runs

The Control Manager (or the monolith) runs each enabled schedule as its own
controller step at its next firing time; a change to a schedule wakes it at
once, and a scan every 30 seconds catches what was missed. It creates at most
one Operation per scheduled time (ADR-073, ADR-074 §5). Manage them with `machinarchy schedules`
([CLI](../user/commands.md#schedules)).

- **Give the Control Manager the same `MACHINARCHY_RUN_APPROVAL_*` settings as
  the API.** A split deployment that sets them only on the API fires without
  approval. The Control Manager logs the policy it applies at start.
- Only the latest due time inside `startingDeadlineSeconds` runs; earlier ones
  are counted as missed. A time is skipped while the previous Operation of the
  schedule is unfinished, including one waiting for approval.
- A schedule whose principal is no longer a member, was demoted to reader, or
  used a token that is revoked, expired or deleted is **suspended**: disabled,
  with `status.suspendedReason`, until someone enables it.
- A time refused by a check is recorded with a reason (`execution_not_allowed`,
  `protected_environment`, `host_unavailable`, `access_profile_unavailable`,
  `group_not_found`, `no_targets`, `too_many_targets`, `invalid_definition`)
  and the timetable moves on. A storage failure is retried while the starting
  deadline allows.
- Nothing sends a notification. Watch `machinarchy_schedule_firings_total`
  (by `outcome`), `machinarchy_schedule_failures_total`, the `schedule.*` audit
  events and `status.lastFiring`.
