# ADR-092: A Config Policy in enforce mode stops a violating apply before anything is sent

**Status:** Accepted 2026-12-11 (owner; roadmap 82.2). Proposed in roadmap 82.1. Implemented (roadmap 82.3–82.10), not released.
**Date:** 2026-12-11
**Decides:** `docs/product/product-vision.md` H6 (policy enforcement)
**Amends:** ADR-089 (§1: a revision may have a mode and a scope; §4: an enforcing revision blocks)
**Builds on:** ADR-078 (plans and applies), ADR-080 (offline agents and expired authority), ADR-083 (one audit trail), ADR-085 (rollouts), ADR-088 (workflows), ADR-089 (Config Policies)

## Context

- A Config Policy reports violations in a plan and blocks nothing (ADR-089).
- H6 asks for an enforcement mode, policy versions, Host and environment policies, and a test against current state. Exit check: a policy can be tested, then enforced, with every decision explainable.
- `config.apply` cannot be submitted as a run. The controller creates it for a manual apply, a rollout batch, a workflow apply step and enforce mode. Agents also apply on their own from signed catalogs.
- Revisions are already immutable and numbered, and only an owner with a login session writes them.

## Decision

### 1. A revision says whether it enforces, and where

```yaml
mode: enforce            # report (default) or enforce
scope:                   # absent: everywhere
  environments: [production]
  hosts: [db-1]
rules:
  - id: no-ssh-files
    check: forbidden_path
    paths: [/etc/ssh]
```

- `mode` and `scope` are part of the revision, so they are versioned, audited and owner-only like the rules. Turning enforcement on or off is publishing a revision.
- A revision without `mode` is `report`. Every revision that exists at upgrade therefore blocks nothing.
- A Host is in scope if its environment is listed in `environments` **or** it is listed in `hosts`. Each list holds at most 32 entries. A `scope` with both lists empty is refused.
- Names or IDs are accepted on write and stored as IDs, so renaming a Host does not move it out of scope. An ID that no longer exists matches nothing.
- A rule about items or the assignment is violated or not regardless of Hosts; the scope says for which Hosts that matters. In a plan, a policy is evaluated if a planned Host is in its scope.
- The checks stay the closed set of ADR-089 §2.

### 2. The latest revision at the time of the change decides

Enforcement evaluates the **latest** revision of each Config Policy against the assignment, its configuration revision and the Hosts about to be changed, as they are when the controller is about to create an Operation or sign a catalog. The result stored with the plan is a record of what the planner saw; it decides nothing.

So publishing an enforcing revision also stops plans made before it, and publishing a `report` revision releases them. The plan hash still does not cover any of it.

An item rule counts every item the configuration revision declares, including items that are compliant now.

### 3. What a violation stops

A Host is **blocked** when an enforcing revision whose scope holds it has a violation.

| Path | When a Host to be changed is blocked |
|---|---|
| Manual apply | The whole apply is refused (HTTP 409). Nothing is sent. |
| Approving a held `config.apply` | The approval is refused. The Operation waits until it is rejected or expires. |
| Starting, approving or resuming a rollout | Refused. |
| Releasing a rollout batch | The rollout pauses with the reason. No Host of that batch is sent anything. |
| Workflow apply step, and starting a run that has one | Starting is refused; a running run pauses before the step. |
| Enforce mode | Blocked Hosts are left out and observed only, using no attempt. Other Hosts are applied. |
| Agent-local convergence | No catalog is signed for a blocked Host, and a catalog it holds is withdrawn. |

Where a person named a set of Hosts, the whole set is refused, as ADR-078 never applies a different set than was shown. Enforce mode and catalogs choose Hosts themselves, so they skip only the blocked ones.

Not stopped:

- Planning, drift checks and health checks: they only observe.
- An Operation already queued or running when the revision is published.
- A catalog on an agent that does not receive the withdrawal: it runs until it expires, at most the assignment's local window.
- Runs, capabilities, `hosts prepare` and any change made outside Machinarchy. A Config Policy governs configuration applies only.

There is no per-apply override. An owner who wants the change publishes a revision in `report` mode or with another scope, which is audited.

### 4. When a revision cannot be evaluated

Enforcement fails closed.

- The mode is stored beside the document. A latest revision stored as enforcing that cannot be read, for example after a partial downgrade of the rules it may use, blocks every Host and says so.
- A database error while evaluating fails the request or the controller step; nothing is sent.
- An unreadable `report` revision stays as in ADR-089: listed as not evaluated.

A release from before this ADR does not enforce at all. Downgrading past it removes enforcement, and the release notes must say so.

### 5. Every decision is recorded

A **policy decision** is stored whenever at least one enforcing revision covered a Host about to be changed, whether it allowed or blocked:

- time, path (a row of §3), outcome (`allowed` or `blocked`);
- the assignment, plan and actor;
- each Config Policy revision evaluated;
- the Hosts, with the environment each was in, and which were blocked;
- the violations (as in ADR-089 §3: no value from the configuration, no free text).

An `allowed` decision is written in the same transaction as the Operations or catalog it allowed. A `blocked` decision is also a chained audit event (`config_policy.blocked`).

Controller steps repeat, so an identical decision (same assignment version, path, policy revisions, Hosts and outcome) is stored once. The latest 100 decisions of an assignment are kept; audit events follow audit retention.

Decisions are listed per assignment through the API and `machinarchy assignments decisions`, and a refusal message names the Config Policy, revision and rule. Reading needs `inventory:read`.

### 6. Testing a revision before publishing it

`POST /api/v1/managed/config-policy-tests`, `machinarchy policies test -f <file>`: the body is a revision document as it would be published.

It evaluates that document against every assignment as it is now: its configuration revision and the Hosts its target rule matches now. It returns, per assignment, the violations and the Hosts that would be blocked if the document were enforced, whatever its `mode`.

The test is read-only: it stores nothing, creates no plan or Operation and contacts no Host. It needs `inventory:read`. The answer lists at most 100 assignments and says how many more there are. Since 2026-12-24 a server runs at most 2 tests of one user and 4 in total at once and refuses one more with 429, because a test resolves the Hosts of every assignment.

Testing is not required before publishing.

### 7. Schema

One additive migration, both dialects (ADR-055): the mode of a Config Policy revision (default `report`) and the policy decisions. Scope is part of the stored document.

## Consequences

- Publishing an enforcing revision takes effect at once, including on rollouts and workflows in progress.
- A mistake in an enforcing revision can block every apply until an owner publishes another.
- Environment scope relies on inventory. Whoever may move a Host to another environment may move it out of a scoped policy; the decision record shows the environment used. A policy without scope cannot be escaped this way.
- A Config Policy is not a sandbox: whoever has `runs:execute` can still change a Host with a run.
- A revision published while an apply is being created may not be seen by it; the decision lists the revisions that were.

## Alternatives considered

- **Decide from the result stored with the plan:** a new rule would not stop an old plan.
- **A mode on the Config Policy, outside its revisions:** a change of enforcement would have no version.
- **Check again when an Operation is dispatched:** closes the queued-Operation gap, but puts policy into every dispatcher and can leave an apply half sent. Reconsider if the gap matters.
- **Drop blocked Hosts from a manual apply:** applies a different set than the one reviewed.
- **A per-apply override for owners:** a second approval system; publishing a revision does it with a record.
- **Require a passing test before enforcing:** the test is true only for the moment it ran.
- **Label selectors in the scope:** more ways to leave scope by editing inventory; environments and named Hosts cover H6.
