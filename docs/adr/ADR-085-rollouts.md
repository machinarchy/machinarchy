# ADR-085: A config apply may be rolled out in batches that pause on failures

**Status:** Accepted 2026-12-10 (owner; roadmap 73.2). Proposed in roadmap 73.1. Implemented in roadmap 73.3–73.5.
**Date:** 2026-12-10
**Amended by:** [ADR-086](ADR-086-canary-health-gates.md) (2026-12-10): the first batch may have its own size
**Amended by:** [ADR-087](ADR-087-canary-stage-approval.md) (2026-12-10): a rollout may wait for approval after it has started
**Amended by:** [ADR-088](ADR-088-workflows.md) (2026-12-10): an assignment named by an apply step of an unfinished workflow run takes no other apply or rollout
**Decides:** `docs/product/product-vision.md` G1 (batches and stop conditions)
**Amends:** ADR-066 (one approval may cover Operations created later), ADR-078 §2 (a rollout leaves out a Host that changed instead of refusing the whole apply)
**Builds on:** ADR-073 (acting for a stored actor), ADR-074 (one engine), ADR-078 (plans and applies)

## Context

- An apply creates all its Operations at once, so a bad change reaches every Host before anyone can react.
- An apply is already several Operations: one for each distinct set of items and fingerprints, because an Operation has one input for all its targets. A batch therefore cannot be "one Operation".
- Approval (ADR-066) binds one stored Operation and expires. A rollout creates Operations over time and may sit paused.
- Vision principle 1: no parallel engine with its own lifecycle.

## Decision

### 1. A rollout is an apply released in batches

A rollout is requested with the apply: `batchSize` and `failureThreshold` are fields of that one request, not of the assignment or the Configuration. An apply without them behaves as today. A rollout changes nothing by itself: Hosts change only through `config.apply` Operations, run by the existing Operation controller.

| Setting | Meaning | Range |
|---|---|---|
| `batchSize` | Hosts released together | 1 to the number of Hosts to change; required |
| `failureThreshold` | Failed Hosts at which the rollout pauses | 1 to the number of Hosts to change; default 1 |

Both are counts, not percentages, and cannot be changed after creation.

### 2. Batches are fixed at creation

The Hosts the plan would change, in plan order, are cut into batches of `batchSize`. Each Host's batch number and its planned items with their fingerprints are stored when the rollout is created, so later batches do not depend on the plan's results still being retained. A Host that newly matches the rule is never added.

A batch is released by creating its Operations, grouped by items and fingerprints as today, in one transaction that also advances the rollout's batch number. The transaction succeeds only if that number and the state are unchanged, so a restart or a second replica cannot release a batch twice. The next batch is released only when every Operation of the previous one has finished.

Immediately before release, each Host of the batch is checked as an apply checks it today: it still matches the rule, its generation and Access Profile are as planned, and it gained no conflicting item. A Host that fails the check is sent nothing and counts as failed. The Hosts changed are always a subset of those shown, never others.

### 3. What counts as a failure

A Host has failed when its target ends in any state but `Succeeded`: item failures and skipped items, `stale_plan`, unreachable, timed out, expired, cancelled, interrupted or lost, and a Host refused by the check above. Only a Host that answered for every item without a failure counts as succeeded.

When failures reach `failureThreshold`, the rollout becomes `paused` with a reason. Operations already released are not cancelled; their results are still recorded. After the last batch there is nothing to hold back, so the rollout becomes `completed` and reports its failures.

### 4. States, pause, resume and abort

| State | Meaning | Leaves by |
|---|---|---|
| `pending_approval` | Waits for approval; nothing released | approve → `running`; reject or expiry → `aborted` |
| `running` | Releases batches | `completed`, `paused`, `aborted` |
| `paused` | Releases nothing | resume → `running`; `aborted` |
| `completed` | Every batch finished | final |
| `aborted` | Releases nothing more | final |

- Pause, resume and abort need `runs:execute`. Resume also needs the confirmation of protected environments, as starting does.
- Resume starts a new failure count: the rollout pauses again when `failureThreshold` more Hosts fail. Totals are kept.
- Abort does not cancel released Operations; cancel them as runs if needed.
- A rollout acts for whoever started or last resumed it. That principal is rebuilt from storage before each release (ADR-073).
- A rollout pauses, instead of releasing, when that principal can no longer run it, a Host is in a protected environment the stored confirmation does not name, or the approval below no longer holds.
- A rollout is aborted when its assignment changed or was deleted, since it can never match its plan again.
- An assignment has at most one rollout that is not `completed` or `aborted`, and takes no other apply while it has one.
- A rollout ends `aborted` 24 hours after creation, paused or not. Resume does not extend this. To continue, plan again: the new plan shows the Hosts as they are now.

### 5. Approval

Where the approval policy requires approval for a `config.apply` of all the rollout's Hosts, the rollout waits in `pending_approval`. Another user with `runs:approve` accepts or rejects it, once, within the approval TTL. The approval covers the plan hash, the batch membership, `batchSize` and `failureThreshold`, all immutable. The batches' Operations are then not held individually.

Before each release the approver must still hold `runs:approve`, and a policy that newly requires approval pauses an unapproved rollout. An approved rollout can be resumed without a new approval; the 24 hour lifetime bounds how old the approved state can be. Approval per stage is vision G3.

### 6. Enforce mode

Enforce applies are not batched. A rollout is refused for an assignment in `enforce` mode, because the next drift check would apply to the Hosts a paused or aborted rollout held back. Switching an assignment to `enforce` changes it and therefore aborts its rollout.

### 7. Schema, API and audit

- One additive migration, both dialects: `config_rollouts` (assignment, plan, state, reason, both settings, released batch, failure counts, acting actor, confirmed environments, approval record, expiry, version) and `config_rollout_hosts` (batch, order, planned items, state, error class, Operation).
- A released Operation is also linked in `config_apply_operations`. Reading the apply of a rolled-out plan covers all its batches, not only the latest set of Operations.
- API: `POST /config-plans/{id}/apply` takes an optional `rollout` object; `GET /config-rollouts/{id}` returns state, reason and per-batch and per-Host results; `POST /config-rollouts/{id}/pause`, `/resume`, `/abort`, `/approve`, `/reject`. The CLI mirrors them.
- Creation, approval, rejection, each batch release, pause (with reason), resume, abort and completion are chained audit events. Automatic ones name the controller as actor.

## Consequences

- A bad change stops after at most the batches needed to reach the threshold; Hosts already in a released batch are still changed.
- Rollouts of an `enforce` assignment are not possible. Stage a risky change in `detect`, then switch to `enforce`.
- One approval covers Operations created hours later. This is the main weakening of ADR-066.
- A rollout that cannot finish in 24 hours must be split by planning again.
- Canary and health gates (G2) and per-stage approval and rollback (G3) can add conditions to the release step without changing this model.

## Alternatives considered

- **Create every Operation up front, held:** needs a new held state in the Operation model and leaves stored Operations that may never run.
- **Settings on the assignment:** every apply of it would be batched, and changing the batch size would invalidate plans and approvals.
- **Percentage threshold:** ambiguous with small batches; a count says exactly how many Hosts may break.
- **Refuse the whole rollout when one Host changed:** one edit on a late Host would strand the rest after earlier batches already ran.
- **Batch enforce applies:** needs a rule for drift found while a rollout is paused; decide separately if needed.
- **Approve every batch:** that is G3, and unusable as the only choice for 100 Hosts in batches of 5.
