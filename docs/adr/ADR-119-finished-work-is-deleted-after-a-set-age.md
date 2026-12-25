# ADR-119: Finished work is deleted after a set age

**Status:** Accepted 2026-12-24 (owner), as proposed. Proposed the same day (roadmap 109.1).
**Date:** 2026-12-24
**Decides:** how long finished runs, plans, drift checks, applies, rollouts and workflow runs are kept
**Amends:** ADR-022 (gives the Operation horizon it left open), ADR-066 (§1.5 and "Alternatives": finished Operations may be deleted), ADR-096 (§1: a check is a row only until its age is reached)
**Builds on:** ADR-061 (audit retention is separate), ADR-074 (leases), ADR-078, ADR-085, ADR-088, ADR-093

## Context

- Nothing deletes finished work. Only run output can be cleared (`MACHINARCHY_RUN_OUTPUT_RETENTION`, off by default).
- Drift checks are on by default, every 15 minutes. Each stores a plan, at least one Operation with a row per Host, and a row in `config_reconciliations`. A server nobody uses still grows.
- Measured with a seeded database (2026-12-24): 500 Hosts in 10 assignments of 50 Hosts and 5 items, one check per 15 minutes each, make 960 checks and 48,000 target rows a day. That is about **115 MB a day on PostgreSQL 16** and **135 MB on SQLite**, or 3.5 to 4 GB a month, without audit and outbox events. Deleting 1,920 such checks on PostgreSQL, 100 per transaction, took 0.9 s; the slowest batch took 40 ms. Deletion on SQLite was not measured.
- ADR-066 rejected deleting runs because audit events point to them. Drift checks came later and changed the amounts.
- No foreign key leads from a plan, rollout or workflow run to its Operations (`config_plan_operations`, `config_apply_operations`, `workflow_run_results`, `config_rollout_hosts`). Reading a plan or an apply whose Operation is gone fails today.
- A check does not record what it found. The findings are in the sealed output of its targets.

## Decision

### 1. Three ages

| Group | What is in it | Setting | Default |
|---|---|---|---|
| Quiet checks | Drift checks that ended with every item on every Host compliant, and refused checks | `MACHINARCHY_QUIET_CHECK_RETENTION` | 7 days |
| Runs | Finished Operations that belong to no plan, rollout or workflow run | `MACHINARCHY_RUN_RETENTION` | 1 year |
| Changes and findings | Applies, rollouts and workflow runs; plans a person asked for; drift checks that found drift or an error | `MACHINARCHY_CHANGE_RETENTION` | 1 year |

- `0` keeps a group for ever. The minimum is 24 hours, because a compliance report reads checks of the last 24 hours (ADR-093 §3).
- Age counts from the end of the work, not from its start.
- A finished check records `clean` or `found` in its own row, so the sweep opens no sealed output. A check from before the upgrade has no such mark and counts as `found`.

### 2. What is deleted, table by table

Things that belong together go in one transaction, so no plan points to a missing run.

| Table | Rule |
|---|---|
| `operations`, with `operation_targets`, `operation_approvals`, `operation_agent_commands` | with the group above |
| `config_plans`, with `config_plan_operations`, `config_apply_operations`, `config_plan_policy_results` | when the check, or the newest apply of the plan, reaches its age; its Operations go too |
| `config_reconciliations`, with `config_enforcements` | with its plan; a refused check has none |
| `config_rollouts`, with `config_rollout_hosts` | with its plan and Operations |
| `workflow_runs`, with `workflow_run_hosts`, `workflow_run_results`, `workflow_run_plans` | with its Operations and plans |
| `config_plan_history`, `config_apply_history` (deleted assignments) | as changes |
| `config_enforcement_attempts`, `config_local_runs`, `config_policy_decisions` | kept: they are bounded or needed by enforcement |
| `configuration_revisions`, `configuration_revision_history`, `workflow_versions`, `run_templates` | kept |
| `audit_events` | kept; only ADR-061 removes them |
| `outbox_events` | unchanged: 7 and 30 days (ADR-022) |

