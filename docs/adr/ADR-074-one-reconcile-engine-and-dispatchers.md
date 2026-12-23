# ADR-074: The controller reconciles; one engine, an Operation controller and dispatchers

**Status:** Accepted 2026-12-03 (owner, as amended; roadmap 36.3). Proposed in roadmap 36.1, amended 2026-12-03 after review: §2 metrics and settings, §3 dispatch at most once, §4 probes and Host conditions, §5 other loops). Implemented; see the index row for releases.
**Date:** 2026-12-03
**Decides:** `docs/product/product-vision.md` D1 (who reconciles)
**Amends:** ADR-013 (control loop), ADR-030 (bounded Operations); also ADR-006 (controller and Operation ownership) and ADR-014 (one workqueue)
**Amended by:** [ADR-114](ADR-114-ssh-keepalive-and-host-check-defaults.md) (proposed 2026-12-23): §4, note of 2026-12-04: how often a `Ready` SSH Host is checked by default
**Background:** `docs/history/architecture-review-cm.md` findings F1, F2, F7 and F15, Option B and §6–§7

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

**Settings and metrics.** Every controller and dispatcher class ships with a default that works without configuration; the defaults are the documented starting point, and settings exist only where a default can be wrong for a deployment. Each value has a validated range and is refused at startup outside it. The following metrics are required before any of these settings is exposed (R2 for controllers, R4 for dispatcher classes):

