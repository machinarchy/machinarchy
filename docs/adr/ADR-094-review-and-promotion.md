# ADR-094: CI records who reviewed a revision, and promotion moves an assignment to that revision through a plan

**Status:** Accepted 2026-12-11 (owner; roadmap 84.6). Proposed in roadmap 84.5. §4 (digests) implemented in roadmap 84.2, §5 (promotion and rollback) in 84.7, §1–§3 and §6 (review evidence) in 84.3.
**Date:** 2026-12-11
**Decides:** `docs/product/product-vision.md` H8 (review and promotion)
**Amends:** ADR-089 (§2: one more check), ADR-090 (§2: a revision may record a review; §3: when `ifChanged` publishes)
**Builds on:** ADR-076 (configurations and assignments), ADR-077 (document digest), ADR-078 (plans and applies), ADR-083 (one audit trail), ADR-092 (policy enforcement)

## Context

- H8 asks for change-review integration for the Git source, promotion of a revision from one environment to the next, rollback to a prior revision through a normal plan, and content-addressed revisions. Exit check: every promotion and rollback is a plan with an audit trail.
- Review happens in the Git host, and the server never contacts Git (ADR-090 §5). A revision records a commit but not who reviewed it.
- The owner chose that CI sends the review evidence when it publishes.
- A revision already stores the SHA-256 of its canonical document, but can only be named by number. Numbers differ between installations; digests do not.
- An assignment pins one revision to a target rule, so each environment can have its own assignment of the same Configuration. Moving one is `assignments update --revision N`, then a plan. The audit trail does not say whether that was a promotion or a rollback.

## Decision

### 1. A revision may record a review

A revision with a source (ADR-090 §2) may also have a **review**, set when it is created and never changed:

| Field | Value | Rule |
|---|---|---|
| `url` | where the review is, such as a pull request | `https` URL, at most 512 bytes, no user information, query or fragment |
| `approvers` | who approved it, as the Git host names them | 1 to 16 distinct names, each at most 128 bytes, no control characters |

```bash
machinarchy configs publish motd --file motd.yaml --git \
  --review-url https://git.example.com/ops/config/pull/42 \
  --reviewed-by alice --reviewed-by bob
```

`configs create` takes the same flags. Both are needed together, and only with `--git`. The CLI reads nothing from the Git host: the CI job passes the values.

The review is not part of the document or its digest. It is stored with the revision, returned by the API, shown by `configs show`, `configs revisions` and `trace`, kept as long as the source is, and added to the publish audit event (long values shortened there, as in ADR-090).

With `ifChanged`, a publish that carries a review is **not** skipped when the latest revision holds the same document without one: it adds a revision, so that the evidence is recorded.

A server from before this ADR would drop the review. The CLI fails, and says that a revision may have been published without it, when it sent a review and the answer has none.

### 2. The review is the publisher's statement

The server checks its form only. It cannot know that the URL exists, that those people approved anything, or that the approved change holds this document. Whoever may publish can invent a review; the revision and audit trail say who did.

### 3. A Config Policy can require a review

One check is added to the closed set of ADR-089 §2:

```yaml
mode: enforce
scope:
  environments: [production]
rules:
  - id: reviewed
    check: reviewed_revision
    minApprovers: 2        # default 1, at most 16
```

It is violated when the assignment's configuration revision has no review, or fewer approvers than `minApprovers`.

Nothing else changes: ADR-092 decides what is stopped, records every decision, and lets `policies test` try the rule first. So a revision without a review can still be published, assigned and planned; the plan shows the violation, and with `mode: enforce` the apply is refused. The rule applies to rollbacks too.

The server does not compare approvers with the publisher, because it cannot match Git host names to its users.

### 4. A revision can be named by its digest

Where the CLI and API take a revision number of a Configuration, they also take `sha256:` followed by the full 64 hexadecimal characters.

- It resolves within that one Configuration to the highest-numbered revision with that digest. Several can have it: the same document published again later.
- No revision with the digest is an error. Shortened digests are refused.
- The server computes the digest of the stored document before using a revision named this way, and refuses it if it differs.
- An assignment still pins the **number** it resolved to (ADR-076 rule 3), so a later publish of the same document moves nothing.

### 5. Promotion and rollback move an assignment and plan it

| Command | New revision of `NAME` |
|---|---|
| `machinarchy assignments promote NAME --from OTHER` | the revision `OTHER` pins now |
| `machinarchy assignments rollback NAME --to N\|sha256:…` | an earlier revision than `NAME` pins now |

The API is `POST /api/v1/managed/config-assignments/{id}/promote` and `/rollback`, each with the expected resource version.

- Each is one change of the assignment, with the same permissions, confirmations and approval rules as `assignments update` (ADR-078 §3), followed by a plan as `assignments plan` creates it. Nothing is applied: that is the usual `apply` of the shown plan.
- It is refused before anything changes if `OTHER` uses another Configuration, if the revision is already the pinned one, if `rollback` names a later one, or if a plan or apply of `NAME` is unfinished.
- If the plan still cannot be created, the move stands and the answer says so; `assignments plan` creates it.
- The move writes an audit event, `config_assignment.promoted` or `config_assignment.rolled_back`, in its transaction: both revision numbers, the new digest and, for a promotion, the source assignment and its resource version.

Environments have no stored order. "From one environment to the next" is the pair of assignments the operator names, and promotion does not require that `OTHER` was applied or is compliant.

`assignments update --revision` keeps working and is audited as an update.

### 6. Schema

One additive migration, both dialects (ADR-055): the review of a configuration revision, empty for none. Digest lookup, promotion and rollback need no new data.

## Consequences

- "Who reviewed what runs in production?" is answered from a revision, with any Git host and no new server credential or network path.
- A required review guards against skipping the process, not against someone who holds a publish credential and lies.
- A CI token cannot publish a document with secret references (ADR-090 §4), so its review is recorded only if an owner passes the flags.
- Enforcing `reviewed_revision` blocks every apply of a revision published before this, including a rollback to it. The way out is publishing the document again with a review, or a `report` revision of the policy.
- A server from before this ADR cannot read a policy revision with the new check; if it enforces, such a server that knows ADR-092 blocks every Host (ADR-092 §4).
- Promoting an `enforce` assignment lets the controller apply the new revision under ADR-078 §3, which may happen without anyone applying the shown plan.

## Alternatives considered

- **Documentation only:** branch protection and CI already review, but Machinarchy could not say who did, or require it.
- **The server asks the Git host:** verified evidence, but needs outbound access, a stored token and code per host, against ADR-090.
- **Approval of revisions inside Machinarchy:** verified, but repeats the pull request for teams that use Git.
- **A "require review" setting on assignments:** a second enforcement mechanism beside Config Policies, without their scope, versions, test or decision record.
- **A stored pipeline of environments:** automatic order and gates, but a new resource before anyone has asked for more than two named assignments.
- **Make the digest the revision's identity:** numbers give the order that rollback and history rely on.