*(Added in 147.8: ended tokens are not work, but nothing deleted them either. API tokens go 90 days after they expired or were revoked, enrolment tokens 90 days after they expired; the age is fixed, and the hourly clean-up of sessions deletes them. A token that still works is never deleted. Until then the audit trail can say whose token it was when an ended one is used; after that such a use is refused without an event. `audit_events` keeps what was issued and revoked, so the deletion writes no event of its own.)*

### 3. What is never deleted

- Anything not finished, and anything a waiting approval points to.
- The latest check of each assignment, and the latest one that ended.
- The latest finished apply of each assignment, with its plan. *(Clarified after 109.4: an apply that was rejected, expired or cancelled before it started changed nothing and does not count.)*
- The latest ended run of each schedule.

### 4. What people see afterwards

- **Audit events** stay and keep the ID. The CLI and the web UI say "this run was deleted after its retention" when the ID is no longer there and the event is older than the age; they do not call it an error. *(Implementation, 109.4: IDs are random and the audit trail has no index by target, so the server cannot tell a deleted ID from one that never existed. The answer to both is "there is no such run; finished work is deleted after its retention".)*
- **A schedule's last run** is always there (§3).
- **`retryOf`** of a newer run keeps the old ID as text. Retrying a deleted run is refused as "there is no such run", as today for an unknown ID.
- **An idempotency key** lives as long as its Operation (ADR-072), so it can be used again after that.
- **A compliance report** does not change: it reads only the latest check.
- **Provenance** ("which change wrote this?") ends at the age of changes. The audit trail still names who applied what and when.

### 5. The sweep

- One sweeper per database, under a lease, in the Control Manager, every 10 minutes; at most 100 plans or runs per transaction, which also ends after 200 ms *(added in 109.4: how much belongs to a plan depends on its Hosts)*, with a pause between batches and a time limit per pass. What is left waits for the next pass.
- Each batch writes one audit event per workspace with the counts and the cutoff, in the same transaction, and counts in a metric. *(Implementation, 109.4: this said "each pass"; per batch, a stopped pass cannot delete without a record.)*
- It needs indexes on the end of work in both engines. `idx_operations_unswept` (migration 000052) does not serve: it leaves out runs whose output was swept.
- **First pass after the upgrade:** the backlog goes over many passes. The upgrade note says which data goes and how to set the ages before starting the new version.

### 6. Disk space

PostgreSQL reuses the space after autovacuum. SQLite keeps the file at its size and reuses free pages, so it stops growing but does not shrink. An owner who wants the space back stops the server and runs `VACUUM`; the server never does it, because it locks the database and needs as much free disk again. The maintenance page describes it.

## Consequences

- With the defaults, the 500 Hosts above level off at roughly 0.8 to 1 GB of quiet checks. This is calculated from the measurement; the implementation has to show it with a seeded database. *(Shown in 109.4 with an age of 2 days: 960 checks a day of 50 Hosts each stay at 394 MB on SQLite and between 245 and 339 MB on PostgreSQL from the third day on.)*
- An upgrade deletes data without anybody asking for it: quiet checks after 7 days, everything else after a year.
- A check that found something every time is kept for a year and grows as today. A broken item on many Hosts should be fixed or suppressed.
- Whoever needs longer evidence sets a longer age or exports runs first (`machinarchy run ID --export`).
- A backup still holds what was deleted until it expires itself.

## Alternatives considered

- **Off by default:** no surprise at the upgrade, but the servers that grow are those nobody looks at.
- **One age for everything:** simple, but 7 days loses changes people ask about, and a year keeps 40 GB of checks that found nothing.
- **Store a quiet check as one row, without plan and Operation:** saves the most, but a check would no longer be an ordinary plan (ADR-096 §1), and that rule keeps checks simple. It can follow if 7 days are still too much.
- **Partitions by time:** fast to drop, but times are text, and SQLite has none. Only if batches do not keep up.
- **An interactive "delete old runs":** rejected as in ADR-066 §1.5: retention is a setting, not a button that removes evidence.

## Owner decisions (2026-12-24)

1. The ages are 7 days for quiet checks, 1 year for runs and 1 year for changes and findings.
2. Quiet checks are deleted by default.
3. Runs and changes are deleted by default too, at 1 year.
4. Run output is cleared after 30 days on new databases only. An existing database keeps its setting and gets an upgrade note.
