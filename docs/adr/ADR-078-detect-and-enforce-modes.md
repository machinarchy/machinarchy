# ADR-078: Each Config Assignment is in `detect` or `enforce` mode; `detect` is the default

**Status:** Accepted 2026-12-03 (owner; roadmap 37.4). Proposed in roadmap 37.1. Implemented; see the index row for releases.
**Date:** 2026-12-03
**Amended by:** [ADR-131](ADR-131-who-may-do-what.md) (2026-12-26, not built yet): §3, planning, applying and seeing the changes with a role in one environment
**Amended by:** [ADR-085](ADR-085-rollouts.md) (2026-12-10): a rollout leaves out a Host that changed instead of refusing the whole apply
**Amended by:** [ADR-133](ADR-133-hosts-are-prepared-from-machinarchy.md) (2026-12-26, not built yet): §2, scope lines may also come from an approved `hosts prepare`
**Decides:** `docs/product/product-vision.md` D5 (enforcement modes)
**Amends:** ADR-066 (one approval per change), ADR-075 §4.1 (host allow list by task name only)
**Departs from:** ADR-073 §6, which does not offer one approval for all firings
**Builds on:** ADR-073 (acting for a stored actor), ADR-074 (one engine), ADR-076 (assignments)

## Context

- Observing a host is low risk; changing it without a person present is not.
- ADR-066 approval binds one Operation to its targets and arguments, and expires. An enforce loop acts later, repeatedly, with nobody waiting.
- Schedules already act without a person: authorization is checked at each firing, and a firing that needs approval is held each time (ADR-073). Holding each enforce apply would make enforcement wait for a person, which is what it exists to avoid.
- Configuration tasks run as root through the root executor service. Its allow list (ADR-075 §4.1) names tasks, so allowing `config.apply` would let the controller write any file on the host.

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

There is no apply path outside Operations. An enforce apply is built from the diff of a completed observation, carries its per-item fingerprints, and the executor refuses an item that changed since (`stale_plan`). Allow lists, the host scope below, protected environments, target limits, audit, retention and export apply as for a person's apply.

**Host scope.** For `config.observe` and `config.apply`, an entry in the root service's allow list also names an item type and a target key prefix, for example `config.apply file /etc/myapp/`. The root service checks every item against these entries before its provider runs and refuses one outside them with `not_allowed`. No entry means no item. This is the host owner's limit on what any controller key can observe or change, in either mode.

### 3. Who enforcement acts for, and approval

| Action | Needs |
|---|---|
| Read assignments, drift and plan statuses | `inventory:read`, `operations:read` |
| Read per-item changes | `runs:execute`, as for run output (ADR-066 §2) |
| Create or change a `detect` assignment; plan on request | `inventory:write`, `runs:execute` |
| Submit an apply by hand | `runs:execute`, and the approval policy for that Operation |
| Set `enforce`, or change the revision, targets or `maxTargets` of an `enforce` assignment | `runs:execute`, and a standing approval where the policy requires one |

- Every assignment records who last created or changed it, as a schedule does (ADR-073 §5). That principal is rebuilt from storage before every Operation the assignment creates, observations included. Without `runs:execute` the assignment is suspended.
- Creating or changing an assignment confirms every protected environment its targets touch. The names are stored as a standing confirmation (ADR-073); an Operation that would touch another protected environment is refused.
- **Standing approval.** Where the policy requires approval for `config.apply`, the change that turns on or alters enforcement is held until an owner other than the acting principal, holding `runs:approve`, accepts it. The approval is bound to the assignment revision, the Configuration revision's SHA-256 (ADR-077 §4), the target rule and `maxTargets`. Later enforce applies within those bounds are not held again. A Host that newly matches the rule is within the bounds only up to the approved `maxTargets`.
- **Protected environments** are stricter: there the approval is bound to the exact Hosts it was shown. A Host that newly matches in a protected environment is observed, but not enforced until an owner approves the new list.
- Without a valid standing approval, an `enforce` assignment behaves as `detect` and says so in a condition. A change to the policy that newly requires approval has this effect.
- The Control Manager applies the approval policy and needs the same `MACHINARCHY_RUN_APPROVAL_*` settings as the API, as for schedules.

### 4. Bounds

- At most one observation and one apply in progress per assignment and Host.
- A minimum observation interval, with a default and a range.
- After a failed apply, or drift that returns after a successful one, the controller backs off; after a small bounded number of attempts it stops enforcing that item on that Host and reports why. A person clears it. Exact limits, flapping detection and maintenance windows are vision phases F2 and F3.
- An unreachable Host is not drift. It is reported as unobserved, and queued applies expire; they are never replayed later (D10).

### 5. Defaults and delivery

Creating an assignment without a mode gives `detect`. Vision D1 adds the mode field and accepts only `detect`; observation on an interval arrives with F1 and `enforce` with F2. Until F2 the controller refuses `enforce` rather than storing a mode it does not honour. The host scope arrives with the root executor service (roadmap Phase 46), before the first item type.

## Consequences

- Adopting CM can start with no changes to hosts.
- Standing approval weakens ADR-066's one-approval-per-change rule and goes further than ADR-073: one acceptance covers later re-applies of the same content. This is the main point to accept or amend.
- Outside protected environments, `inventory:write` can bring a Host into an approved enforce assignment by changing its labels, up to `maxTargets` (the exposure ADR-073 accepts for schedules).
- Host owners must list, per item type, where configuration may act. A host with no entries refuses every item.
- Observations show whether a managed path exists and its owner and mode, also for paths only root can list. Content never leaves the host (provider contract §2).
- More state on assignments: mode, suspension, acting actor, approval record and per-host attempt counts.

## Alternatives considered

- **Always enforce:** simplest, but turns any mistake or manual hotfix into an immediate change on every target.
- **Mode per item:** finer, but the reviewer must read every item to know whether hosts will change.
- **Approve every enforce apply:** safest, and makes enforce useless where approval is on; operators would turn approval off.
- **No approval for enforce applies:** an easy way around ADR-066.
- **Bind standing approval to the exact Host list everywhere:** closes the label exposure, but every new Host would wait for an owner. Adopted for protected environments only (§3).
