# ADR-084: Items may require other items; a failed dependency skips its dependents

**Status:** Accepted 2026-12-09 (owner, with the proposed answers to both open points; roadmap 56.2). Proposed in roadmap 56.1. Implemented; see the index row for releases.
**Date:** 2026-12-09
**Decides:** `docs/product/product-vision.md` E5 (dependencies)
**Amends:** ADR-077 §1 and §3 (document, versions), the provider contract §3–§5 and §8 (tasks, results, error classes, tests). ADR-076 §5 gains one sentence: a dependency is not a conflict.
**Builds on:** ADR-076 (items), ADR-077 (document), ADR-078 (modes), provider contract

## Context

- Today items run one at a time in document order and a failed item does not stop the others (ADR-077 §1, contract §3). Order is therefore an accident of how the file is written, and nothing says that a service item is pointless when its package failed.
- `user` items name a group that may be created by another item of the same revision; without ordering a new group needs a second apply (55.2 limitation).
- Operators need failures to explain their consequences: "skipped because `nginx-pkg` failed", not a second, unrelated error.

## Decision

1. **The field.** An item may hold `requires`: a list of `id`s of other items of the same revision. Nothing else changes in the document; `apiVersion` stays `machinarchy.io/config/v1` because adding an optional field keeps it (ADR-077 §3). An executor that does not know the field refuses the item as `unsupported_item`, so the controller pins an executor release that does.
2. **Bounds and checks on write.** At most 16 entries per item and 256 edges per revision. Each entry must name an existing item; self-reference and duplicates are refused. The controller refuses a revision with a cycle and reports the item ids on one cycle (bounded count), never values. The executor checks the same rules on the signed input and refuses the task as `invalid_input`.
3. **Order.** Items run in a topological order. Among items that are ready, the one earliest in the document goes first, so a document without `requires` runs exactly as today. Observation uses the same order; it never skips (see 5).
4. **Meaning.** `requires` means "apply after, and only if". It is not reversed for `absent` items: to remove a service before its package, the package item lists the service item in `requires`. The operator writes the edge in the direction the apply must run.
5. **Skipping.** In `config.apply`, an item whose dependency ended `failed`, `unknown`, `not_run` or `skipped` is not started. Its result has the new status `skipped`, error class `dependency_failed` and `blockedBy`: the ids of up to 16 direct dependencies that stopped it. A dependency that is `unchanged` or `changed` allows the item to run. When the task is cancelled or reaches its deadline, every unstarted item, with or without dependencies, stays `not_run` with that error; it is not `skipped`. `config.observe` never skips: a failed observation of one item does not hide the state of another.
6. **Plans.** A plan lists the edges. Items the apply input leaves out because they were compliant at plan time count as satisfied dependencies; they are not observed again, so a dependency that drifts between plan and apply is caught by the next plan, not by the dependent. The input of an apply carries `requires` only between the items it includes.
7. **Targets and reports.** A target fails when any item is `failed`, `not_run`, `unknown` or `skipped`; `skipped` is counted separately from `failed` (`items_skipped`) so the root cause stays the failure. API and CLI show `skipped` items with `blockedBy` and the class. Approvals cover `requires`, because it is part of the canonical document and its checksum (ADR-077 §4).
8. **Fingerprints** do not include `requires`; they describe the host, not the order.
9. **Scope limits.** Edges exist only inside one revision. There are no cross-configuration dependencies, no conditions, no "notify and restart" and no parallelism.

## Consequences

- Ordering is explicit and reviewable; existing documents behave as before.
- A failure stops only its dependents, which keeps ADR-077's "other items continue" for independent items.
- A new status and error class are protocol changes: the agent repository releases them first, and old executors refuse `requires`.
- A dependency that was compliant at plan time is not rechecked at apply (point 6). Enforce-mode drift loops (stage F) must not rely on apply to re-verify it.
- Removal order needs thought from the operator (point 4).

## Alternatives considered

- **Implicit ordering by type** (package, then file, then service): no new field, but wrong whenever a document needs another order, and silent.
- **Stop at the first failure:** simple, but hides independent state and contradicts ADR-077.
- **Mark dependents `not_run`:** no new status, but conflates "never started because of a failure" with cancellation and timeouts, which are retried differently.
- **Reverse edges automatically for `absent` items:** surprising, and ambiguous when an item list mixes states.
- **Cross-revision or cross-configuration references:** needs a revision resolution rule and breaks the pinned-revision guarantee (ADR-076 §3).
- **Notify and subscribe (restart a service when a file changes):** a different feature; decide separately if needed.

## Decided points

- `blockedBy` lists only the direct dependencies that stopped the item; the root failure is found by following the chain.
- A dependency that was compliant at plan time is not observed again at apply (point 6).
