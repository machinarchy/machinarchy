# ADR-078: Each Config Assignment is in `detect` or `enforce` mode; `detect` is the default

**Status:** Proposed (roadmap 37.1). Nothing here is implemented.
**Date:** 2026-12-03
**Decides:** `docs/product-vision.md` D5 (enforcement modes)
**Builds on:** ADR-066 (approval), ADR-073 (acting for a stored actor), ADR-074 (one engine), ADR-076 (assignments)

## Context

- Observing a host is low risk; changing it without a person present is not.
- ADR-066 approval binds one Operation to its targets and arguments, and expires. An enforce loop acts later, repeatedly, with nobody waiting.
- Schedules already act without a person: authorization and approval are checked at each firing (ADR-073).

## Decision

### 1. Modes

| Mode | The controller | Changes hosts |
|---|---|---|
| `detect` (default) | Observes on an interval and on request, records drift per host and item | Only through an apply a person submits |
| `enforce` | As `detect`, then creates apply Operations for drifted items | Yes |

- The mode belongs to the assignment, not to the Configuration or the item.
- A manual plan and apply work in both modes.
- An assignment can be **suspended**: no observation and no apply, with a reason. Suspension is a flag, not a third mode.

### 2. Every change is a plan and an Operation

There is no apply path outside Operations. An enforce apply is built from the diff of a completed observation, carries its per-item fingerprints, and the executor refuses an item that changed since (`stale_plan`). Allow lists, the privileged task list of the host (ADR-075 §4), protected environments, target limits, audit, retention and export apply as for a person's apply.

### 3. Who enforcement acts for, and approval

- An `enforce` assignment records who last set it to enforce. Their permission is checked again before every apply, as for schedules. If it is gone, the assignment is suspended.
- Writing assignments in `detect` mode needs `inventory:write` and `runs:execute`. Setting `enforce`, or changing the revision, targets or `maxTargets` of an `enforce` assignment, needs `runs:execute` and passes the approval policy for the apply it allows.
- **Standing approval.** Where the policy requires approval, the change that turns on or alters enforcement is held until a second person with `runs:approve` accepts it. The approval is bound to the assignment revision, the Configuration revision's SHA-256 (ADR-077 §4), the target rule and `maxTargets`. Later enforce applies within those bounds are not held again. A Host that newly matches the rule is within the bounds only up to the approved `maxTargets`.
- Without a valid standing approval, an `enforce` assignment behaves as `detect` and says so in a condition. A change to the policy that newly requires approval has this effect.

### 4. Bounds

- At most one observation and one apply in progress per assignment and Host.
- A minimum observation interval, with a default and a range.
- After a failed apply, or drift that returns after a successful one, the controller backs off; after a small bounded number of attempts it stops enforcing that item on that Host and reports why. A person clears it. Exact limits, flapping detection and maintenance windows are vision phases F2 and F3.
- An unreachable Host is not drift. It is reported as unobserved, and queued applies expire; they are never replayed later (D10).

### 5. Defaults and delivery

Creating an assignment without a mode gives `detect`. Vision D1 stores the mode; `detect` observation arrives with F1 and `enforce` with F2. Until F2 a controller refuses `enforce` rather than storing a mode it does not honour.

## Consequences

- Adopting CM can start with no changes to hosts.
- Standing approval weakens ADR-066's one-approval-per-change rule: one acceptance covers later re-applies of the same content. This is the main point to accept or amend.
- Because targets follow facts and labels, `inventory:write` can bring a Host into an approved enforce assignment, up to `maxTargets` (the same exposure ADR-073 accepts).
- More state on assignments: mode, suspension, acting actor, approval record and per-host attempt counts.

## Alternatives considered

- **Always enforce:** simplest, but turns any mistake or manual hotfix into an immediate change on every target.
- **Mode per item:** finer, but the reviewer must read every item to know whether hosts will change.
- **Approve every enforce apply:** safest, and makes enforce useless where approval is on; operators would turn approval off.
- **No approval for enforce applies:** an easy way around ADR-066.
- **Bind standing approval to the exact Host list:** closes the label exposure, but any new Host would stop enforcement until re-approved. Can be added as a stricter option.
