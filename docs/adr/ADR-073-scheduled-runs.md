# ADR-073: Scheduled runs

**Status:** Accepted 2026-12-03 (owner, as proposed; roadmap 32.2). Implemented so far: the schedule resource, its API, authorization, audit and migration (§1, §2, §4 checks on write, §5 permissions, roadmap 32.3). Firing (§3–§8, roadmap 32.4) and the CLI (§8, roadmap 32.5) are implemented too. Settled in 32.5: the CLI keeps hosts given by name or pattern as `hostIds`, and tags, groups and `all` as a rule. Details settled in 32.3: enabling checks the definition again and replaces the standing confirmation with the one in the request; the audit checksum leaves out arguments and capability input, which could be guessed from a hash; `time/tzdata` is Go's fallback, so a system time zone database, where present, takes precedence over the built-in one. Settled in 32.4: the last firing is stored in the schedules table of the same, still unreleased, migration 000010; suspending raises the schedule's revision, firing does not; the count of missed times stops at 1000; a run with no due time inside the deadline records the first missed time.
**Date:** 2026-12-03
**Amended by:** [ADR-081](ADR-081-operations-carry-tasks.md) (2026-12-04): §1
**Amended by:** [ADR-140](ADR-140-one-webhook-tells-the-team.md) (2027-01-01, not built yet): §7 and §8, a refusal, a suspension and a failed run also write a message
**Extends:** ADR-004 (command execution), ADR-011 (Operations), ADR-048 (leases), ADR-066 (approval), ADR-071 (groups), ADR-072 (retry)

## Context

- Every run today is submitted by a person or an API token. The only unattended submitter is the fact refresh, which reads and never changes a host (`internal/controlmanager/facts_refresh.go`).
- A submission checks `runs:execute`, the execution policy and allow list, the Access Profiles, protected environment confirmation and the approval policy, and snapshots the Hosts (`internal/service/managed_resources.go`). All of these can change after a schedule is written.
- Product-vision B9 asks for a schedule resource that creates Operations on a timetable, re-checks authorization and approval at each firing and has a missed-run policy. Exit: scheduled runs are audited and bounded; a revoked user's schedule stops firing.

## Decision

### 1. The schedule

A Schedule belongs to a workspace and has:

- `name` (unique in the workspace, immutable, the group name syntax of ADR-071), optional `description`, `revision`;
- `timetable`: `cron`, `timeZone`, `startingDeadlineSeconds`;
- exactly one of `run` or `capability`, as on submit;
- exactly one of `hostIds` or `targets` (a `TargetRule`), and `maxTargets` with `targets`;
- `confirmEnvironment`: protected environment names confirmed for this schedule;
- `enabled`, and the principal it runs as (user and, if one was used, API token);
- status: `nextFireAt`, `suspendedReason`, and the last firing (time, outcome, reason, Operation ID).

The run or capability, which may hold a secret in its arguments, is stored sealed and is covered by key rewrap. At most 100 schedules per workspace.

### 2. Timetable

- Five fields: minute, hour, day of month, month, day of week (0–6, Sunday is 0). Each accepts `*`, numbers, lists, ranges and `/step`. No names, `@` macros, seconds, `L`, `W` or `#`. If both day fields are restricted, a day matching either fires, as in Unix cron. A timetable that never occurs is refused.
- `timeZone` is an IANA name, default `UTC`. The time zone data is built into the binary (`time/tzdata`), so results do not depend on the image.
- A wall time skipped by a daylight saving change does not fire. A repeated wall time fires once, at its first occurrence.
- The selected minutes must be at least 5 apart, counted around the hour (`*/5` is the most frequent; `0,58` is refused).
- The parser is our own, pure and fuzzed; no new dependency.

### 3. Missed and overlapping runs

- A firing may start up to `startingDeadlineSeconds` (60 to 86400, default 300) after its time. Of all times that are due, only the latest is considered, and only inside the deadline. Earlier ones are **missed**: counted in one audit event, never run. So an outage causes at most one late run per schedule.
- If the previous Operation of the schedule is not finished (queued, running, cancelling or waiting for approval), the firing is **skipped** and recorded. There is no parallel or replace policy.
- After an enable or a timetable change, `nextFireAt` is the first time after now. Nothing is made up for.

### 4. Targets

- `hostIds`: the same Hosts every time. A Host that no longer exists or cannot be run on makes the firing fail as a whole.
- `targets`: the rule is resolved at each firing and **follows the current definition** of its groups, labels and facts (ADR-071). This is the point of scheduling over a rule, and it means anyone with `inventory:write` can change what a schedule reaches. `maxTargets` (1 to 200) is required: a rule matching more is refused for that firing, never truncated. Matching nothing is also refused.
- Each firing snapshots the Hosts and the current Access Profile revisions, as a submission does. There is no `targetsHash` per firing. Creating or changing a schedule may pass `expectTargetsHash` to bind it to a preview.

