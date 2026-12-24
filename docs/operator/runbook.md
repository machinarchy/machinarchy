# Runbook

Symptoms, how to confirm them, and what to do. Logs are JSON on stdout;
filter on `"level":"ERROR"` and read the `error` field. Metrics are described
in [observability](observability.md#metrics).

## A user reports a failure in the web UI

A part of a page that did not load shows the ID of the request; **Copy** gives
the time, page, status, request ID and server version. Find the request in the
API log by its `request_id` field:

```sh
grep '"request_id":"THE-ID"' api.log
```

Without an ID the failure did not come with one: the server did not answer, or
something in front of it answered instead.

## The process exits at startup

| Log message contains | Cause | Fix |
|---|---|---|
| `load configuration: ... MACHINARCHY_...` | A setting is missing or invalid. | Fix the named setting; secrets must come from the environment or `0600` files. |
| `must have permissions 0700 or stricter` | The SQLite directory is group- or world-readable. | `chmod 700` the directory (in containers, mount a volume the image initialises, or `chown 65532 && chmod 700` it). |
| `incompatible schema version` / `ErrIncompatibleSchema` | The database was created by an older migration chain. | Development: delete the SQLite file or drop the PostgreSQL database. Restore a backup if data matters. |
| `production requires TLS to NATS` | NATS delivery with `nats://` in production. | Use `tls://` or set `MACHINARCHY_BROKER_NATS_CA_FILE`. |
| `production requires the controller's own NATS credential` | NATS delivery without one. | Set `MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE`, or the client certificate pair. |
| `was removed: agents get no broker credential` | A setting of the old per-agent NATS credential. | Unset it. |
| `MACHINARCHY_BROKER_ENGINE is set but the agent gateway is off` | Upgraded configuration. | Set `MACHINARCHY_AGENT_GATEWAY_ENABLED=true`, or unset the engine. |
| `another control manager uses a different agent delivery engine` | Replicas disagree on `MACHINARCHY_BROKER_ENGINE`. | Give all the same value. To change it, stop every replica first; a stopped one that did not shut down cleanly counts for a minute. |
| `connect agent gateway to NATS` | NATS unreachable or credentials wrong. | Check the URL, the credentials file and network policy. The process will not start without the gateway once configured; unset `MACHINARCHY_BROKER_ENGINE` to deliver from the database. |
| `provision agent command stream` | JetStream disabled or the stream exists with incompatible settings. | Enable JetStream (`-js`); inspect `nats stream info MACHINARCHY_AGENT_COMMANDS`. |
| `sslmode=verify-full` | Production PostgreSQL URL without full TLS verification. | Fix the URL and CA. |

## Readiness is failing

`GET /healthz/ready` returns the failing check by name.

- **database**: the pool cannot reach the database. Check
  `machinarchy_db_connection_waits_total` (exhausted pool) and database
  health. The process recovers on its own once the database is back.
- **control-manager**: startup recovery has not finished or the engine
  stopped. Look for `Control Manager startup resync failed` and its `error`.
- **agent-gateway**: commands cannot be delivered. With database delivery the
  poll query fails (`poll agent commands failed`): check the database. With a
  broker the connection is down (`agent gateway disconnected from NATS`, or the
  RabbitMQ equivalent); the client reconnects, check the broker.

## Operations stay Queued

1. Execution enabled? A disabled policy fails Operations when they run
   (`execution is disabled`); set `MACHINARCHY_EXECUTION_ENABLED` and the
   program list, then submit again.
2. Is a Control Manager or monolith running against the same database? The
   standalone API does not execute.
3. `machinarchy_operationworker_operations_in_progress` at the worker count
   (`controlManager.workers`) for a long time means hosts are slow or hanging; compare with
   `target_duration_seconds` and each Operation's `timeoutSeconds`.

## The API answers 500

`machinarchy_http_requests_total{status="500"}` rises. Find the request in the
API log by its `request_id` field; the entry with level `ERROR` has the cause.
`http request panicked` is a bug: only that request failed, and the log has
the stack under `stack`. File it with the log.

## Operations end Interrupted

- Reason `worker_stopped`: the process stopped while a command ran. The
  command may or may not have run on the host; Machinarchy never replays it.
  Check the host, then submit again if needed.
- Reason `dispatch_lost`: the Control Manager running the target crashed or lost
  the database for the target lease (`operations.targetLeaseSeconds`, default 2
  minutes). The command may or may not have run, and it is
  never dispatched again. Check the host, then submit again if needed.
- Target error `worker_panic`: a bug. `machinarchy_operationworker_panics_total`
  increased and the log has the stack under `stack`. File it with the log.

## A detached target is Lost

The outcome is unknown, and Machinarchy never retries it. Look at the host
before running the command again.

| Error class | Meaning |
|---|---|
| `supervisor_lost` | The host rebooted, the OOM killer took the supervisor, or someone stopped its unit (`machinarchy-OPERATION-HOST`) |
| `unreachable` / `unreachable_during_cancel` | The controller could not reach the host past the deadline plus 5 minutes, or for 5 minutes after a cancel. Check `polls_total{outcome="unreachable"}` and the host's `Ready` condition. A Host whose spec changed during the run (endpoint, trusted keys) also ends here |
| `state_missing` | The target's directory under the state root was removed |

For a detached target that failed to start:
- `launch_failed`: a launch whose reply was lost was never seen on the host, after 3 attempts.
- `launch_*`: the session failed before anything could start (host key, authentication, refused, egress policy).
- `executor_*`: nothing was started. See [SSH executor errors](#ssh-executor-errors).
- `detached_disabled_by_profile`: the profile's supervisor is `attached`.

## SSH executor errors

Target error classes of command and `system.facts` runs on SSH hosts. Nothing
was started unless stated.

| Error class | Cause and fix |
|---|---|
| `executor_unavailable` | `MACHINARCHY_EXECUTOR_DIR` is empty in the Control Manager |
| `executor_unsupported` | Not Linux amd64 or arm64; see the Host's `Executor` condition |
| `executor_install_failed` | The upload failed (disk, permissions, missing `gzip`/`sha256sum`); see the `Executor` condition |
| `executor_checksum_mismatch` | The build on the host is not the pinned one after upload. Treat as suspicious and check the host |
| `executor_clock_skew`, `executor_expired` | The host's clock is wrong; fix time synchronisation |
| `executor_busy` | Another request holds the target; an attached run marked with retry tries again |
| `executor_unavailable` with a configured directory | The executor refused: its state directory is shared or not owned by the login user, or the supervisor failed |
| `executor_bad_signature`, `_wrong_target`, `_replayed`, `_unknown_task`, `_unsupported_version`, `_invalid_request`, `_unsupported_platform` | The executor refused the request; check the controller and executor versions and report it |
| `executor_no_reply` | (`system.facts`) the session ended without a reply |
| `facts_collection_failed` | The executor ran but could not collect facts |
| `connection_timed_out`, `connection_failed` | A command run could not connect (or upload the executor) before anything was sent: nothing ran. A host name that DNS cannot resolve is `connection_failed` on a run; `hosts check` names it `HostNameNotResolved` |
| `authentication_failed`, `connection_refused`, `host_key_rejected`, `target_not_allowed` | A command run was refused at the connection; these have their own class before and during the launch. Nothing ran |
| `remote_execution_failed` | A command run lost its session during the launch, with a timeout or other error. The command may or may not have run |

## Privileged task errors

Target error classes of [privileged tasks](execution.md#privileged-tasks), the
same on SSH and agent hosts. Nothing was run unless stated.

| Error class | Cause and fix |
|---|---|
| `privileged_executor_missing` | The host has no root executor service |
| `privileged_executor_denied` | The agent or login user is not in `machinarchy-exec` |
| `task_not_allowed_on_host` | The host's `/etc/machinarchy/executor/allow` does not name the task |
| `bad_signature` | The service's `trusted-keys` lacks the controller's current key |
| `wrong_target` | The service's `host-id` is not this host's ID |
| `expired`, `clock_skew`, `replayed` | The host's clock is wrong, or the request was seen before |
| `agent_version_unsupported` | The agent is too old for the task: privileged tasks need 0.4.0, configurations 0.6.0, and 0.7.0 when they hold secret references. Upgrade it; the server learns the new version when the agent renews its lease |
| `execution_failed` | The service ran the task and it failed (the state of the host is whatever the task left) |

`executor.prepare` ([preparing an SSH host](execution.md#preparing-an-ssh-host)):

| Error class | Cause and fix |
|---|---|
| `sudo_unavailable` | The `--access` login cannot run `sudo -n`; nothing changed |
| `systemd_unavailable` | The host does not run systemd; nothing changed |
| `login_user_unknown` | The host's own login does not exist there; nothing changed |
| `login_user_unsupported` | The host's own login name is not a plain lowercase Unix name; nothing changed |
| `agent_installed` | The host has the agent; use its `install.sh --privileged` |
| `executor_checksum_mismatch` | The build arrived damaged and was discarded; run again |
| `executor_unsupported` | Platform, a required tool or the build cannot run there |
| `prepare_failed` | A root step failed and some files may be written; fix the host and run again |
| `outcome_unknown` | The connection ended during the root step; run again |
| `audit_failed` | The audit event could not be written; nothing changed |
| `approval_missing` | No second person approved the run; nothing changed |
| `outcome_unknown` | No reply: the task may or may not have run. Check the host before repeating it. A package install through an agent older than 0.13.4 is reported this way after 5 min 15 s and goes on as root: upgrade the agent, or [raise its limit](agents.md#capability-operations) |

## A target is TimedOut or Failed

`GET /api/v1/managed/operations/{id}` (operator or owner) shows each target:

- `TimedOut` / `timeout`: the command exceeded `timeoutSeconds`.
- `Failed` with an exit code: the program ran and failed; read stdout/stderr.
- `Failed` / `connection_timed_out`, `connection_failed`, `authentication_failed`, `connection_refused`, `host_key_rejected`: SSH could not connect or log in; nothing ran.
  `remote_execution_failed` means the session was lost while the command was starting, so it may have run. Check the host's `Ready` condition (`hosts`), its endpoint and
  trusted key, and the Access Profile's secret version.
- `Failed` / `access_profile_unavailable`: the profile or its pinned revision
  was deleted or disabled after submission.

## Hosts never become Ready

The Host controller verifies SSH with the bound Access Profile. Read
`status.conditions` on the host:

- egress denied: the endpoint is outside `ssh.allowedCIDRs` (required
  in production) or
  its port is not allowed;
- `HostKeyPendingApproval`: the keys were scanned and wait for an owner. Check
  them out of band if you can, then `machinarchy hosts trust NAME` (or
  `--all-pending`, which asks about each host);
- `HostKeyChanged`: the host presents a key that is not trusted. Nothing was
  sent to it. This may be a reinstalled host or someone in the middle: verify
  the new key out of band before `machinarchy hosts trust NAME --replace`. The
  change is audited once as `resource_host.host_key_changed`, with the
  presented and trusted fingerprints, and counted in
  `host_key_events_total{event="changed"}`;
- `HostKeyNotTrusted`: the `pinned` policy with no trusted key, or a `ca`
  profile whose CA did not sign the host's certificate (or the certificate
  does not name the endpoint's host name);
- authentication failed: rotate the secret (`machinarchy secret rotate`) and
  update the profile revision.

### Rotating an SSH credential

1. `machinarchy secret rotate ID --expected-version N --value-stdin` adds a new secret version.
2. Change the password or key on the hosts.
3. `machinarchy access rotate NAME` pins the access entry to the newest version and runs `hosts check` on one host (`--check-all`: every host bound to it). A failed check exits non-zero but keeps the change; roll back with `--version OLD`.
4. When nothing needs the old version, `machinarchy secret retire-version ID VERSION`. The server refuses the newest version and any version that a current access entry or an unfinished run still pins. Until retired, the old credential stays decryptable.

Both steps are owner-only and audited (`access.credential_rotated`, and `secret.version_retired` in the secret audit trail). Rotation is manual: there is no scheduled or automatic rotation.

### Host condition reasons

The `Ready` reason on a Host (`status.conditions`) comes from a fixed set in
`internal/hostaccess/access_checker.go`. Reasons never carry credentials or
fingerprints in the message.

A run that cannot connect to a Host asks for a check of it at once, at most
once a minute for each Host, so the reason does not wait for the next
scheduled check.

| Reason | Meaning | Operator action |
| --- | --- | --- |
| `SSHVerified` | SSH connected, the key matched, authentication worked | none |
| `ProbePending` | the Host or its spec just changed; no check of this version has reported yet | wait; if it stays, see `ProbeOverdue` |
| `ProbeOverdue` | no check result within twice the resync interval of when it was expected (for a `Ready` SSH Host, of when its next check was due): the probes are stopped, full or stuck | check the Control Manager and `machinarchy_dispatch_slots_in_use{class="probe"}`; raise `MACHINARCHY_HOST_PROBE_SLOTS` |
| `AccessProfileRequired`, `AccessProfileUnavailable`, `AccessProfileDisabled` | no profile, a missing profile or revision, or a disabled one | bind or enable a profile |
| `HostKeyTrusting` | `tofu` policy: pinning the keys seen on first contact | none |
| `HostKeyPendingApproval` | keys scanned, waiting for an owner | `hosts trust NAME` |
| `HostKeyChanged` | the host presents an untrusted key; nothing was sent | verify out of band, then `hosts trust NAME --replace` |
| `HostKeyNotTrusted` | `pinned` with no key, or a `ca` host certificate not signed by the CA | set the trusted key or fix the certificate |
| `HostKeyRejected` | the key check failed without a scan result to approve | rescan, then compare with `hosts trust` |
| `TargetNotAllowed` | the address policy refused the endpoint; the message names the setting | change that [network rule](settings.md#network-rules-for-ssh) or fix the endpoint |
| `ExecutorInstalled` | `Executor` condition: a run put the verified executor on the host (see [executor upload](execution.md#executor-upload)) | none |
| `ExecutorPlatformUnsupported`, `ExecutorCannotRun` | `Executor` condition: not Linux amd64/arm64, or the binary does not start; the host is inventory only | use a supported host |
| `ExecutorStateDirectoryNoExec`, `ExecutorStateDirectoryUnusable` | `Executor` condition: the state directory is mounted `noexec`, or is not an owner-only directory the login user can create (a symlink or sticky directory is refused) | set the profile's `execution.stateRoot` to a usable path, or fix the directory |
| `ExecutorToolMissing` | `Executor` condition: `sha256sum`, `gzip` or `mktemp` is missing | install them |
| `ExecutorProtocolUnsupported` | `Executor` condition: the installed executor speaks a protocol this controller does not | run matching controller and image versions |
| `RootExecutorPresent` | `RootExecutor` condition: the last privileged task reached the [root executor service](execution.md#privileged-tasks) | none |
| `RootExecutorMissing` | `RootExecutor` condition: the last privileged task found no service on the host | install it, then run `executor.probe` again |
| `RootExecutorDenied` | `RootExecutor` condition: the agent or login user may not use the service | add it to the `machinarchy-exec` group and restart its session or service |
| `AccessNotVerified` | initial state before the first check | none; wait for the first reconcile |
| `Reachable`, `ConfigurationPresent` | the host answered; its configuration is present (`Reachable` and `Configured` conditions) | none |
| `AuthenticationFailed` | SSH login refused | `machinarchy access rotate NAME`, or roll back with `--version OLD` |
| `ConnectionRefused`, `ConnectionTimedOut`, `HostNameNotResolved`, `ConnectionFailed` | nothing listening, no answer in time, the name is not in DNS, or another network error | check the port, the network path, or the spelling of the address |
| `ConnectorAtCapacity`, `AccessUnavailable` | the SSH capacity limit is full, or the endpoint is malformed | retry later, or fix the endpoint |
| `AgentGatewayDisabled`, `AgentNotEnrolled`, `AgentBindingUnavailable`, `AgentDisconnected`, `AgentConnected` | agent hosts only | see the agent runbook section |

**Stability promise (ADR-064).** Within a major version these reason names are
a public contract for scripts and dashboards: names are added, never renamed
or repurposed, and a name is removed only after one release in which this table
documents it as deprecated. The `message` text is not part of the contract.
`internal/hostaccess/reason_contract_test.go` fails CI on a rename.
`machinarchy hosts check NAME` (or `POST
/api/v1/managed/hosts/{id}/check`) runs the same verification once, on
demand, and returns the reason; it sends no command and trusts nothing.

`machinarchy_controlmanager_reconciles_total{outcome="retry"}` rising with a
growing `queue_depth` means many hosts are failing at once (network outage
or a broken credential).

## Agents

| Symptom | Check | Fix |
|---|---|---|
| Agent not listed after start | Agent log `controller rejected enrollment` (exit 78); gateway metric `registrations_total{outcome="rejected"}`. | The token is unknown, already used, expired, revoked, or bound to another hostname. Check `GET /api/v1/agents/enrollment-tokens`, then issue a new one. |
| `registrations_total{outcome="invalid"}` rising | Messages failed signature or schema checks. | A misconfigured or hostile client. Check what reaches the gRPC listener. |
| Agent listed but `connected: false`, `lease_renewals_total{outcome="clock"}` rising | The server logs `agent lease renewal refused` with `agent_id` and `sent_at`; compare the host's clock with the server's. | More than 2 minutes apart: fix time synchronisation; the agent goes on by itself. If both clocks are right, somebody sends captured renewals again: check that agents use TLS and client certificates. |
| Agent listed but `connected: false` | Lease expired: no renewals arrive. | Agent down or partitioned; on the agent host `machinarchy-agent --healthcheck` exits 1 with the expiry time. |
| Agent stops after a renewal with exit code 78; if restarted it is refused (`enrollment_rejected`), gateway metric `registrations_total{outcome="revoked"}` | An owner revoked it; revoked keys are never re-admitted. | Intended. The systemd unit does not restart on 78; under compose, stop the service. To re-admit the host, delete its state file (a new key is generated) and let it enrol again. |
| Invoke returns 503 | This process does not run the gateway, or the agent has no live lease. | Call a monolith/Control Manager; check `connected`. |
| Invoke returns 504 | The agent did not answer within the timeout. | Check the agent log for the operation ID; results that arrive later are ignored. |
| Result `rejected` / `capability_unavailable` | The agent does not offer that capability. | Only `runtime.info`, `system.facts` and opt-in `service.*` exist. |

## Agent commands are not delivered

**Alert: oldest queued command too old** (`machinarchy_agent_delivery_oldest_seconds`
above 150, the 30 s acknowledgement timeout times the 5-send cap). An agent with
a live lease has not taken its commands. Check that the agent's stream is open
(agent log), that `agent-gateway` is ready on the Control Managers, and
`agent_delivery_sends_total`: rising sends mean the agent receives but does not
acknowledge; no sends mean delivery itself is stuck. On PostgreSQL a lost
`LISTEN` connection (`database notification listener failed`) only adds up to
2 s. The log line `prepare agent command failed` names a command that cannot be
read or signed, for example because its secret cannot be decrypted: it is tried
again after 1 s, then after twice as long each time up to 30 s (`retry_in`), and
the commands behind it wait until it is sent or expires. Only a cancel goes
before it, and only with the database engine. Cancels that the agent does not
acknowledge hold the other commands back in the same way, each for up to 5 sends
of 30 s.

**Alert: undeliverable command** (any increase of
`machinarchy_agent_delivery_undeliverable_total`). A command was sent 5 times
without an acknowledgement and was given up; the commands behind it continue.
The target waits for a result and ends `Lost` (`no_result`) without one, so
check the host before running it again, then the agent log and version.

## Shutdown takes too long or is killed

The process logs `skipping runtime close because a background worker is still
running` when a worker outlived `MACHINARCHY_SHUTDOWN_TIMEOUT`. Running
commands are cancelled and their Operations end `Interrupted`. Make sure the
orchestrator grace period (`stop_grace_period`,
`terminationGracePeriodSeconds`) is longer than the shutdown timeout.

## A user cannot log in (429)

`429` with `Retry-After` on `/api/auth/login` means failed-login backoff, not
an outage. Check the audit trail (`GET /api/v1/audit/events?action=auth.login_throttled`):
it records which account and network.

- One network on one account (`limit` = `network`): someone (or a stale
  script) there keeps trying a wrong password. It clears by itself, and the
  account still signs in from other networks.
- One account everywhere (`limit` = `account`): more than
  `MACHINARCHY_LOGIN_ACCOUNT_MAX_FAILURES` wrong passwords came from several
  networks in the window. The owner waits until the window ends. If it repeats,
  block the sources in front of the server.
- A whole network: more than `MACHINARCHY_LOGIN_IP_MAX_FAILURES` failures from
  it in the window. Behind a proxy, check that `MACHINARCHY_TRUSTED_PROXIES` is
  set, or every client shares the proxy's address.
- An invitation answers 429: the same number of refused tokens came from that
  network. Accept it from another network, or wait until the window ends.

## Secrets and keys

- `decrypt` errors after a restart (secrets or Operations): `MACHINARCHY_ENCRYPTION_SECRET`
  or the key ID changed. Restore the previous secret, or list it in the
  keyring file, then `machinarchy secret rewrap --old-key-id OLD` until the
  result says `"done": true` ([rotating the root key](maintenance.md#rotating-the-root-key-drill)).
- Losing the encryption key makes stored credentials unrecoverable; keep it
  backed up with the database backups that need it.
- Rotating the agent gateway signing key: stage the next key, let agents pin
  both, then activate it ([rotating the controller
  signing key](agents.md#rotating-the-controller-signing-key)). An agent that pins only the old key rejects every command
  after activation.
- `MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE differs from the active signing
  key … and is ignored`: the key already lives in the Secret Store; remove the
  setting.
- `MACHINARCHY_KMS_PROVIDER=… is not available in this build`: only `local`
  (the built-in provider) exists so far.

## After restoring a backup

Follow [backup and restore](maintenance.md#backup-and-restore). Quick symptoms:

| Symptom | Cause | Action |
|---|---|---|
| `decrypt` errors on hosts or Operations | The key set does not match the backup | Restore the key set that was current when the backup was taken (keyring file), then rewrap. |
| `audit verify` valid but head or count is lower than recorded | Events written after the backup are gone | Compare with the last anchor or `audit export` archive; record the gap. |
| `database is locked` / readiness fails on SQLite | Two processes on one file, or a copy of the `.db` without its `-wal` | Run one controller; restore with `VACUUM INTO`, not a file copy. |
| Operations stuck `Running` | Their leases belong to processes that no longer exist | They end `Interrupted` within the target lease (`operations.targetLeaseSeconds`, default 2 minutes); detached targets are polled again. |

## Audit trail

`GET /api/v1/audit/verify` (owner) checks the hash chain. `valid: false`
means a stored event was changed or removed: preserve the database for
investigation and compare with the last recorded `headHash`.

To shrink the trail, an owner runs `machinarchy audit export --output FILE`, keeps the file, then `machinarchy audit prune --before-id N --archive FILE --confirm N` (ADR-061). Nothing is pruned automatically, events younger than 30 days are never removed, and the server cannot restore pruned events. `verify` after a prune reports the checkpoint it started from; record that hash with the archive. After restoring a database backup, an archive made after the backup is the only record of events pruned since.
