# ADR-033: Represent long-running imperative work as durable Operations

**Status:** Accepted as the working design baseline when Phase 9 was authorized. `Location` is sent since 2026-12-24 (roadmap 147.3); the paragraph on other `202` answers was added then.
**Date:** 2026-11-11
**Amended by:** [ADR-081](ADR-081-operations-carry-tasks.md) (2026-12-04): what an Operation stores

## Context

Remote execution outlives an HTTP request and can have uncertain outcomes after cancellation, timeout, or process failure. A `202` response must provide a monitor for ongoing work.

## Decision

Submit an Operation through a durable transaction that stores the Operation, pinned targets, audit event, and outbox notification. Return `202` with `Location` only after commit and queue eligibility. Control Manager workers independently claim and execute work; clients poll the Operation resource. Cancellation records a request and remains nonterminal until workers report final state. Use idempotency keys for duplicate submissions; do not automatically retry ambiguous commands.

`Location` is the path of the Operation, `/api/v1/managed/operations/{id}`, on submit (also when an idempotency key returns an earlier Operation) and on cancel. Two other routes answer `202` without an Operation: a runtime configuration revision that is stored but not applied yet points at `/api/v1/runtime-config/status`, and an emailed invitation sends no `Location`, because there is nothing to poll and its answer must not show whether the address has an account.

## Consequences

Request acceptance, persistence, scheduling, running, and completion are distinct observable milestones. API remains available for reads when workers are down, while Operations may queue. Existing `/runs` routes can remain as a compatibility surface during migration.

## Alternatives considered

- Hold an HTTP request open until remote execution finishes: rejected due to unbounded client/server connection lifetime.
- Return 202 before durable persistence: rejected because an API crash could lose accepted work.
- Treat cancel request as immediate cancelled result: rejected because remote command may continue.
