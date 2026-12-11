# ADR-086: A rollout may start with a canary batch and check health between batches

**Status:** Accepted 2026-12-10 (owner; roadmap 74.2). Proposed in roadmap 74.1. The canary (§2) and health gates (§3–§6) are implemented.
**Date:** 2026-12-10
**Amended by:** [ADR-087](ADR-087-canary-stage-approval.md) (2026-12-10): see its **Amends** line
**Decides:** `docs/product/product-vision.md` G2 (canary and health gates)
**Amends:** ADR-085 §2 (the first batch may have its own size), §3 (a failed canary aborts), §5 (approval also covers both new settings)
**Builds on:** ADR-085 (rollouts), ADR-078 (`config.observe`, plans and applies), ADR-074 (one engine)

## Context

- A rollout releases the next batch as soon as the previous one has finished and failures are below the threshold. Nothing makes the first batch small, and nothing looks at a Host again after its apply.
- An apply verifies each item right after changing it. A service that starts and dies seconds later still counts as succeeded.
- `config.observe` reads items without changing anything and runs on SSH and agent Hosts. `service.status` runs on agent Hosts only.
- Vision principle 4: no shell, no implicit execution.

## Decision

### 1. Two optional settings of the rollout request

Both are fields of the `rollout` object of the apply request, like `batchSize`. They are fixed when the rollout is created, and an approval covers them. A rollout without them behaves as in ADR-085.

| Setting | Meaning | Range |
|---|---|---|
| `canarySize` | Hosts in a first batch of their own | 1 to one less than the number of Hosts to change |
| `healthGate.delaySeconds` | Turns the gate on: how long to wait after a batch before checking it | 0 to 3600; default 60 |

A health gate is refused for a rollout with only one batch, because it would never run.

### 2. The canary must fully succeed

With `canarySize`, batch 1 is the first `canarySize` Hosts in plan order and the rest are cut by `batchSize`. As soon as any canary Host fails, as ADR-085 §3 defines failure, the rollout is `aborted` with a reason, whatever `failureThreshold` says and even if it is paused. It cannot be resumed: the change failed where it was tried first, so plan again.

### 3. What a health gate checks

The gate runs after every batch except the last, including the canary, and the next batch is released only after it passed.

1. It waits `delaySeconds` from the time the batch's results were all recorded.
2. It creates `config.observe` Operations for the Hosts of that batch that succeeded, with **every item of the planned revision** that applies to the Host, not only the items the rollout changed. A changed configuration file can break a service whose own item needed no change. Items in conflict with another assignment are left out, as in a plan.
3. It passes only if every checked Host answers and every item is `compliant`.

Everything else fails the gate: a `drifted`, `failed`, `not_run` or `unknown` item, a target that did not succeed, a Host that changed since the plan (generation or Access Profile), a batch with no succeeded Host, and **no result**. Results are due 20 minutes after the gate's Operations are created; a missing one then counts as failed. The `failureThreshold` does not apply to a gate.

A gate checks what the Configuration declares, such as a service being `running`. It does not probe an application. A configuration that declares nothing about a service learns nothing about it.

### 4. A failed gate pauses the rollout

The rollout becomes `paused`, with a reason naming the batch and the number of Hosts that failed. Apply results and failure counts of the Hosts do not change; gate results are recorded beside them.

- **Resume** runs the same gate again, with its delay. There is no way to skip a gate.
- **Abort** works as in ADR-085.
- **Pause** by a user does not cancel a running gate, but its result is discarded; resume checks again.

### 5. Authorization, bounds and audit

- No new permission: whoever may start the rollout sets the gate.
- Before creating the gate's Operations, the controller makes the checks it makes before a release: the stored actor may still run it, the approval still holds, the assignment is unchanged and protected environments are confirmed. If one cannot be verified, the rollout pauses and nothing is sent.
- The gate's Operations belong to the rollout and are covered by its approval; they are not held one by one.
- The gate state (batch, due times, Operations, per-Host result) is stored with the rollout and written under the same version check as a release, so a restart or second replica cannot run a gate twice or pass it twice. The controller does no remote I/O.
- The 24 hour lifetime of ADR-085 §4 includes every delay and gate. An expired rollout is aborted.
- Starting, passing and failing a gate are chained audit events.

### 6. Schema and API

One additive migration, both dialects. `GET /config-rollouts/{id}` shows the settings, and for each batch the gate's state (`waiting`, `checking`, `passed`, `failed`) and the Hosts that failed it. The CLI mirrors the settings and shows the gate state.

## Consequences

- With a canary and a gate, a bad change that shows up in the declared state reaches only the canary Hosts.
- A rollout takes longer: at least `delaySeconds` and one observation per batch, all within 24 hours.
- An item that drifts on its own, for reasons unrelated to the change, pauses the rollout.
- The last batch is not checked: there is nothing left to hold back. Drift detection reports it later.
- Per-stage approval and rollback (G3) are not decided here.

## Alternatives considered

- **`service.status` or another capability as the gate:** agent Hosts only, and needs its own settings for what to ask.
- **A command given with the rollout:** arbitrary execution on every Host under one approval, against principle 4.
- **An HTTP probe from the controller:** remote I/O in a controller and a new egress path.
- **Check only the changed items:** the apply already verified them, and it misses the broken dependent service.
- **Pause a failed canary and allow resume:** the next batch would start although the canary failed.
- **Count gate failures toward `failureThreshold`:** a threshold tolerates broken Hosts; a gate is meant to stop at the first sign.
