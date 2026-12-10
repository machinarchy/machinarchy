# ADR-087: A rollout with a canary needs a second approval for the other Hosts

**Status:** Accepted 2026-12-10 (owner; roadmap 75.2). Proposed in roadmap 75.1. Implemented in roadmap 75.3.
**Date:** 2026-12-10
**Decides:** `docs/product/product-vision.md` G3, the approval part
**Amends:** ADR-085 §4 (a rollout may wait for approval after it has started) and §5 (one approval no longer covers a rollout with a canary), ADR-086 §1
**Builds on:** ADR-066 (approval policy), ADR-085 (rollouts), ADR-086 (canary and health gates)

## Context

- One approval covers a whole rollout, including batches released hours later (ADR-085 §5). ADR-085 names this as the main weakening of ADR-066.
- With a canary, the risk changes at one point: after the canary, the change goes from a few Hosts to all of them. The approver has seen no result when they approve.
- Approving every batch does not scale: 100 Hosts in batches of 5 would need 20 approvals.

## Decision

### 1. Two stages

A rollout that needs approval (ADR-085 §5) and has a `canarySize` has two stages, each with its own approval:

| Stage | Hosts | Approval is asked |
|---|---|---|
| 1 | The canary (batch 1) | When the rollout is created |
| 2 | All later batches | When the canary has succeeded and, if the rollout has a health gate, its gate has passed |

There is no new setting: whether there are two stages follows from the policy and `canarySize`, is decided when the rollout is created and does not change afterwards. A rollout without a canary has one approval, as before. A rollout that needs no approval has none, as before.

### 2. Waiting for the second approval

The rollout returns to `pending_approval` with a reason that says the canary finished. Nothing is sent while it waits. The change to this state is written under the same version check as a release, so no batch can be released beside it.

- **Approve** makes it `running` and releases batch 2.
- **Reject** aborts it. The canary Hosts stay changed.
- The request expires after the approval TTL, counted from when it started waiting, and the rollout is then `aborted`.
- The 24 hour lifetime of ADR-085 §4 is not extended and bounds both waits.
- **Abort** works as before.

A failed canary still aborts the rollout (ADR-086 §2), and a failed gate still pauses it (ADR-086 §4). The second approval is not asked until both have passed.

### 3. Who may approve

Both approvals need `runs:approve`. Neither may come from whoever started the rollout, and the second may not come from whoever last resumed it either. The same owner may give both.

The first approval covers the canary and its gate. Every later release and gate needs the second one, and its approver must still hold `runs:approve`. Resume never replaces a missing approval.

### 4. Schema, API and audit

- One additive migration, both dialects: whether the rollout has two stages, who created it, and the second approval record.
- `POST /config-rollouts/{id}/approve` and `/reject` decide the stage that is waiting. The request names the stage, so a decision meant for the canary cannot approve the other Hosts.
- `GET /config-rollouts/{id}` shows both stages with their approvals. The CLI mirrors this.
- Asking for the second approval, and approving or rejecting either stage, are chained audit events that name the stage.

### 5. Existing rollouts

A rollout created before the upgrade keeps its single approval.

## Consequences

- Someone has seen the canary's result before the change reaches the other Hosts.
- An approver must be available twice, the second time within the approval TTL of the canary finishing. Otherwise the rollout aborts and has to be planned again.
- A rollout without a canary is still covered by one approval.

## Alternatives considered

- **Approve every batch:** unusable for many Hosts.
- **An opt-in setting on the request:** whoever starts the rollout could leave out the check meant to control them.
- **Stage boundaries chosen per rollout:** more settings to validate and review, with no known need.
- **Pause after the canary and let resume continue:** resume needs only `runs:execute`, so it would not be an approval.