- per controller: queue depth, time from enqueue to step start (histogram), step duration, outcomes, and keys dropped by a full queue;
- per dispatcher class: slots in use, time waiting for a slot (histogram), and work refused because the class is full;
- `docs/operator/observability.md` names an alert for each wait histogram (sustained p95 above the class's bound) and says which setting to change.

A starvation test floods one controller and one dispatcher class and checks that the others' p95 wait stays under their bounds.

### 3. The Operation lifecycle is a controller

An Operation controller starts queued Operations, applies deadlines and approval expiry, propagates cancellation and finishes an Operation once every target is terminal. Each step is short, level-triggered and idempotent. Finishing publishes an outbox event, so an owner (`owner_kind`, `owner_id`) can react.

**Dispatch at most once.** A level-triggered step can run again after a crash, so the guard must be in the database, not in memory. Today the worker writes `Running` before executing a target and, after a restart, finishes it as `Interrupted` instead of running it again (`internal/operationworker/worker.go`). The controller keeps that rule:

1. To dispatch, the Operation controller moves the target `Pending` → `Running` with the attempt number, in a committed write fenced by the Operation's lease (ADR-048). Only after that commit is the target handed to a dispatcher.
2. A dispatcher works only on targets in `Running` for the attempt it was given, and holds a target lease while it does remote work. It reports every outcome to the result sink, which writes the terminal state only if the attempt still matches.
3. A step that finds a target `Running` never dispatches it. It waits for the result. It finishes the target as `Interrupted` (reason `dispatch_lost`) only when the dispatcher's target lease has expired and no result arrived; for agent targets, which redeliver results, only after the command has expired plus the existing grace period.

Amended by ADR-082 (implementation notes): an agent target becomes `Running` in the transaction that stores its command, with no separate handover.
4. Detached SSH targets are re-adopted, not re-dispatched: the launch is idempotent on the host (the runner reports an existing launch), and after a restart the SSH dispatcher only polls.
5. A new attempt exists only through opt-in retry (ADR-072), which increments the attempt number, so results from an old attempt are refused.

R4 tests: the process is killed (a) after the `Running` commit and before the remote call, (b) after the remote call and before the result write, (c) after the result write and before the Operation is finished. In each case the command runs at most once and the target ends in a defined state.

### 4. Dispatchers execute

- A dispatcher port with an SSH adapter and an agent adapter dispatches and cancels one target and reports to one result sink.
- Long-running work belongs to dispatchers, never to a reconcile step.
- Controllers do no remote I/O. Host connectivity checks and key scans become dispatcher probes whose results return as events. Probes are internal jobs, not audited Operations.
- Dispatchers hold bounded concurrency with reserved slots per work class (probes, plans and applies, user runs).
- A test forbids controller packages from importing dispatcher adapters or transports.
- `internal/operationworker` is removed.

**Probes and Host conditions.** Moving the check out of the step means `Ready` and `Reachable` are written after the step, not during it. Nothing submits or targets by these conditions today (they are shown in the API and CLI, and `hosts add` reports them), so the lag affects what people see, not what runs. The rules that keep it honest:

1. The Host controller requests a probe for the Host's current generation. Requests coalesce per Host: at most one probe per Host is queued or running.
2. The probe class has reserved dispatcher slots, so a burst of runs cannot delay it. New and changed Hosts are probed before periodic re-checks.
3. A probe result is written through the existing generation check (`Host.Observe`); a result for an older generation is dropped. Writing it publishes an event that wakes the Host controller.
4. When the generation changes, `Ready` and `Reachable` become `Unknown` with reason `ProbePending` until a result for that generation arrives. Periodic re-checks keep the last result in place.
5. If no result arrives within a staleness bound (default twice the resync interval), the conditions become `Unknown` with reason `ProbeOverdue`, so a stopped dispatcher cannot leave an old `True` in place.
6. `hosts add` and any CLI wait compare `observedGeneration` with `generation` instead of reading `Ready` alone.

**Note (2026-12-04, roadmap 42.3, owner).** A `Ready` SSH Host is no longer re-checked at every resync but every `reconciliation.sshHostCheckSeconds` (default one week); events still check at once. Rule 5's bound for such a Host counts from the time its check is due.

R4 tests: a new Host reaches `Ready` within a stated bound while another work class is flooded; an old-generation result is dropped; a stopped probe class leads to `ProbeOverdue`.

### 5. Other loops

- The schedule sweep (`internal/controlmanager/scheduler.go`, ADR-073) becomes a Schedule controller: its lister returns enabled schedules, a step fires at most the due time (the existing one-firing-per-time rule and suspension checks stay), and it requeues itself for `nextFireAt`. It replaces the 30-second sweep loop.
- The facts refresh (`internal/controlmanager/facts_refresh.go`) becomes a controller keyed per workspace that submits the same batched `system.facts` Operations and requeues for the refresh interval. Off when the interval is unset, as today.
- Both create Operations and never dispatch. Their existing tests (one firing across replicas, revoked user stops firing, nothing runs when unset) must pass unchanged.
- The fact-history prune (`internal/jobs/factshistory`) stays a sweeper: it touches only the database.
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
| R2 | Per-kind lister, resync lease, queue, limits and metrics; owner references; `OperationFinished`; Schedule and facts-refresh controllers | A test kind resyncs without engine edits; flooding one controller keeps another's queue wait under its bound |
| R3 | Operations carry a generic task | Existing run and capability tests pass; capability tasks honor approval |
| R4 | Operation controller and dispatchers; worker package removed | `test/e2e`, `test/ha` and restart-recovery tests pass, with the crash tests of §3 and the probe tests of §4 |

## Alternatives considered

- **Controller pushes each change, with no executor judgement:** rejected. Comparing and applying on the controller needs many round trips and cannot detect that a host changed between plan and apply.
- **Agent pulls a catalog and converges on its own:** rejected for now. SSH hosts cannot do it, and authorization, approval and audit would act after the change.
- **Keep two schedulers and add a third for assignments:** rejected. Each repeats leases, retries and recovery.
- **One shared queue for all kinds:** rejected. An Operation burst or slow hosts would starve other kinds.

## Consequences

- Large refactor of execution (R1–R4) before the first configuration item.
- More settings: queue limits per controller and slots per work class, each with a default, a range and the metrics of §2.
- A Host's reachability is updated asynchronously (§4): `ProbePending` and `ProbeOverdue` are new condition reasons, which ADR-064's add-only reason rule allows.
- During migration, ADR-006 and `internal/operationworker` describe the running system until R4.
