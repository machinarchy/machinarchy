# ADR-074: The controller reconciles; one engine, an Operation controller and dispatchers

**Status:** Proposed (roadmap 36.1; amended 2026-12-03 after review: §3 dispatch marker, §5 other loops). Nothing here is implemented.
**Date:** 2026-12-03
**Decides:** `docs/product-vision.md` D1 (who reconciles)
**Amends:** ADR-013 (control loop), ADR-030 (bounded Operations); also ADR-006 (controller and Operation ownership) and ADR-014 (one workqueue)
**Background:** `docs/architecture-review-cm.md` findings F1, F2, F7 and F15, Option B and §6–§7

## Context

- ADR-067 gates configuration management on a decision about who reconciles.
- Two schedulers exist today. `internal/controlmanager` reconciles Hosts; `internal/operationworker` has its own scan, queue, leases, recovery and outbox consumption for Operations (ADR-006).
- The engine's resync is Host-specific: it lists Host keys under a lease with a hard-coded workspace.
- The Host step does SSH I/O inside the shared queue (4 workers, 30 s step timeout), so slow hosts can delay every other reconcile.
- Configuration assignments, drift checks and rollouts would each need one of the two schedulers, or a third.

## Decision

### 1. Who reconciles (D1)

Hybrid. The controller owns desired state, plans, authorization, approval and the decision to act. The executor on the host observes and applies what one signed task asks for. It holds no desired state and starts nothing by itself. Agent-local scheduled convergence needs its own decision (D10) and is not part of this one. Which executor runs on SSH hosts is decided separately (D2).

### 2. One engine, separate queues

`internal/controlmanager` is the only scheduler. Each controller registers its resource kind with:

- its own lister and resync lease;
- its own queue, worker count, rate limit and step timeout (all bounded).

The engine shares only outbox intake, resync scheduling, the lease store, metrics and shutdown. One kind cannot take another's workers.

### 3. The Operation lifecycle is a controller

An Operation controller starts queued Operations, applies deadlines and approval expiry, propagates cancellation and finishes an Operation once every target is terminal. Each step is short, level-triggered and idempotent. Finishing publishes an outbox event, so an owner (`owner_kind`, `owner_id`) can react.

**Dispatch at most once.** Before a dispatcher makes any remote call for a target, the target's state moves to `dispatching` in a committed, fenced write (ADR-048). A step that finds a target in `dispatching` without a result never dispatches it again: it waits for the dispatcher's result, or, after the deadline, finishes the target as `unknown`. Only an opt-in retry (ADR-072) may start a new attempt, under a new attempt number. R4 must include a test that kills the process between the marker and the remote call, and one between the remote call and the result.

### 4. Dispatchers execute

- A dispatcher port with an SSH adapter and an agent adapter dispatches and cancels one target and reports to one result sink.
- Long-running work belongs to dispatchers, never to a reconcile step.
- Controllers do no remote I/O. Host connectivity checks and key scans become dispatcher probes whose results return as events. Probes are internal jobs, not audited Operations.
- Dispatchers hold bounded concurrency with reserved slots per work class (probes, plans and applies, user runs).
- A test forbids controller packages from importing dispatcher adapters or transports.
- `internal/operationworker` is removed.

### 5. Other loops

- The schedule sweep (`internal/controlmanager/scheduler.go`, ADR-073) and the facts refresh (`internal/controlmanager/facts_refresh.go`) become controllers registered with the engine, with their own lister, queue and limits. They create Operations and never dispatch.
- The fact-history prune (`internal/factshistory`) stays a sweeper: it touches only the database.
- Detached-run polling (`internal/operationworker/poller.go`) moves into the SSH dispatcher; its results reach the Operation controller through the result sink.

### 6. What does not change

- The database stays authoritative; events only wake work (ADR-007, ADR-013).
- ADR-030's execution rules stay: structured argv, pinned target identity, end-to-end deadline, bounded output, and no automatic retry after an ambiguous dispatch. Opt-in retry stays as ADR-072 defines it. A level-triggered Operation step must never dispatch a target again whose earlier dispatch may have run.
- Fenced leases and recovery (ADR-048), approval (ADR-066), cancellation, retention and audit.

### 7. What the amended ADRs now mean

| ADR | Change |
|---|---|
| ADR-006 | Operation lifecycle moves into a controller; execution stays outside controllers, in dispatchers |
| ADR-013 | The pipeline serves every kind, not only Hosts; a controller step does no remote I/O |
| ADR-014 | One bounded keyed workqueue per controller instead of one shared queue |
| ADR-030 | "Operation workers" become the Operation controller plus dispatchers; the shared SSH bulkhead becomes dispatcher slots |

### 8. Delivery and exit checks

Stage R steps, each releasable on its own. This ADR does not decide the task model (R3), which needs its own ADR.

| Step | Change | Exit check |
|---|---|---|
| R1 | Agent, bindings and leases move into `internal/domain/resource` | The import graph has no adapter-to-adapter edges |
| R2 | Per-kind lister, resync lease, queue and limits; owner references; `OperationFinished` | A test kind resyncs without engine edits; flooding one controller keeps another's queue wait under its bound |
| R3 | Operations carry a generic task | Existing run and capability tests pass; capability tasks honor approval |
| R4 | Operation controller and dispatchers; worker package removed | `test/e2e`, `test/ha` and restart-recovery tests pass, including the two crash tests of §3 |

## Alternatives considered

- **Controller pushes each change, with no executor judgement:** rejected. Comparing and applying on the controller needs many round trips and cannot detect that a host changed between plan and apply.
- **Agent pulls a catalog and converges on its own:** rejected for now. SSH hosts cannot do it, and authorization, approval and audit would act after the change.
- **Keep two schedulers and add a third for assignments:** rejected. Each repeats leases, retries and recovery.
- **One shared queue for all kinds:** rejected. An Operation burst or slow hosts would starve other kinds.

## Consequences

- Large refactor of execution (R1–R4) before the first configuration item.
- More registration settings: queue limits per controller, slots per work class. R2 must expose queue wait time per controller and per work class, with a documented alert; the settings are not tunable without them.
- A Host's reachability is updated asynchronously: a reconcile step requests a probe and reads its result later.
- During migration, ADR-006 and `internal/operationworker` describe the running system until R4.
