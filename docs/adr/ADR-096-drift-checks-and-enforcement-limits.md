# ADR-096: Drift checks run on a fixed interval, and enforcement is bounded per item, paused by windows and woken by few events

**Status:** Accepted 2026-12-22 (owner, roadmap 120.1). Proposed 2026-12-11 (roadmap 87.2). Records what shipped as vision F1–F3 and F5 (#109, #111, #113, #117; v0.19.0–v0.23.0) and the exact limits ADR-078 §4 left open.
**Date:** 2026-12-11
**Amended by:** [ADR-119](ADR-119-finished-work-is-deleted-after-a-set-age.md) (2026-12-24): §1: old checks are deleted
**Decides:** `docs/product/product-vision.md` D6 (about 500 Hosts, 15 minutes), as shipped
**Builds on:** ADR-078 (§1 modes, §3 standing approval, §4 bounds), ADR-074 (the controller decides), ADR-080 (offline Hosts), ADR-083 (one audit trail)

## Context

- ADR-078 §4 asks for a minimum interval, a back-off, flapping detection and maintenance windows, and leaves their numbers to F1–F3. The numbers lived in `docs/operator/observability.md`, the plan and the code, not in an ADR.
- F5 added event triggers that ADR-078 does not mention.

## Decision

### 1. Cadence (F1)

- `MACHINARCHY_DRIFT_CHECK_INTERVAL`: default 15 minutes, minimum 1 minute, `0` turns checks off; a value below the minimum stops the process at start. The default fits about 500 Hosts (D6).
- A check is an ordinary `config.observe` plan with no creator and the audit source `drift-check`. It changes nothing.
- The Control Manager steps once a minute, one key per workspace under its lease, and makes at most 20 checks per step. An assignment is due when its last recorded check is older than the interval, so a restart or a second replica repeats nothing. An assignment whose previous plan still runs is skipped.
- A check that cannot be planned (no Host, more than `maxTargets`, revision gone) is recorded as `refused` and retried only after the interval. Other failures are retried at the next step.
- Every check is a row of `config_reconciliations`.

### 2. Enforcement limits (F2, F3)

- One item on one Host is applied at most 3 times per assignment version. The wait before the next attempt is one interval after the first and two after the second. After the third the item is **suspended**, once, with a reason and time, until the assignment is edited or the item has been compliant for 8 intervals.
- An item that `requires` a held-back item is held too. Only a check no older than one interval is enforced, and each check at most once.
- A failed apply and drift that returns after a successful one are counted alike and not told apart.
- Without a valid standing approval the check is recorded as `held` and the assignment acts as `detect`. A revision with secret references is not enforced.

### 3. Windows and suppression (F3)

- A **window** is set ahead, covers the whole assignment, lasts at most 7 days and starts within a year. A **suppression** starts when set, lasts at most 30 days and covers the assignment or one Host. At most 20 pauses that have not ended per assignment; a reason of 1 to 200 characters is required.
- During a pause drift is still checked and reported; nothing is applied and no attempt is counted. Edits to the assignment do not end a pause.
- Anyone who may edit assignments may set or end one, because a pause only lowers what the controller does. Both are audited. Narrowed by ADR-131 §2 (159.7): whoever saved the assignment last needs the role where it acts too.
- Times are absolute UTC instants. There is no recurrence, time zone or per-item pause.

### 4. Event triggers (F5)

- An assignment is checked before its interval when it changed, or when a Host it matches enrolled its agent, renewed a lease that had run out (a reconnect), or had its facts change (including the first facts).
- An early check waits until 5 minutes after the previous one; any number of events in that time lead to one check. It counts against the same 20 checks per step, after those the interval makes due. With an interval of 5 minutes or less events change nothing.
- Label and group changes trigger nothing.

## Consequences

- At 15 minutes, 500 Hosts make about 2000 Host observations an hour, each a stored and audited plan. Lowering the interval needs a measurement (roadmap stage J5).
- The history row is written after the plan, not in its transaction: a failure in between leaves a plan with no row, and the assignment is checked again after the plan finishes.
- A check counts its attempts before the apply is stored, so an apply that fails to start (for example because the previous one still runs) uses one.
- No API or CLI shows attempt counts, and nobody is notified when a pause ends.
- An offline Host is not drift (ADR-080); agent-local convergence is in ADR-095.

## Alternatives considered

- **A per-assignment interval:** more control, more state to explain; one process-wide interval is enough for D6.
- **Re-apply until it works:** hides a rule that cannot be applied; the three-attempt bound makes it visible.
- **Recurring windows with time zones:** wanted by some, not built; absolute instants are simple and auditable.
- **Trigger on every label or group change:** noisy; the interval already catches it.
