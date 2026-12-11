# Upgrade notes

Changes that can break an existing installation or its scripts, by release, newest first. Each entry was checked against `CHANGELOG.md` (breaking changes) and `ChangeLogAI.md` (behaviour). Read the entries between your version and the target before upgrading. The general procedure (backup, stop old replicas, no downgrade) is in [upgrades and schema](maintenance.md#upgrades-and-schema).

| Release | Who is affected | What to do |
|---|---|---|
| Unreleased | Production installations that serve the agent gRPC listener and do not set `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` | The default is now `required`: agents without a client certificate (before 0.2.0, unsupported) and a proxy that terminates TLS in front of the listener are refused. Before upgrading, check `GET /api/v1/agents` shows `"clientCertificate": true` for every agent that is not revoked, or set `optional` until they do. See ADR-100. |
| Unreleased | Production installations with no `MACHINARCHY_SSH_ALLOWED_CIDRS` (the container image defaults to production) | The server refuses to start. Before upgrading, set it to the networks Hosts live on, or to `0.0.0.0/0` to keep reaching every public address as before. Private ranges still need `MACHINARCHY_SSH_ALLOW_PRIVATE` or a CIDR. See ADR-099. |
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
- `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT`: before the release that carries ADR-100 the default was `optional` everywhere; an installation that never set it now gets `required` in production. Set `optional` to keep the old behaviour; roll back the same way. See [agent client certificates](agents.md#agent-client-certificates).

## Database baseline

Releases 0.3.0 to 0.8.0 each moved the baseline and refused older databases. From 0.8.0 the baseline is `000017_baseline.up.sql` and later changes are numbered migrations applied in place (ADR-055), so no release since 0.8.0 asks for a recreated database. There is no downgrade.

## Not covered

Releases not listed contain no breaking change in `CHANGELOG.md`. Agent compatibility between controller and agent versions is not tabulated here.