### 5. Authorization at each firing

- Reading schedules needs `operations:read`; the run's arguments and capability input are hidden without `runs:execute`, as for Operations. Create, change, enable, disable and delete need `runs:execute`.
- A schedule runs as the principal who last created, changed or enabled it. Whoever edits what will run becomes responsible for it. Disabling does not rebind.
- At each firing the Control Manager rebuilds that principal from storage: current membership role, and, if a token was used, that token not revoked and not expired, with the lesser of both roles. A rebuilt principal without `runs:execute` (member removed, demoted to reader, token revoked, expired or deleted) **suspends** the schedule. Nothing runs, and it stays suspended even if the access returns, until someone enables it again.
- The firing then goes through the normal submit path. Execution policy, allow list, target policy, profile and Host checks apply as they are at that moment.
- An API token therefore limits a schedule's life to the token's. A login session does not: the schedule survives logout and password change.

### 6. Approval and protected environments

- The approval policy is applied to each firing. A held firing is a normal `PendingApproval` Operation; the approver must be an owner other than the schedule's principal. Approving a schedule once for all its firings is not offered. Unapproved Operations expire after the usual TTL.
- The Control Manager must be given the same `MACHINARCHY_RUN_APPROVAL_*` settings as the API. A split deployment that sets them only on the API would fire without approval; the documentation says so, and the Control Manager logs the policy it applies at start.
- `confirmEnvironment` is a **standing confirmation**: creating or changing a schedule must confirm every protected environment its current targets touch, and the names are stored and used at each firing. A firing that touches a protected environment not in that list (a Host moved, or an environment protected later) is refused.

### 7. Firing, exactly once

- The Control Manager sweeps every 30 seconds under a lease (ADR-048; no lease on SQLite, which allows one manager).
- The Operation and the schedule's new status are written in one transaction, conditional on the schedule's `revision`, so a concurrent disable, change or delete wins.
- `operations` gains `schedule_id` and `scheduled_for` with a unique index on the pair. A second replica with an expired lease or a skewed clock therefore cannot create the same firing twice. The `Idempotency-Key` of ADR-072 is not used, so clients cannot collide with firings.
- A firing refused by a check (policy, targets, environment, profile) is recorded and the timetable moves on. A storage failure leaves `nextFireAt` unchanged, and the next sweep retries within the starting deadline.
- Delivery is at most once per scheduled time. A firing that was created but then interrupted is not repeated.
- `run.retry` and `detach` are allowed and stored with the schedule; the caller's statement that the program is safe to repeat covers every firing. ADR-072 limits are unchanged.

### 8. Audit, API and migration

- Audit events, in the same transaction as the change: schedule create, change, enable, disable, delete and suspend; refused, skipped and missed firings with a reason code. A fired Operation has the normal creation event with the schedule's principal as actor and `scheduler` as source. Events hold names, IDs, revisions and checksums, never arguments.
- `/api/v1/managed/schedules` (CRUD, enable, disable); Operations show `scheduleId` and `scheduledFor`. CLI: `machinarchy schedules`.
- Migration 000010: the schedules table and the two Operation columns, SQLite and PostgreSQL (now part of baseline 000017 (ADR-055)).

## Consequences

- Older builds refuse the upgraded database. Upgrade every replica before creating schedules.
- Commands now run with nobody watching. The controls are the execution policy (off by default), approval, `maxTargets`, no overlap and suspension.
- A role or token check happens just before the Operation is written, so a revocation in that instant can still let one firing through. An Operation already created is not cancelled by a later revocation.
- With one owner, a firing that needs approval can never be approved if that owner is its principal.
- Removing a member deletes their tokens; their schedules stay, suspended, until another user enables or deletes them.
- Not covered: notification of refused or suspended schedules (visible in the API, CLI, audit and a metric), pausing during maintenance windows, manual "run now".
- Added later (roadmap 132.14): `machinarchy schedules run NAME` tries a schedule's command now. It is an ordinary Operation by the caller, submitted through the Operations API with the schedule's task and rule; it carries no `scheduleId`, uses no stored confirmation and writes nothing to the schedule. There is no "run now" in the schedules API or the web UI.

## Alternatives considered

- **Pin the resolved Hosts at creation:** safer against inventory changes, but new Hosts of a group would be missed. `hostIds` gives this to those who want it.
- **A pinned `targetsHash` that refuses on change:** any added Host would stop the schedule.
- **No protected environments at all:** simplest and strictest, but maintenance of production is a main use. **This can be chosen at acceptance.**
- **Only login sessions may create schedules:** avoids token expiry stopping them, but excludes automation.
- **Interval instead of cron:** cannot say "03:00 on Sundays".
- **A cron library:** less code, but its daylight saving behaviour would become ours without a choice.
- **Run every missed time:** a burst of identical commands after an outage.
- **Idempotency key per firing:** no new columns, but the key space is shared with the user's own keys.
