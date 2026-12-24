# Upgrade notes

Changes that can break an existing installation or its scripts, by release, newest first. Each entry was checked against `CHANGELOG.md` (breaking changes) and `ChangeLogAI.md` (behaviour). Read the entries between your version and the target before upgrading. The general procedure (backup, stop old replicas, no downgrade) is in [upgrades and schema](maintenance.md#upgrades-and-schema).

| Release | Who is affected | What to do |
|---|---|---|
| next after 0.52.0 | Production installations where `MACHINARCHY_CORS_ALLOWED_ORIGINS` lists only `http://localhost` or loopback addresses and `MACHINARCHY_TRUSTED_PROXIES` is empty | The session cookie is now `auth_token` without `Secure` there, so browsers sign in once more. If others reach the server, for example through an HTTPS proxy, list its public origin **before** upgrading: the cookie then stays `Secure`. |
| next after 0.51.0 | Everyone with SSH Hosts | A `Ready` SSH Host is now checked every 10 minutes instead of every week, so each server logs about 137 more logins a day from Machinarchy; make an exception for that address in tools that report every login. A server whose settings still hold the old default gets one new settings revision at its first start (logged and audited); an interval that anybody ever chose stays. To go back, publish `reconciliation.sshHostCheckSeconds: 604800` and restart. See ADR-114. |
| next after 0.51.0 | Everyone who runs commands over SSH | The session of a command now sends a keepalive every 30 s (off before) and is closed when the server does not answer for 90–120 s; the target then fails as a lost connection and the command may still be running. If you had turned the keepalive off, publish `ssh.keepaliveSeconds: 0` again and restart: the old setting did not store it. See ADR-114. |
| next after 0.51.0 | Installations with a list in `ssh.allowedCIDRs` (`MACHINARCHY_SSH_ALLOWED_CIDRS`): Hosts with a **public** address outside the list (with `0.0.0.0/0` alone that is every public **IPv6** Host), and **private, loopback or link-local** Hosts that only a wider entry such as `0.0.0.0/0` opened | Before upgrading, publish a configuration (or, for a new database, set the variable) that lists every network Hosts live on: `0.0.0.0/0,::/0` for every public address, plus the private ranges themselves (such as `10.0.0.0/8`), or turn on `ssh.allowPrivate`. Affected Hosts show `TargetNotAllowed`; nothing is deleted. Production can no longer publish an empty list. |
| next after 0.51.0 | Installations that set `MACHINARCHY_METRICS_LISTEN_ADDR` (0.38.2 to 0.51.0) | That address lacked the metrics of agents, the Control Manager and the dispatcher, so their alerts could not fire. It serves them all again: expect new series, and check that those alerts are quiet for the right reason. |
| next after 0.51.0 | Installations where more than about 900 agents reach the agent gRPC listener from one address (NAT, or a proxy that hides client addresses), or with more than about 9000 agents | The listener now limits connections, 10000 in total and 1000 per address. Raise `MACHINARCHY_AGENT_GATEWAY_GRPC_MAX_CONNECTIONS` and `_PER_ADDRESS` before upgrading. |
| next after 0.51.0 | Scripts that call `POST /api/auth/logout` without a bearer token | Such a request now needs `Origin` (or `Sec-Fetch-Site: same-origin`), as other cookie requests do, and gets 403 without it. The web UI and the CLI need no change. |
| next after 0.49.1 | Scripts and CI jobs that use an API token limited to environments (`--env`) with a target rule (`--all`, `--group`, a selector) | The rule now resolves over the token's environments only. A run that was refused because the rule also reached another environment now **runs on the hosts of the listed environments**. A name of a hidden host in `--include` is reported as unknown. A repeated `Idempotency-Key` whose run the token cannot see answers "not found". Before upgrading, check that no job relies on the refusal to stop it. |
| next after 0.49.1 | Members who are operator in some environments only | Changing, enabling, disabling or deleting a saved schedule, and changing a configuration assignment, now also needs rights in every environment it acts in today, unless the member saved it last. When its targets cannot be worked out, only that member or someone with the role in the whole workspace can. Ask an owner or a workspace operator to make the change. Owners and workspace operators see no difference. |
| next after 0.49.1 | Assignments with `localConvergence` and `--local-window` above 4h or `--local-interval` above 2h | The longest offline window is now 4h (was 24h). Such an assignment still works, but each new catalog lasts at most 4h and re-applies at most every 2h, so an agent that stays offline stops applying it sooner. Any change to it (also in the web UI) is refused until both values fit: `machinarchy assignments update NAME --local-interval 1h --local-window 4h`. A catalog already on a Host keeps its old expiry. |
| next after 0.49.1 | Alerts, filters and exports on the audit trail that look for Access Profile deletions as `resource_host.updated` | A deleted Access Profile is now `access_profile.deleted` (target `access-profile`); `access_profile.created` and `access_profile.revised` are unchanged. Events written before this release keep the name `resource_host.updated` with `{"action":"tombstoned"}`, so a filter that covers history needs both. Environments now write `environment.created` and `environment.deleted`; a delete names how many member roles and token scopes went with it. |
| next after 0.48.0 | Runs, schedules and templates with a small `concurrency` that are detached (runs over 15 minutes, `--detach`, the web UI) | `concurrency` now limits hosts running at once, not only launches: a detached host counts until it is final, so such a run takes longer (`--concurrency 1` runs one host after the other). Runs without a number still work on all hosts together. Raise the number to get the old speed. Detached runs now accept up to 200. |
| next after 0.48.0 | Scripts that match `remote_execution_failed` on an attached run | A run that could not connect now has its own class (`connection_timed_out`, `connection_failed`, `authentication_failed`, `connection_refused`, `host_key_rejected`, `target_not_allowed`). `remote_execution_failed` stays for a session lost during the launch, when the command may have run. Match on the new names too. `--retry` and `--retry-failed` pick the same hosts. |
| 0.38.3 | Production installations that serve the agent gRPC listener and do not set `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` | The default is now `required`: agents without a client certificate (before 0.2.0, unsupported) and a proxy that terminates TLS in front of the listener are refused. Before upgrading, check `GET /api/v1/agents` shows `"clientCertificate": true` for every agent that is not revoked, or set `optional` until they do. See ADR-100. |
| 0.38.3 | Production installations with no `MACHINARCHY_SSH_ALLOWED_CIDRS` (the container image defaults to production) | The server refuses to start. Before upgrading, set it to the networks Hosts live on, or to `0.0.0.0/0` to keep reaching every public address as before. Private ranges still need `MACHINARCHY_SSH_ALLOW_PRIVATE` or a CIDR. See ADR-099. |
| 0.38.3 | Agents bound to a Host, enrolled with an earlier controller, on assignments with `localConvergence` | They keep the old Host ID and reject every signed catalog (`invalid_input`). Upgrading does not fix this: [re-enroll them](#re-enrolling-agents-after-0383). |
| 0.38.0 | Databases from a development build that still hold Operation data sealed without associated data | Run `secret rewrap` on 0.37 before upgrading. No release wrote that form; otherwise the server starts, logs how many values are unsealed, and reading them or rewrapping the key fails. |
| 0.38.0 | Everyone | Secrets are scoped to a workspace (migration `000045`); Operation data must be bound to its record. |
| 0.24.1 | Scripts that send the session cookie | Send `Origin` (or `Sec-Fetch-Site: same-origin`) on `POST`, `PUT`, `PATCH` and `DELETE`; behind a proxy that rewrites `Host`, list the public origin in `MACHINARCHY_CORS_ALLOWED_ORIGINS`. Bearer tokens are exempt. |
| 0.24.1 | Clients that post non-JSON bodies | A body that is not `application/json` gets 415 and is not read; unknown members and trailing values get 400. |
| 0.24.1 | Browser users in production | The session cookie is now `__Host-auth_token`; existing browser sessions end and users log in again. Scripts that send the cookie must use the new name. |
| 0.24.0 | A process with `MACHINARCHY_LOG_LEVEL` (or `--log-level`) set | It now overrides the stored `logging.level`. Unset it to change the level at runtime. |
| 0.19.0 | Everyone | Drift checks start by default, every `15m` (`MACHINARCHY_DRIFT_CHECK_INTERVAL`), for assignments that detect. Expect new reconciliation history and load on managed hosts after upgrading; see [observability](observability.md). |
| 0.13.0 | Scripts that read configuration targets | A `config.observe` or `config.apply` target with a `failed`, `not_run` or `unknown` item is `Failed` with `items_failed` and keeps its results; before it was `Succeeded`. |
| 0.12.0 | Log parsers and alerts | The dispatcher logs `dispatcher started` (renamed in the readability phases). |
| 0.8.0 | Everyone with an older database | `management_audit_events` is removed and the baseline is 000017; databases at an earlier version are refused and must be recreated. |
| 0.7.0 | Everyone with an older database | Baseline 16: recreate the database. |
| 0.6.0 | Agent deployments | Set `MACHINARCHY_AGENT_GATEWAY_ENABLED=true` to enable the gateway; the memory engine and per-agent NATS credential settings are refused. Baseline 15: recreate the database. |
| 0.5.0 | Everyone with an older database | Baseline 000014: recreate the database. SSH `system.facts` is no longer collected again after a restart. |
| 0.4.0 | API and schedule clients | Operation and schedule APIs use `task`, `concurrency` and `retry` and refuse unknown members. Baseline 000013: recreate the database. |
| 0.3.0 | Everyone with an older database | Databases from 0.2.7 or earlier are refused and must be recreated (delete the SQLite file, or drop and recreate the PostgreSQL database). |

## Settings that change behaviour when already set

- `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS`: a server that sets it holds large `service.control` runs for approval. Automation that expects them to start at once gets `PendingApproval` (CLI exit code 10). See [run approval](execution.md#run-approval).
- `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT`: before 0.38.3 (ADR-100) the default was `optional` everywhere; an installation that never set it now gets `required` in production. Set `optional` to keep the old behaviour; roll back the same way. See [agent client certificates](agents.md#agent-client-certificates).

## Re-enrolling agents after 0.38.3

Before 0.38.3 the controller gave a bound agent its own agent ID as its Host ID. The agent stores the Host ID at registration only; lease renewal does not carry it. A signed catalog names the managed Host, so such an agent rejects it and never converges on its own. Its other work is not affected. An affected agent has the same `identity.host_id` and `identity.agent_id` in its state file (`/var/lib/machinarchy-agent/state.json` by default).

For each affected Host, after the controller runs 0.38.3 or later:

1. Let running Operations on the Host finish, then stop the agent.
2. Revoke the old identity: `machinarchy hosts revoke-agent NAME`.
3. Issue a new token [bound to the Host](agents.md#enrolling-a-host) (`hostId`).
4. Delete the agent's state file, so it gets a new key: a revoked key is never re-admitted.
5. Put the token in the agent's enrollment token file, restore `MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE` if you removed it, and start the agent.

The controller then signs a new catalog for the new agent. Root execution settings on the Host (`host-id`, trusted keys) do not change.

## Database baseline

Releases 0.3.0 to 0.8.0 each moved the baseline and refused older databases. From 0.8.0 the baseline is `000017_baseline.up.sql` and later changes are numbered migrations applied in place (ADR-055), so no release since 0.8.0 asks for a recreated database. There is no downgrade.

## Not covered

Releases not listed contain no breaking change in `CHANGELOG.md`. Agent compatibility between controller and agent versions is not tabulated here.
