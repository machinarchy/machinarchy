# ADR-089: A Config Policy reports violations in a plan and blocks nothing

**Status:** Accepted 2026-12-10 (owner; roadmap 79.2). Proposed in roadmap 79.1. Implemented: the resource, its API and CLI (roadmap 79.3), and evaluation in plans (roadmap 79.4).
**Date:** 2026-12-10
**Amended by:** [ADR-092](ADR-092-config-policy-enforcement.md) (2026-12-11): §1: a revision may have a mode and a scope; §4: an enforcing revision blocks
**Amended by:** [ADR-094](ADR-094-review-and-promotion.md) (2026-12-11): §2: one more check
**Decides:** `docs/product/product-vision.md` H3 (policy checks)
**Amends:** ADR-076 (the word "policy" also names this resource, always as "Config Policy")
**Builds on:** ADR-076 (configurations and assignments), ADR-077 (strict documents), ADR-078 (plans), ADR-079 (secret references), ADR-083 (one audit trail)

## Context

- An operator can see what a plan will change, but not whether the change breaks a rule of the installation, such as "nothing manages `/etc/ssh`" or "no assignment reaches more than 20 Hosts".
- H3 asks for violations shown in the plan, with no enforcement. H6 later enforces the same policies, versions them and scopes them to Hosts and environments.
- ADR-076 avoided "policy" as another name for a Configuration because approval and allow lists already use the word. The vision calls this feature a policy.

## Decision

### 1. Name and resource

A **Config Policy** is a workspace resource: an immutable name (the rule of ADR-076 rule 1) and a list of immutable numbered **revisions**, each holding rules. Documents, messages and identifiers say "Config Policy", never "policy" alone, which keeps it apart from the approval and execution policies.

The latest revision of every Config Policy applies to every assignment of the workspace. There is no selector, mode or priority in this version.

### 2. Rules

A revision is a YAML or JSON document, read as strictly as a Configuration (ADR-077 §2):

```yaml
rules:
  - id: no-ssh-files
    check: forbidden_path
    paths: [/etc/ssh]
  - id: small-blast-radius
    check: max_targets
    limit: 20
```

`check` is one of a closed set. There are no expressions, patterns or user code.

| `check` | Parameter | Violated when | Reads |
|---|---|---|---|
| `forbidden_item_type` | `types` | an item has one of the types | item `type` |
| `forbidden_path` | `paths` | a `file` or `directory` item's path is one of the paths or is below it, whatever its `state` | item `spec.path` |
| `no_world_writable` | none | a `file` or `directory` item sets a mode that others may write | item `spec.mode` |
| `max_targets` | `limit` | the assignment's `maxTargets` is above the limit | assignment |
| `max_batch_size` | `limit` | the assignment's `maxBatchSize` is unset or above the limit | assignment |
| `no_enforce` | none | the assignment's mode is `enforce` | assignment |

Paths are compared by whole segments, so `/etc/ssh` covers `/etc/ssh/sshd_config` and not `/etc/sshd`. Rules read what is declared. They resolve no symbolic link, read no Host and never read secret values.

An unknown check, unknown field, missing or extra parameter or repeated rule `id` is refused on write.

### 3. Evaluation at plan time

Rules are evaluated when a plan is created, from the planned revision's document and the assignment as planned. Requested plans and drift checks are created by the same code, so both are evaluated. Enforce mode, rollouts and workflow steps use those stored plans and evaluate nothing themselves.

The result is stored with the plan, in the same transaction: each Config Policy revision that was evaluated, and each violation. A later change to a Config Policy does not change an existing plan.

A violation names the Config Policy (ID, name and revision), the rule `id`, the `check` and, for an item rule, the item `id`. It holds no value from the Configuration and no free text.

### 4. Detect only

A violation changes nothing else:

- The plan hash does not cover the result, so hashes of the same observations stay as they are today.
- Approval, apply, rollouts, workflows, enforce mode and agent-local convergence behave exactly as without Config Policies.
- No request is refused because of a violation.

If a stored revision cannot be read, for example after a downgrade, the plan is still created and lists that Config Policy as not evaluated. A database error fails the plan like any other.

### 5. API, CLI and access

- `/api/v1/managed/config-policies`: list, create, read, delete, and list, read and publish revisions. CLI: `machinarchy policies`.
- Reading needs `inventory:read`.
- Creating, publishing and deleting are **owner-only with a login session**, not an API token: H6 will let these rules stop changes, so the people they limit must not be able to edit them.
- Each write is a chained audit event in the same transaction (ADR-083).
- A plan view gains a `configPolicies` section for everyone who can read the plan: what was evaluated, and the violations. `machinarchy assignments plan` prints them. A plan made before this feature says it was not evaluated, which is different from having no violations.

### 6. Bounds

| What | Limit |
|---|---|
| Config Policies per workspace | 20 |
| Rules per revision | 20 |
| Values in `types` or `paths` | 32 |
| Violations stored per plan | 100; the plan also records the total |

### 7. Schema

One additive migration, both dialects (ADR-055): Config Policies, their revisions, and the result of a plan. The result is a record of its own, not a field of the stored plan, so that it stays outside the plan hash. Plans that exist at upgrade get none.

## Consequences

- A violating change can still be applied. Operators who need it stopped must wait for H6.
- Only plans show violations. Publishing a revision or saving an assignment says nothing.
- Every Config Policy applies everywhere, so a rule meant for production also reports on test assignments until H6 adds scope.
- The result is deleted with its plan, including when the assignment is deleted. Provenance (roadmap 78) does not keep it.
- H6 can add an enforcement mode and a scope to a revision without changing how revisions or violations are identified.

## Alternatives considered

- **Another word, such as "guardrail" or "check":** the vision and H6, H7 say "policy", and "check" already means a Host check and a health gate.
- **A rule language such as Rego or CEL:** no measured need (vision §3, principle 8; §6), and harder to explain a decision.
- **Rules inside a Configuration or assignment:** whoever writes the change would write its limits.
- **Evaluate when the plan is read:** no stored result, but an old plan would change its violations when a rule changes.
- **Put violations in the plan hash:** an approval would depend on rules that enforce nothing.
- **One unversioned rule list:** H6 requires versions, and adding them later would leave earlier results without one.
