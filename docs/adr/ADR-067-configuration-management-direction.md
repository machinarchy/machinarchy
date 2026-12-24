# ADR-067: Machinarchy becomes a configuration-management platform built on the existing resource model

**Status:** Accepted, 2026-12-01 (owner; target architecture is Option B of `docs/history/architecture-review-cm.md`)
**Date:** 2026-12-01
**Amended by:** [ADR-121](ADR-121-change-control-is-the-product.md) (proposed 2026-12-24): the product is change control, and configuration management is one kind of change in it
**Changes:** the product direction in `docs/product/status.md` ("SSH-first … avoid … introducing a new DSL"; Phase 7 "optional agents … only for demonstrated product needs")
**Builds on:** ADR-013 (control loop), ADR-028/ADR-031 (transport-neutral capabilities), ADR-033/ADR-057 (Operations), ADR-038 (purpose-bound secrets), ADR-066 (approval)

## Context

`docs/product/status.md` describes an SSH-first control plane for inventory and audited command execution. Desired-state workflows are deferred until a demonstrated need. Since then:

- the agent and its gateway have been built (ADR-057, ADR-059), so "optional agents" no longer describes the system;
- the owner wants Machinarchy to grow into a configuration-management (CM) tool, comparable in scope to Puppet, Chef, CFEngine, Ansible and Salt, and later into an infrastructure control platform.

A draft feature roadmap written for this goal (stack `tmp/feature-roadmap.md`) treated the work as greenfield. It did not reflect shipped behavior, and it conflicted with the ADRs on brokers, HA and SSH/agent parity. `docs/product/product-vision.md` replaces it.

Facts that shape the decision:

1. Hosts already have desired and observed state and a level-triggered reconcile loop (ADR-013). Operations already provide durable, audited, cancellable per-target work for both transports (ADR-033, ADR-057).
2. Execution is argv-only, with no shell and an allow list of programs. CM item providers (files, packages, services) need logic on the host, which argv alone handles poorly.
3. `run` works only over SSH and capabilities work only on the agent (ADR-057 §2). A CM product needs the same configuration to work over both.
4. The repository uses "resource" for Host, Access Profile and Operation.
5. Much of the existing foundation has not been re-verified (`PLAN.md`), including on PostgreSQL.

## Decision

1. **Direction.** Machinarchy's product goal is configuration management: declared configuration, plan, apply, drift detection, convergence and safe rollouts, for hosts reached over SSH or the agent. `docs/product/product-vision.md` holds the direction and phase order. `docs/product/status.md` remains the record of shipped status.
2. **No second engine.** CM is built as new managed-resource kinds (a versioned `Configuration` with typed items, and a `ConfigAssignment` that binds a revision to a selector). They are reconciled by the existing control loop and applied through Operations: as a new Operation kind, or, if Option B of [`architecture-review-cm.md`](../history/architecture-review-cm.md) is accepted, as `config.observe`/`config.apply` tasks with no new kind. Preview hashes, approval (ADR-066), audit and leases are reused.
3. **Transport parity is required.** An item type ships only when it behaves the same over SSH and the agent. Capability or `run` asymmetries are not accepted for CM item types.
4. **Safety rules are unchanged.** No shell-script providers, no execution on register or import, plan before apply, and secrets only as references.
5. **Gate.** CM engine work does not start until (a) `docs/product/product-vision.md` stage A (verify the foundation) and stage B (finish the host platform) meet their exit checks, and (b) separate ADRs accept decisions D1–D5, D9 and D10 from that document. D1–D5 cover reconciliation ownership, the SSH executor, naming, format and enforcement modes; D9 and D10 cover secrets and offline behavior.

## Consequences

- The "avoid a new DSL" stance is kept in a narrower form: YAML with a versioned schema is proposed (D4), not a custom language.
- `docs/product/status.md` (then `ROADMAP.md`) Phase 7 is replaced by the stages in `docs/product/product-vision.md` once this ADR is accepted. `ROADMAP.md` should then link to it instead of describing future phases itself.
- The agent becomes a core component. Its release process, mTLS (ADR-050) and provider code need the same rigor as the controller.
- An SSH executor binary (if D2 is accepted) adds a signed artifact to the release process and a supported-architecture matrix.
- Scope grows substantially. The gate in Decision 5 exists so this growth does not sit on unverified foundations.

## Alternatives considered

- **Stay an SSH-first execution control plane.** Smaller and already largely built, but does not meet the owner's product goal.
- **A separate CM engine beside Operations.** Faster to start, but duplicates lifecycle, audit and approval logic, against ADR-033 and ADR-057.
- **Wrap an existing tool (for example run Ansible or Salt under Machinarchy).** Reuses providers, but brings in a Python runtime and shell-based modules, breaks the no-shell rule, and makes Machinarchy a scheduler for someone else's semantics. Could be reconsidered as an integration later, not as the core.

## First supported distributions

Decided 2026-12-08 (owner), for stage E item types, each on Linux amd64 and arm64:

- Debian 12 and 13
- Ubuntu 24.04 LTS and 26.04 LTS
- Rocky Linux 9

This is the target list for the stage E test harness (E1), which is not built yet, so no item type is verified on these distributions. Rocky Linux results do not cover Red Hat Enterprise Linux.

## Owner decisions

- 2026-12-09 (D6): up to about 500 hosts per installation, with a 15-minute drift check. Not measured at that size yet.
- 2026-12-01 (D8): the database delivers agent commands by default; NATS and RabbitMQ stay as optional engines (ADR-082).
