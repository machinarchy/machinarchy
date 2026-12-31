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

## Alerts

The alerts of the [Prometheus rules](observability.md#alerts), and where to go on.

| Alert | What it means | Do this first |
|---|---|---|
| `MachinarchyNotScraped` | Prometheus reads no metrics from any API process for 5 minutes. | Is the server up (`/healthz/live`)? If so, look at the targets page of Prometheus: address, `MACHINARCHY_METRICS_LISTEN_ADDR` (without it a production server does not serve `/metrics` and logs a warning at the start), firewall. A server that nobody asks anything since its start has no request metrics either: let a probe ask `/healthz/ready`. |
| `MachinarchyNotReady` | A process answers "not ready" for 5 minutes. | [Readiness is failing](#readiness-is-failing) |
| `MachinarchyRequestsFailing` | More than 1% of the API requests answer 5xx; a database that is away counts too (503). | [The API answers 500](#the-api-answers-500) |
| `MachinarchyReadsSlow` | A list or page takes over 250 ms (p95) for 10 minutes. | [The API is slow](#the-api-is-slow) |
| `MachinarchyRunsNotStarting` | A run has waited over 10 minutes. | [Operations stay Queued](#operations-stay-queued) |
| `MachinarchyEventsNotHandled` | No Control Manager handles changes. | Is one running and ready? Then as in [Operations stay Queued](#operations-stay-queued). |
| `MachinarchySlotWaitLong` | All slots of a kind of work are busy. | [Dispatcher classes](observability.md#dispatcher-classes) names the setting. |
| `MachinarchyQueueWaitLong` | A controller is slower than the changes. | [Controller queues](observability.md#controller-queues) names the setting. |
| `MachinarchyQueueDeep` | Over 1000 changes wait for a controller. | [Controller queues](observability.md#controller-queues). Normal for minutes after a start with a large fleet. |
| `MachinarchyApprovalsWaiting` | A run has waited an hour for an approval. | Ask somebody who may approve to look at the run. |
| `MachinarchySchedulesSuspended` | A schedule does not run any more. | Open the schedule: it says why it was suspended. Fix that, then enable it. |
| `MachinarchyBacklogUnknown` | A process cannot count in the database what waits. The alerts on runs, events, approvals and hosts are blind. | [Readiness is failing](#readiness-is-failing), part "database". |
| `MachinarchyPanic` | A bug. The one call, run or pass failed; the process goes on. | Look for `panicked` in the log. File it with the stack. |
| `MachinarchyHostKeyChanged` | A host shows an SSH key that is not trusted. | [Hosts never become Ready](#hosts-never-become-ready), part `HostKeyChanged`. Somebody may be in the middle. |
| `MachinarchyHostsUnreachable` | Hosts have not answered for 15 minutes. | [Hosts never become Ready](#hosts-never-become-ready) |
| `MachinarchyTargetsLost` | Nobody knows how a command on a host ended. | [A detached target is Lost](#a-detached-target-is-lost). Check the host before running it again. |
| `MachinarchyPollsUnreachable` | Hosts with running commands have not answered for 15 minutes. | The network to these hosts; later their targets end [Lost](#a-detached-target-is-lost). |
| `MachinarchyAgentCommandsLate` | A connected agent has not taken its commands for 150 seconds. | [Agent commands are not delivered](#agent-commands-are-not-delivered) |
| `MachinarchyAgentCommandGivenUp` | A command was sent 5 times without an answer. | [Agent commands are not delivered](#agent-commands-are-not-delivered) |
| `MachinarchyAgentMessagesInvalid` | Messages with a wrong signature or form: an agent set up wrongly, or a forgery. | [Agents](#agents) |
| `MachinarchyAgentRenewalsFailing` | The database does not answer when agents renew. They try again; after the lease they count as gone. | [Readiness is failing](#readiness-is-failing), part "database". |
| `MachinarchyAuditAnchorLate` | The newest audit events are not in the outside storage. | [Audit anchors fail](#audit-anchors-fail) |
| `MachinarchyAuditAnchorFailing` | Writing an anchor failed. | [Audit anchors fail](#audit-anchors-fail) |
| `MachinarchyGoroutinesRising` | A leak, perhaps. | [Take a dump and a profile](observability.md#leak-alerts-and-the-soak) before a restart. |
| `MachinarchyMemoryRising` | A leak, perhaps. | [Take a dump and a profile](observability.md#leak-alerts-and-the-soak) before a restart. |

## The process exits at startup

| Log message contains | Cause | Fix |
|---|---|---|
| `load configuration: ... MACHINARCHY_...` | A setting is missing or invalid; every wrong one has a line of its own. | Fix the named settings; secrets must come from the environment or `0600` files. |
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

`machinarchy_http_requests_total{status=~"5.."}` rises. The status says where to
look, and the `code` in the answer says it too:

| Status and code | Meaning | Do this |
|---|---|---|
| 503 `database_unavailable` | The server runs and cannot reach its database. The answer has `Retry-After`. | Look at the database and the network to it; [Readiness is failing](#readiness-is-failing) has the steps. The server connects again by itself. |
| 504 `timeout` | The request reached `MACHINARCHY_HTTP_REQUEST_TIMEOUT`, or one statement the limit in the database. | [The API is slow](#the-api-is-slow) |
| 500 `internal` | Something unexpected. Also a change during which the connection to the database broke: it may have been stored, so look before you repeat it. | Read on. |

Find the request in the API log by its `request_id` field; the entry with level
`ERROR` has the cause. Status 499 (`client_closed_request`) is no error: the
client left before the answer, and the log says so at level `INFO`.
`http request panicked` is a bug: only that request failed, and the log has
the stack under `stack`. File it with the log.

## The API is slow

`machinarchy:api_read_seconds:p95_10m` names the route.

1. One route only: a long list. Ask for smaller pages (`limit`).
2. Every route: the database. `machinarchy_db_connection_waits_total` rising
   means that requests wait for a connection
   (`MACHINARCHY_DATABASE_MAX_OPEN_CONNS`); otherwise look at the load and the
   slow queries of PostgreSQL, or at the disk under the SQLite file.
3. Compare with the CPU of the process. When it is busy, take a
   [profile](observability.md#profiling).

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
| `outcome_unknown` | What the controller stored of the run could not be decrypted or decoded, so it ended at its deadline plus 5 minutes. The log says `detached run cannot be read` with the run and the host, and `polls_total{outcome="unreadable"}` counts it. Check that no encryption key was removed too early |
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
| `host_name_not_resolved` | DNS does not know the host's name, as seen from the server: nothing ran, for a detached run and a privileged task too. Correct the address or the server's DNS. `hosts check` names it `HostNameNotResolved` |
| `connection_timed_out`, `connection_failed` | A command run could not connect (or upload the executor) before anything was sent: nothing ran. Also when the database was away for more than a minute while the run started: the server log then says `the database did not answer` |
| `authentication_failed`, `connection_refused`, `host_key_rejected`, `target_not_allowed` | A command run was refused at the connection; these have their own class before and during the launch. Nothing ran |
| `remote_execution_failed` | A command run lost its session during the launch, with a timeout or other error. The command may or may not have run |

## Privileged task errors

Target error classes of [privileged tasks](execution.md#privileged-tasks), the
same on SSH and agent hosts. Nothing was run unless stated.

| Error class | Cause and fix |
|---|---|
| `privileged_executor_missing` | The host has no root executor service |
| `privileged_executor_denied` | The agent or login user is not in `machinarchy-exec` |
| `task_not_allowed_on_host` | The host's `/etc/machinarchy/executor/allow` does not name the task. For a configuration, an owner runs `machinarchy hosts prepare --for NAME`, with `--access ENTRY` for hosts over SSH; for hosts with the agent it prints a command to paste there |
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

## Every error code

What the API, the CLI and the web UI say about each code (`explanation` in the
API). The tables above have more detail for operators. **unknown** means that
it may have run, in full or in part. After several tries of a run
(`attempts`), the code is the last try's, so "no" is then shown as "unknown".

<!-- Generated from internal/domain/resource/explanation_catalogue.go by `go test ./internal/domain/resource -run TestRunbook -update`. Do not edit. -->
| Error class | Did it run? | What happened | Next step |
|---|---|---|---|
| `access_profile_unavailable` | no | The host's access entry cannot be used. It was deleted or turned off after the run was started. | See which access entry the host uses, and give it one that works. |
| `agent_command_undelivered` | no | The command never reached the agent. The agent was not connected before the command expired. | Check that the machine is on and its agent is running. |
| `agent_gateway_unavailable` | no | This server does not talk to agents. Its agent gateway is turned off. | Ask whoever runs the server to turn the agent gateway on. |
| `agent_installed` | no | The host has the agent, so it is prepared another way. The agent's own installer sets up the root service. | Run the agent's install.sh --privileged on the host. |
| `agent_not_bound` | no | No agent belongs to this host. It was never installed, or its access was taken away. | Install the agent on the host. |
| `agent_restarted_during_execution` | unknown | The agent restarted while the task was going on. The agent cannot tell how the task ended. | Look at the host before you run it again. |
| `agent_shutdown` | unknown | The agent was stopped while it had this task. Someone stopped the agent, or the machine shut down. | Look at the host before you run it again. |
| `agent_version_unsupported` | no | The host's agent is too old for this task. The task needs a newer release of the agent. | Upgrade the agent on the host, then run it again. |
| `allow_list_changed` | no | The host's allow list changed after it was shown. Somebody edited /etc/machinarchy/executor/allow, or another run prepared the host. Nothing was written. | Start hosts prepare again: it reads the list anew. |
| `allow_list_changed_late` | unknown | The host's allow list changed while the host was being prepared. The list is as somebody left it. The program, the key and the units of the root service were already replaced, or the service was already taken away. | Look at the host, then start hosts prepare again: it reads the list anew and completes the change. |
| `allow_list_unreadable` | no | The host's allow list cannot be read. The sign-in user may not read /etc/machinarchy/executor/allow, or it is not a plain text file of at most 48 KiB that belongs to root and that nobody else can write. | Correct the file as root on the host, for example with chmod 0644, then try again. |
| `approval_missing` | no | Nobody approved this run. It changes the host as root, so a second person has to agree. | Start it again and ask another owner to approve it. |
| `assignment_superseded` | unknown | The host got another agent before the command was done. The command belonged to the agent that was replaced. | Look at the host before you run it again. |
| `audit_failed` | no | The server could not write to its audit trail. This is only done when it can be recorded. | Ask whoever runs the server to check its database, then run it again. |
| `audit_unavailable` | no | The server could not write to its audit trail. A secret is only used when its use can be recorded. | Ask whoever runs the server to check its database, then run it again. |
| `authentication_failed` | no | The host refused the sign-in. The user name is wrong, or the host does not accept this key or password. | Check the user, and that the key is installed for it, then test it. |
| `bad_signature` | no | The host's root service did not trust the request. It does not know the server's current key. | Put the server's current key into the service's trusted-keys, then run it again. |
| `busy` | no | The host is still busy with another request for this run. Only one at a time is allowed. | Look at the run, and try again when it is over. |
| `cancelled` | unknown | It was cancelled. Someone cancelled the run. A command that had started was told to stop, so it may have run in part. | Look at the host before you run it again. |
| `capability_unavailable` | no | The agent does not offer this task. The task is turned off there, or the agent is too old. | See what the host's agent is, then choose another task or upgrade it. |
| `catalog_stale` | no | The agent already has this configuration or a newer one. An older copy arrived late. | Nothing needs to be done. See what the host has. |
| `catalog_unusable` | no | The agent cannot use this configuration by itself. It holds something only the server can give, such as a secret. | See which configuration it is, and leave its checks to the server. |
| `clock_skew` | no | The host's clock is behind the server's. The request looks as if it comes from the future. | Correct the time on the host (NTP), then run it again. |
| `connection_failed` | no | The server could not connect to the host. The network broke before the sign-in, or something other than SSH answers there. | Test the connection to see which it is. |
| `connection_refused` | no | The host refused the connection. Nothing accepts SSH at that address and port. | Check that SSH is running there and the port is right, then test it. |
| `connection_timed_out` | no | The host did not answer in time. The host is off, the address is wrong, or a firewall drops the connection. | Check the address and the firewall, then test it. |
| `connector_at_capacity` | no | The server had no free SSH connection. Too many hosts were being worked on at once. | Wait a little, then run it again on the hosts that failed. |
| `detached_disabled_by_profile` | no | The host's access entry does not allow runs that go on by themselves. Its supervisor is set to attached. | See which access entry the host uses, or run it with a --timeout of 15 minutes or less. |
| `detached_unsupported` | no | This server cannot start runs that go on by themselves. It has no builds of the helper program (MACHINARCHY_EXECUTOR_DIR is not set). | Ask whoever runs the server to set MACHINARCHY_EXECUTOR_DIR, then run it again. |
| `dispatch_lost` | unknown | The server lost track of this host. The part of the server that ran it crashed or lost its database. | Look at the host before you run it again. |
| `execution_denied` | no | This server does not allow running this. Running commands is off, or the program is not on the server's list. | Ask whoever runs the server to allow it, then run it again. |
| `execution_failed` | yes | The task ran and failed. The host reported an error. What the task did before it stays. | Read the output, then look at the host. |
| `executor_bad_signature` | no | The helper program on the host did not trust the request. It does not know the server's current key. | Check that server and host belong together and run matching releases. |
| `executor_busy` | no | The host is still busy with another request for this run. Only one at a time is allowed. | Look at the run, and try again when it is over. |
| `executor_checksum_mismatch` | no | The helper program on the host is not the one the server sent. It was damaged on the way, or changed on the host. | Check the host for tampering before you run it again. |
| `executor_clock_skew` | no | The host's clock is behind the server's. The request looks as if it comes from the future. | Correct the time on the host (NTP), then run it again. |
| `executor_expired` | no | The request was too old when it reached the host. The host's clock is wrong, or the network was very slow. | Correct the time on the host (NTP), then run it again. |
| `executor_install_failed` | no | The helper program could not be put on the host. The disk is full, the user may not write there, or gzip or sha256sum is missing. | Look at the host's Executor condition, and correct what it names. |
| `executor_invalid_request` | no | The helper program on the host could not read the request. The two may be from different releases. | Check that server and host run matching releases, then report it. |
| `executor_no_reply` | unknown | The host ended the connection without an answer. The connection or the helper program broke off. | Test the connection, then look at the host before you run it again. |
| `executor_replayed` | no | The host had already seen this request. The same request arrived twice, or the host's clock is wrong. This copy was not run. | Look at the host, and check its clock. |
| `executor_unavailable` | no | The helper program that starts commands is not available. The server has no builds of it (MACHINARCHY_EXECUTOR_DIR is not set), or it cannot use its directory on the host. | Ask whoever runs the server to set MACHINARCHY_EXECUTOR_DIR; if it is set, look at the host's Executor condition. |
| `executor_unknown_task` | no | The helper program on the host does not know this task. It is from an older release than the server. | Check that server and host run matching releases, then report it. |
| `executor_unsupported` | no | The helper program cannot run on this host. It needs Linux on amd64 or arm64 and a few common tools. | Look at the host's Executor condition: it says what is missing. |
| `executor_unsupported_platform` | no | The helper program on the host cannot do this on the host's system. The task does not support this operating system. | See what the host runs, and choose another host or task. |
| `executor_unsupported_version` | no | The helper program on the host does not speak the server's language. The two are from releases too far apart. | Check that server and host run matching releases, then report it. |
| `executor_wrong_target` | no | The helper program on the host is set up as another host. The request names this host, and the machine there says it is another one. | Check that the address leads to the right machine. |
| `expired` | no | The request was too old when it reached the host. The host's clock is wrong, or the network was very slow. | Correct the time on the host (NTP), then run it again. |
| `expired_before_execution` | no | The command was too old when its turn came. The agent was busy or not connected, or the host's clock is wrong. | Run it again on the hosts that failed. |
| `facts_collection_failed` | yes | The host's details could not be read. The helper program ran, but the host did not give it what it needs. Nothing was changed. | Test the connection, then try again. |
| `facts_not_stored` | yes | The host's details were read, but not saved. The server could not write to its database. Nothing was changed on the host. | Run it again on the hosts that failed. |
| `failed` | unknown | The agent reported a failure without saying which. The agent sent no code. | Look at the host before you run it again. |
| `host_key_rejected` | no | The host's SSH key is not the one you trust. The host was reinstalled, or another machine answers at its address. | Ask whoever runs the host about the new key before you trust it. |
| `host_name_not_resolved` | no | No machine has this name in DNS. The address has a typing mistake, or the server uses another DNS. | Check the address, then test it. |
| `host_snapshot_stale` | no | The host was changed or removed after the run was started. A run only goes to the host as it was when you confirmed it. | Check the host, then start the run again. |
| `invalid_facts` | yes | The host's details came back in a form the server cannot use. The host's helper program may be from another release. Nothing was changed. | Check that server and host run matching releases, then report it. |
| `invalid_input` | no | The input is not valid for this task. A value is missing, or has the wrong form. | Look at what was sent, correct it and start a new run. |
| `invalid_request` | no | The host's root service could not read the request. The two may be from different releases. | Check that server and host run matching releases, then report it. |
| `invalid_result` | unknown | The host's answer does not match what was asked. The host's agent or helper program may be from another release. | Look at the host, and check that its release matches the server's. |
| `items_failed` | yes | Some items of the configuration failed. The other items were done and stay as they are. | See which items failed and why. |
| `items_skipped` | yes | Some items of the configuration were skipped. Something they need was not in place. | See what stopped them. |
| `launch_access_unavailable` | no | The host's access entry cannot be used. It was deleted or turned off after the run was started. | See which access entry the host uses, and give it one that works. |
| `launch_authentication_failed` | no | The host refused the sign-in. The user name is wrong, or the host does not accept this key or password. | Check the user, and that the key is installed for it, then test it. |
| `launch_connection_failed` | no | The server could not connect to the host. The network broke before the sign-in, or something other than SSH answers there. | Test the connection to see which it is. |
| `launch_connection_refused` | no | The host refused the connection. Nothing accepts SSH at that address and port. | Check that SSH is running there and the port is right, then test it. |
| `launch_connector_at_capacity` | no | The server had no free SSH connection. Too many hosts were being worked on at once. | Wait a little, then run it again on the hosts that failed. |
| `launch_failed` | no | The command never started on the host. The server tried three times and the host never showed it. | Test the connection, then run it again. |
| `launch_host_key_rejected` | no | The host's SSH key is not the one you trust. The host was reinstalled, or another machine answers at its address. | Ask whoever runs the host about the new key before you trust it. |
| `launch_invalid` | no | The command could not be sent as it is written. The program or an argument has a form the server refuses. | Look at the command, correct it and start a new run. |
| `launch_target_not_allowed` | no | This server's network rules do not allow that address or port. Whoever runs the server decides where it may connect. | See which rule refused it, then change the address or the rule. |
| `local_convergence_disabled` | no | The agent does not keep configurations by itself. This is off on the agent unless someone turns it on. | Turn it on in the agent's settings, or leave the checks to the server. |
| `login_user_changed` | no | The host's access entry changed after it was shown. The approval is for the sign-in user and the version of the access entry that were shown. Nothing was written. | Start hosts prepare again, and have it approved again. |
| `login_user_unknown` | no | The host's sign-in user does not exist there. The access entry names a user the host does not have. | Create the user, or correct the host's access entry. |
| `login_user_unsupported` | no | The host's sign-in name cannot be used for this. It has to be a plain lowercase Unix name. | Give the host an access entry with a plain user name. |
| `no_result` | unknown | The agent never answered. It got the command, then the machine or the agent stopped. | Look at the host before you run it again. |
| `not_an_agent_host` | no | This task needs an agent, and the host has none. The host is reached over SSH. | See how the host is reached, and choose hosts with an agent. |
| `operation_deadline_exceeded` | no | The run's time was over before this host's turn. Other hosts took too long, or the server was busy. | Run it again on the hosts that failed. |
| `outcome_unknown` | unknown | Nobody can say whether it ran. The connection or the agent stopped before the result came back. | Look at the host before you run it again. |
| `output_too_large` | yes | The task ran, but its output was too large to send. An agent sends a limited amount of output. | Ask for less output, for example with a filter, before you run it again. |
| `output_withheld` | yes | The task ran, but its output was not kept. The host's password or key is too long to be hidden in the output. | Look at the result on the host itself. |
| `prepare_failed` | unknown | Preparing the host stopped halfway. A step as root failed. Some files may already be there. | Correct what the output names, then prepare the host again. |
| `privileged_executor_denied` | no | The host's root service does not accept this user. The agent or sign-in user is not in the machinarchy-exec group. | Add it to the group on the host, sign it in again, then run it again. |
| `privileged_executor_missing` | no | The host has no root service. Tasks that need root go through it, and it is not installed. | Ask an owner to install it: machinarchy hosts prepare --for ASSIGNMENT --access ENTRY (for a host with the agent leave --access out: it prints a command to paste there). |
| `privileged_reply_lost` | unknown | The host's root service did not answer. The task was handed over, and no result came back. | Look at the host before you run it again. |
| `queue_full` | no | The agent had too much to do. It refused the command because its line was full. | Run it again on the hosts that failed. |
| `rejected` | no | The agent refused the task without saying why. The agent sent no code. | Look at the host and its agent. |
| `remote_execution_failed` | unknown | The connection was lost while the command was starting or running. The host did not say how the command ended. | Look at the host before you run it again. |
| `replayed` | no | The host had already seen this request. The same request arrived twice, or the host's clock is wrong. This copy was not run. | Look at the host, and check its clock. |
| `runner_version_unsupported` | unknown | The server cannot read how the command is doing. The host's helper program is from another release than the server. | Look at the host before you run it again. |
| `secret_access_denied` | no | The task may not use one of its secrets. The secret is not shared with this configuration or host. | See which configuration asks for it, then ask an owner to correct it. |
| `secret_unavailable` | no | One of the task's secrets could not be read. The secret or its version was deleted, or the server lacks its key. | See which secrets exist, and correct the one the configuration names. |
| `stale_assignment` | unknown | The answer came from an agent that no longer belongs to this host. The agent was replaced or its access was taken away, so its answer was not used. | Look at the host before you run it again. |
| `state_missing` | unknown | The host no longer knows about this command. The files that follow it were removed from the host. | Look at the host before you run it again. |
| `sudo_unavailable` | no | The sign-in user cannot use sudo without a password. Preparing a host needs sudo -n for the user of the access entry. | Allow it on the host, or use another access entry with --access. |
| `supervisor_lost` | unknown | The host stopped following the command. The host restarted, ran out of memory, or someone stopped the unit. | Look at the host before you run it again. |
| `systemd_unavailable` | no | The host does not use systemd. The root service is installed as a systemd unit. | Choose a host that uses systemd. |
| `target_not_allowed` | no | This server's network rules do not allow that address or port. Whoever runs the server decides where it may connect. | See which rule refused it, then change the address or the rule. |
| `task_not_allowed_on_host` | no | The host does not allow this task. Its list /etc/machinarchy/executor/allow does not name it. | Ask an owner to add it: machinarchy hosts prepare --for ASSIGNMENT --access ENTRY (without an assignment, --allow TASK). For a host with the agent leave --access out: it prints a command to paste there. Then run it again. |
| `timed_out` | unknown | It took longer than its time limit and was stopped. It may have done all of its work, part of it or nothing. | Look at the host before you run it again. |
| `timeout` | unknown | It took longer than its time limit and was stopped. It may have done all of its work, part of it or nothing. | Look at the host, then run it again with a longer --timeout if it needs one. |
| `unavailable` | no | The host's root service could not start the task. Its directory or systemd did not work. | Look at the service on the host, then run it again. |
| `unknown_task` | no | The host's root service does not know this task. It is from an older release than the server. | Check that server and host run matching releases, then report it. |
| `unreachable` | unknown | The host could not be reached to ask how the command ended. The host or the network went away, or its address or key was changed during the run. | Test the connection, then look at the host before you run it again. |
| `unreachable_during_cancel` | unknown | The host could not be reached to stop the command. The command may still be running there. | Test the connection, then look at the host. |
| `unsupported_platform` | no | The host's root service cannot do this on the host's system. The task does not support this operating system. | See what the host runs, and choose another host or task. |
| `unsupported_version` | no | The host's root service does not speak the server's language. The two are from releases too far apart. | Check that server and host run matching releases, then report it. |
| `worker_panic` | unknown | The server hit a bug while this was going on. The server's log has the details. | Look at the host before you run it again, and report the bug with the log. |
| `worker_stopped` | unknown | The server stopped while this was going on. The server was restarted or shut down. It never repeats a command by itself. | Look at the host before you run it again. |
| `wrong_target` | no | The host's root service is set up as another host. The request names this host, and the machine there says it is another one. | Check that the address leads to the right machine. |
<!-- End of the generated table. -->

## A target is TimedOut or Failed

`GET /api/v1/managed/operations/{id}` (operator or owner) shows each target:

- `TimedOut` / `timeout`: the command exceeded `timeoutSeconds`.
- `Failed` with an exit code: the program ran and failed; read stdout/stderr.
- `Failed` / `connection_timed_out`, `connection_failed`, `host_name_not_resolved`, `authentication_failed`, `connection_refused`, `host_key_rejected`: SSH could not connect or log in; nothing ran.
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

A host reached through its agent follows the agent: `AgentDisconnected` ("cannot
connect") within about 20 seconds after its lease ended, and ready again seconds
after it is back. Check that the machine is on and the agent is running.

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
| `ExecutorToolMissing` | `Executor` condition: `sha256sum`, `gzip`, `mktemp`, `head`, `tail` or `wc` is missing | install them |
| `ExecutorProtocolUnsupported` | `Executor` condition: the installed executor speaks a protocol this controller does not | run matching controller and image versions |
| `RootExecutorPresent` | `RootExecutor` condition: the last privileged task reached the [root executor service](execution.md#privileged-tasks) | none |
| `RootExecutorMissing` | `RootExecutor` condition: the last privileged task found no service on the host | install it, then run `executor.probe` again |
| `RootExecutorDenied` | `RootExecutor` condition: the agent or login user may not use the service | add it to the `machinarchy-exec` group and restart its session or service |
| `AccessNotVerified` | initial state before the first check | none; wait for the first reconcile |
| `Reachable`, `ConfigurationPresent` | the host answered; its configuration is present (`Reachable` and `Configured` conditions) | none |
| `AuthenticationFailed` | SSH login refused | `machinarchy access rotate NAME`, or roll back with `--version OLD` |
| `ConnectionRefused`, `ConnectionTimedOut`, `HostNameNotResolved`, `ConnectionFailed` | nothing listening, no answer in time, the name is not in DNS, or another network error | check the port, the network path, or the spelling of the address |
| `HandshakeFailed`, `NotDialed` | said by the `Reachable` condition only: the port took the connection but SSH did not finish, or nothing was dialed (the credential could not be used, or no free place). Neither counts as silence for `--forget-after` | the SSH server's log on the host, or the access entry |
| `ConnectorAtCapacity`, `AccessUnavailable` | the SSH capacity limit is full, or the endpoint is malformed | retry later, or fix the endpoint |
| `AgentGatewayDisabled`, `AgentNotEnrolled`, `AgentBindingUnavailable`, `AgentClockWrong`, `AgentDisconnected`, `AgentOnTwoMachines`, `AgentConnected` | agent hosts only | see the agent runbook section |

**Stability promise (ADR-064).** Within a major version these reason names are
a public contract for scripts and dashboards: names are added, never renamed
or repurposed, and a name is removed only after one release in which this table
documents it as deprecated. The `message` text is not part of the contract.
`internal/hostaccess/reason_contract_test.go` fails CI on a rename.
`machinarchy hosts check NAME` (or `POST
/api/v1/managed/hosts/{id}/check`) runs the same verification once, on
demand, and returns the reason; it sends no command and trusts nothing.
It also lists its steps: `address` (the name was found), `port`, `hostKey`,
`login` and `executor`, each `ok`, `failed` or `notChecked`. It stops at the
first that fails, and that one names the next step. Three things to know:

- `executor` is not tested, because that needs a command. It shows what the
  last run on the host found, with the time (`lastKnownAt`), or `notChecked`
  when nothing has run there. It never makes a host "not ready".
- Before a key is trusted, a key scan up to 10 minutes old is used again; its
  steps then have a `lastKnownAt` too.
- `TargetNotAllowed` fails at `port` and leaves `address` as `notChecked`, so
  the answer does not tell whether a forbidden name exists. Agent hosts have no
  steps.

`machinarchy_controlmanager_reconciles_total{outcome="retry"}` rising with a
growing `queue_depth` means many hosts are failing at once (network outage
or a broken credential).

## Agents

| Symptom | Check | Fix |
|---|---|---|
| Agent not listed after start | Agent log `controller rejected enrollment` (exit 78); gateway metric `registrations_total{outcome="rejected"}`. | The token is unknown, already used, expired, revoked, or bound to another hostname. Check `GET /api/v1/agents/enrollment-tokens`, then issue a new one. |
| `registrations_total{outcome="invalid"}` rising | Messages failed signature or schema checks. | A misconfigured or hostile client. Check what reaches the gRPC listener. |
| Server logs `agent lease renewal refused: it was taken before`, `lease_renewals_total{outcome="repeated"}` | Look at `address` in the line. | An agent never sends a renewal twice: somebody sends a captured one again, or a proxy between retries requests. Check that agents use TLS and client certificates. |
| Server logs `agent renewed with a passed-over lease` | Look at `address` and `other_address` in the line. | Once can be a late request. Two machines you do not expect, or repeats, mean a copy of the state file: see the copied-agent section of the agent guide. |
| Host says `AgentClockWrong`, or agent listed but `connected: false` and `lease_renewals_total{outcome="clock"}` rising | The host's page and `hosts show` say how far its clock is off. The server logs `agent lease renewal refused` with `agent_id` and `sent_at`. | More than 2 minutes apart: fix time synchronisation; the agent goes on by itself. If both clocks are right, somebody sends captured renewals again: check that agents use TLS and client certificates. |
| Agent listed but `connected: false` | Lease expired: no renewals arrive. | Agent down or partitioned; on the agent host `machinarchy-agent --healthcheck` exits 1 with the expiry time. |
| Agent stops after a renewal with exit code 78; if restarted it is refused (`enrollment_rejected`), gateway metric `registrations_total{outcome="revoked"}` | An owner revoked it; revoked keys are never re-admitted. | Intended. The systemd unit does not restart on 78; under compose, stop the service. To re-admit the host, delete its state file (a new key is generated) and let it enrol again. |
| Host says `AgentOnTwoMachines`, runs are refused with `agent_on_two_machines`, audit has `agent.shared_identity` | Two machines use one agent identity: a cloned machine or a restored snapshot runs beside the original. The host's condition names the addresses. | [Switch off the wrong machine and run `hosts trust NAME`, or install the agent anew on the right one](agents.md#two-machines-with-one-identity). Switching the copy off alone does not end it. A restored server database or a rejoin with the same key does not cause it. |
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
running` when a worker outlived `MACHINARCHY_SHUTDOWN_TIMEOUT`, or when a
Control Manager worker did not stop within 2 seconds after its cancellation at
half that time. It then exits with code 1 and leaves the database open for that
worker until the process ends. Running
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

## An owner lost their second factor

In this order:

1. A recovery code works in place of a code from the app.
2. Another owner removes the second factor: in the web UI under **Settings**, **Members**, **Lost their phone**, or with `DELETE /api/v1/members/{id}/second-factor`. They need a [fresh code](settings.md#a-fresh-code-for-dangerous-changes) from their own app. Ask the person in a way that a thief of the password cannot answer. The person's sessions end, and their password alone is enough until they set up a new one.
3. When there is no other owner, run the server program on the server, with the settings of the server (its environment, or its flags after the name):

   ```bash
   docker compose run --rm --no-deps machinarchy reset-second-factor USERNAME
   ```

   With the binaries: `machinarchy-monolith reset-second-factor USERNAME`, or `machinarchy-api` where the parts run apart. The server may keep running. The command opens the database with the encryption secret, removes the second factor, ends the person's sessions and prints what it did. It exits 1 and changes nothing when the name is unknown.

Each is in the audit trail (`user.second_factor_removed`, with who did it), and the person is mailed when mail is set up.

`auth.second_factor_stopped` in the audit trail means that 10 wrong codes were entered for the account within 24 hours. Whoever did that knows the password or uses a session. Ask the person; if it was not them, let them change the password with a recovery code at hand, and end their sessions.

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

To shrink the trail, an owner runs `machinarchy audit export --output FILE`, keeps the file, then `machinarchy audit prune --before-id N --archive FILE --confirm N` (ADR-061). Nothing is pruned automatically, events younger than 30 days are never removed, and the server cannot restore pruned events. `verify` after a prune reports the checkpoint it started from; record that hash with the archive. The server goes on working during a prune. If it stops while it deletes, the prune still counts and the chain verifies; the Control Manager deletes the rest within an hour. Until then an export still holds those events, so make the archive for a next prune after that. After restoring a database backup, an archive made after the backup is the only record of events pruned since.

### Audit anchors fail

`machinarchy_audit_anchor_failures_total` counts every failed try,
`_audit_anchor_refused_total` those that the sink refused for good. Audited work
goes on, but with `MACHINARCHY_AUDIT_ANCHOR_REQUIRED=true` no `audit prune`.

- **Refused** (4xx): check the address, the token and what the sink accepts. The
  next try is 5 minutes later.
- **Failed otherwise**: the sink does not answer or answers 5xx, the file cannot
  be written, or the database did not answer. The log has the `error`.
- Nothing is lost: the next anchor covers all events until then. Afterwards, run
  `machinarchy audit verify --anchors FILE`
  ([audit anchors](observability.md#audit-anchors)).
