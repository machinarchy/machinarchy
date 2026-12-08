# Machinarchy Product Vision and Feature Roadmap

> **Status:** Accepted direction ([ADR-067](../adr/ADR-067-configuration-management-direction.md), 2026-12-01). Phases are planned work, not shipped behavior.
> **Baseline:** written against the code on 2026-12-01 (`ai/p19-config-leftovers`; `main` at 0.0.4).
> **Replaces:** `tmp/feature-roadmap.md` in the stack folder (a generic draft that did not reflect shipped work).
> **Relation to other documents:** [`status.md`](status.md) is the record of what has shipped. This document sets direction and the order of future phases. When they disagree about shipped behavior, `status.md` and the code win. Decisions live in ADRs, not here.

---

## 1. Vision

Machinarchy is a self-hosted **infrastructure configuration and operations platform**. It lets a team:

1. inventory and reach hosts over SSH or the Machinarchy agent;
2. declare how those hosts should be configured;
3. preview, apply and verify that configuration safely;
4. detect and explain drift;
5. roll changes out across a fleet under explicit limits and approvals;
6. trace every change to a person, a configuration revision and an audit record.

**Strategy:** build a small, correct configuration engine on top of what already exists (the managed resource model, the control loop, Operations, preview and approval, and the audit chain). Then add convergence, safe rollouts and explainability. Do not rebuild Puppet, Chef, CFEngine, Ansible and Salt at once.

**Differentiators** to protect in every design:

- **Safe by default.** Nothing changes without a resolved target set, a preview, limits and an audit record. Registration and import never execute anything.
- **One model for SSH and agent hosts.** The same configuration applies to a host however it is reached.
- **Explainable.** For any host or configuration item you can answer: what is desired, what is observed, what changed, who or what caused it, and why something was skipped or failed.

### Scale profile (proposed, see decision D6)

The first supported profile is **up to ~500 hosts per installation**: one controller process, or API and control-manager processes sharing PostgreSQL, with a measured baseline at 100 hosts. Larger profiles are planned only after measurements show what breaks. Comparisons with Puppet or Salt describe features, not scale.

### Reference products (functional benchmarks only)

| Product | What to learn | What Machinarchy does differently |
|---|---|---|
| Puppet / Chef | Declarative items, catalogs, dependencies, convergence reports | Smaller model, plan-first, explainable results |
| CFEngine | Autonomous agents, convergence while disconnected | Agent autonomy only under explicit expiry and authorization rules |
| Ansible | Agentless SSH, low adoption cost, idempotent modules | Persistent state, drift detection and durable Operations, not one-shot runs |
| Salt | Targeting, remote execution, event-driven reactions | Preview-bound targets, approvals and bounded fan-out by default |

---

## 2. Where we are (2026-12-01)

Legend: **Done** = shipped and described in `status.md`/ADRs. **Partial** = exists with known gaps. **Missing** = not built.

| Capability | State | Evidence / gap |
|---|---|---|
| Host inventory, labels, environments | Done | Managed Host (ADR-009, ADR-055), keyset pagination |
| Bulk import (API batch, YAML/CSV, preview) | Done | `hosts import`; resumable async import not built |
| Targeting by selector | Done | `domain.Selector` over built-in fields, labels and `facts.` keys |
| Host facts (OS, CPU, packages…) | **Partly** | `system.facts` results are stored, shown, refreshed and selectable (`facts.` keys) for agent hosts and, with fewer fields, SSH hosts, with a bounded history of changes; operator-defined custom facts included; agent hosts report a package inventory, stored, shown and selectable by package |
| SSH connectivity and trust | Done | Host-key policies, `hosts trust`, `hosts check`, egress policy, DNS-safe dial |
| Agent connectivity | Partial | Gateway over gRPC (ADR-059), enrolment and per-host binding (ADR-057). Open in ADR-050: mTLS, assignment epochs. The agent is at 0.0.1 with 4 capabilities |
| SSH/agent parity | **Missing** | `run` (argv) is SSH-only and capabilities are agent-only (ADR-057 §2). Switching a host's transport changes what you can do with it |
| Remote execution as Operations | Done | argv without a shell, program allow list, concurrency, cancellation, restart recovery, export |
| Run output streaming and history | Done | `run ID --follow`, run list and export |
| Agent version and capability reporting, revocation, leases | Done | Reported at registration (`internal/agentgateway`); heartbeat leases and revocation (ADR-050) |
| Run retries, duplicate-request protection | **Missing** | Runs are never retried (deliberately); no idempotency key on submissions |
| Secret masking in run output | **Missing** | Output is encrypted at rest and can expire (ADR-066) but is not masked (AUDIT S-04) |
| Named groups | **Done** | Saved selectors and nested groups, API and CLI ([ADR-071](../adr/ADR-071-named-host-groups.md)) |
| Scheduled runs | **Missing** | Only ad-hoc runs |
| Preview-bound targets and approval | Done | targets hash, `runs:approve` (ADR-066). Agent capability runs are not held for approval |
| Secrets | Partial | Envelope-encrypted store, version-pinned references, manual rotation (ADR-064). No external secret managers |
| Audit | Partial | Hash chain, denials, external anchors (ADR-063). Unknown-account logins are logged, not audited |
| Desired vs observed state | Partial | Host presence and conditions with a level-triggered reconcile loop (ADR-013). Nothing for packages, files or services |
| Declarative configuration | **Missing** | No configuration kind, item providers, plan or apply |
| Drift detection and convergence | **Missing** | — |
| Rollout strategies (batches, canary, health gates) | **Missing** | Only per-Operation concurrency |
| Brokers | Done (more than needed?) | NATS, RabbitMQ and memory engines (ADR-062); see decision D8 |
| HA | Partial | Fenced PostgreSQL leases (ADR-048), `test/ha` harness; a startup lock stops two managers on one SQLite file on one machine (ADR-047) |
| Verification of the above | **Weak** | Phases 2–15 not re-verified (`PLAN.md`); PostgreSQL contract suite never observed passing; benchmarks only on SQLite with a fake connector; 51 commits not merged to `main` |

---

## 3. Principles

These come from the existing ADRs and stay in force unless an ADR changes them. The overarching rule: **never execute a potentially dangerous change without knowing its target, expected effect, execution policy and how it will be verified.**

1. **One resource model.** Configuration, execution, convergence and rollouts use the managed-resource model, the control loop (ADR-013) and Operations (ADR-033, ADR-057). No parallel engine with its own lifecycle.
2. **Transport is an adapter.** SSH and the agent are ways to reach a host (ADR-028, ADR-031). Item providers behave the same on both.
3. **Keep desired, observed, applied and operation status apart.** Never collapse them into one status field.
4. **No shell, no implicit execution.** Keep argv-only execution, the program allow list and "never execute on register/import". Configuration must not reintroduce arbitrary shell through the back door (see decision D2).
5. **Plan before apply.** Every apply is a plan that can be previewed, bound to a hash and approved, then executed.
6. **Everything is bounded.** Queues, retries, concurrency, output and loops have explicit limits and recovery behavior.
7. **Security is part of the model.** Authorization, secret resolution (ADR-038), transport identity and audit are designed into each feature.
8. **Evidence before complexity.** No new brokers, plugin layers, DSLs or distributed coordination without a measured need.
9. **Test the real boundary.** Controller–agent and controller–SSH behavior is proven against real components, on both database engines.
10. **Verified before claimed.** A phase is done only when its checks have run and passed and the docs match the code.

---

## 4. Decisions needed before engine work

Each one becomes an ADR in stage C (D7 and D8 in A4). The recommendations are starting points for discussion, not decisions.

| # | Question | Options | Recommendation |
|---|---|---|---|
| D1 | **Who reconciles?** | (a) controller pushes each change; (b) the agent pulls a catalog and converges on its own; (c) hybrid | **(c)**: the controller owns desired state, plans and authorization. The executor on the host (agent, or the SSH executor from D2) observes and applies items locally. Agent-local scheduled convergence comes later (F4) under expiry rules. |
| D2 | **How do items run on SSH hosts without a shell?** | (a) generated shell scripts; (b) argv-only steps built from allow-listed programs; (c) a signed, versioned executor binary copied over SSH and run per apply | **(c)**: one provider implementation in Go, shared by the agent and the SSH executor. This also closes the SSH/agent parity gap. (a) breaks the no-shell rule; (b) is fragile and needs many round trips. Needs a checksum and signature check, an architecture matrix and a clean-up policy. |
| D3 | **Naming** | "Resource" already means Host, Access Profile and Operation | A versioned **`Configuration`** kind holds **items**, each of a **type** (`file`, `package`, …), handled by **item providers**. A **`ConfigAssignment`** binds a configuration revision to a selector. |
| D4 | **Configuration format** | Custom DSL; YAML/JSON plus a schema; CUE or HCL | **YAML with a versioned JSON Schema** (`apiVersion`), validated server-side. No templating or loops in the first version. |
| D5 | **Enforcement modes** | Always enforce; per-assignment mode | Per-assignment mode: **`detect`** (default: report drift only) or **`enforce`**. Enforcement still goes through plan, approval policy and audit. |
| D6 | **Scale profile** | — | Up to ~500 hosts per installation (§1). Confirm the number and the reconcile interval. First CM platforms: Linux amd64/arm64 (decided 2026-12-01). |
| D7 | **Protocol module** | Keep `protocol/` in the agent repo with tags; a separate `machinarchy-protocol` repo | Keep it in the agent repo with tags (already automated). Replace `replace ../machinarchy-agent/protocol` with a tagged version, and use `go.work` locally, so the controller builds on its own. Update the stack README. |
| D8 | **Brokers** | Keep NATS and RabbitMQ; keep one | **Decided 2026-12-01:** the database delivers agent commands by default; NATS and RabbitMQ are kept as the optional `broker` engine (stage R5). |
| D9 | **Secrets in configuration** | Inline values; secret references | **Secret references only.** They are resolved at apply time for that purpose (ADR-038), never stored in configuration revisions, and masked in plans and output. |
| D10 | **Offline agent behavior** | — | No item runs from a cached catalog once its approval or expiry has passed. Results are deduplicated on reconnect, using the existing agent ledger. |

---

## 5. Phases

Phases are grouped into **stages** (A–I) and labelled `A1`, `A2`, … so they do not collide with the step numbers in `PLAN.md`.

**Sizing rule:** a phase has one theme, fits one branch, and has at most ~5 plan steps and one exit check. If a phase grows beyond that while planning, split it before starting. A phase starts only when the previous phase's exit check has been verified. Phases in the same stage may run in parallel only where the dependency column allows it.

### Stage A — Verify the foundation

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **A1 — Run the unrun checks** | e2e, PostgreSQL contract suite, `test/ha` (`PLAN.md` 19.2); fix only regressions | All three green on SQLite and PostgreSQL in CI; results in `ChangeLogAI.md` | — |
| **A2 — Merge and release** | Merge the `ai/p*` branches to `main` in order; cut a release; delete the stray branch `$` | `main` contains the work; release tag and checksums published | A1 |
| **A3 — Docs match the code** | Fix `architecture.md` (agent "not integrated"); `status.md` (signup workspace, ADR-040 risk row, Phase 7 wording); ADR index (ADR-046 status); stack README (protocol module location) | No known contradiction between docs and code | A2 |
| **A4 — Protocol module build** | D7: depend on a tagged protocol version, `go.work` for local work, controller builds alone (D8 is decided and implemented in R5) | ADR accepted; CI builds the controller without checking out the agent repo | A2 |
| **A5 — PostgreSQL baseline** | Run the 100-host benchmarks on PostgreSQL (`PLAN.md` 22.1) | Numbers and environment recorded in `docs/operator/maintenance.md` | A1 |

### Stage B — Finish the host platform

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **B1 — Close security gaps** | Audit failed logins (`PLAN.md` 20); reject a denied target at host registration and update; guard against two managers on one SQLite file (ADR-047) | Each gap has tests; `status.md` risk rows updated | Stage A |
| **B2 — Store host facts** | A facts record per Host (OS, distribution, kernel, architecture, CPU, memory, disks, interfaces) with a collection time; fill it from agent `system.facts`; show it in the API and CLI | Facts for agent hosts are visible and refreshed; facts are never desired state | Stage A |
| **B3 — Target by facts** | `facts.` prefix in selectors; a minimal allow-listed fact collector for SSH hosts | Preview and run select mixed SSH and agent hosts by facts | B2 |
| **B4 — Agent hardening** | Finish ADR-050 (mTLS, assignment epochs); hold capability runs for approval (`PLAN.md` 23.2) | Agent mutually authenticated; capability runs follow the ADR-066 approval policy | Stage A |
| **B5 — Agent install and release** | One-command install with enrolment; agent release process with checksums; a supported-OS list | A fresh host goes from nothing to enrolled with one command; agent release published | B4 |
| **B6 — More facts** | Installed-package inventory; operator-defined custom facts; bounded fact history (changes only, with retention) | Package and custom facts are selectable; history is bounded and prunable | B3 |
| **B7 — Named groups** | Saved selectors as named groups; a group may include other groups (cycle detection); static membership stays labels plus import | Groups preview and resolve deterministically; nested cycles rejected | B3 |
| **B8 — Run safety extras** | Idempotency key on submissions (duplicate-request handling); mask known secret values in run output (AUDIT S-04); opt-in bounded retry with backoff, only for runs explicitly marked safe to retry | A duplicate submit returns the same Operation; masked values never reach storage or the API; unmarked runs are never retried | Stage A |
| **B9 — Scheduled runs** | A schedule resource that creates Operations on a timetable; authorization and approval re-checked at each firing; missed-run policy | Scheduled runs are audited and bounded; a revoked user's schedule stops firing | B8 |
| **B10 — Measure on real hosts** | Benchmarks against real SSH and agent hosts (`PLAN.md` 22.2); RPO/RTO at production-sized data (22.3) | Results recorded; fleet-wide SSH admission added only if the numbers require it | B3, B5 |

### Stage C — Decide the configuration model

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **C1 — Execution model** | ADRs for D1 (who reconciles) and D2 (how items run over SSH without a shell); proposed answer: Option B in [`architecture-review-cm.md`](../history/architecture-review-cm.md) | Both ADRs accepted | Stage B |
| **C2 — Configuration model** | ADRs for D3 (naming), D4 (format), D5 (enforcement modes), D9 (secrets), D10 (offline agent); the provider contract (`validate`, `observe`, `diff`, `apply`, typed results and error classes); a one-page example | ADRs accepted; the example can be reviewed by someone outside the project | C1 |

### Stage R — Reshape the core (Option B, accepted 2026-12-01)

[`architecture-review-cm.md`](../history/architecture-review-cm.md) recommends one host executor (resident agent or ephemeral over SSH), Operations that carry generic tasks, one reconcile engine, and agent delivery through the database instead of a broker. Option B was accepted on 2026-12-01 (review §10); C1 now means writing and accepting those ADRs, and these steps run between stages C and D. Details and exit checks are in §7 of the review.

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **R1 — Agent into the domain** | Agent, bindings, leases in `domain/resource`; no adapter → adapter imports | Import graph clean | C1 |
| **R2 — Generic engine** | Per-kind resync; per-controller queue, workers and limits; owner references; `OperationFinished` event | A test kind resyncs without engine edits; starvation test passes | R1 |
| **R3 — Task model** | Operations carry `task {name, input}`; one policy table for allow list and approval; old API shapes removed (no legacy) | Existing run and capability tests pass; capabilities honor approval | R2 |
| **R4 — Dispatchers and Operation controller** | Operation lifecycle as a controller; agent and SSH dispatchers; Host SSH checks become dispatcher probes (no remote I/O in controllers); operation worker removed | e2e, HA and restart-recovery tests pass | R3 |
| **R5 — Agent delivery port** | `database` engine (gateway claims command rows, `LISTEN/NOTIFY`) as default; NATS/RabbitMQ kept as optional `broker` engine; no broker credentials to agents | Agent e2e and gateway sharing pass with no broker, and with each broker engine | R4 |
| **R6 — Ephemeral executor** | Agent binary `exec --stdio` over SSH; `runner.sh` and login-shell quoting retired | Same results over SSH and agent | R4 |
| **R7 — One audit trail** | Management audit merged into the chained trail | `audit verify` covers runtime config and secrets | R2 |

With stage R done, D3 below is already covered by R6, and D4/D5 become new task names plus the assignment controller.

### Stage D — Configuration vertical slice (`file` items)

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **D1 — Configuration resources** | `Configuration` kind with immutable revisions and `ConfigAssignment` (revision + selector + mode); schema validation on write; who may create or change assignments per environment; API, CLI, audit; **no execution** | CRUD and authorization tests pass on both database engines | Stage C |
| **D2 — `file` provider** | Provider contract in code; `file` provider (path, content or secret reference, mode, owner, group) as a library | Provider unit tests and container tests: apply, then a second apply reports no change | C2 |
| **D3 — Executors** | Run providers inside the agent; build, sign, copy, run and clean up the SSH executor binary (D2) | The same provider call gives identical results over SSH and the agent | D2 |
| **D4 — Plan (dry run)** | Resolve targets, observe each host, return per-host, per-item diffs bound to a hash; secrets masked | Plan matches the later apply; plan makes no changes on the host | D1, D3 |
| **D5 — Apply** | New Operation kind; per-item results; cancellation; partial failure; approval policy reused | Second apply of the same plan reports no change; tests against real hosts on both database engines | D4 |

### Stage E — Core item types and dependencies

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **E1 — Test harness and `directory`** | A harness that runs each provider twice on each supported distribution; `directory` type | Harness in CI; `directory` passes it | Stage D |
| **E2 — `package`** | apt and dnf | Passes the harness on the supported distributions | E1 |
| **E3 — `service`** | systemd units: state and enabled | Passes the harness | E1 |
| **E4 — `user` and `group`** | Create, modify, remove | Passes the harness | E1 |
| **E5 — Dependencies** | `requires` between items; ordering; cycle detection; "skipped because a dependency failed" results | Order and failure propagation tested; reports show skipped items with reasons | E2, E3 |

**Further item types (E6+, one phase each, only when needed).** Suggested order: `repository` (package sources), `authorized_key` and `sshd` settings, `cron`, `sysctl`, `certificate` (install, validate, report expiry), `firewall`, `container` (selected Docker settings). Each must pass the E1 harness on both transports.

### Stage F — Drift detection and convergence

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **F1 — Drift detection** | Periodic observe-only checks as bounded Operations; drift shown on the Host and the assignment (`detect` mode); classification: drift, transient error, or acknowledged intentional change; reconciliation history | Drift detected within the configured interval | Stage E |
| **F2 — Enforce mode** | Re-apply on drift with backoff and a cap on attempts | Enforcement bounded; every re-apply audited | F1 |
| **F3 — Flapping, windows, suppression** | Detect repeated failure or flapping and suspend with a reason; maintenance windows; suppression | Loops are reported, never retried without limit | F2 |
| **F4 — Agent-local convergence** | Agent re-applies the last approved catalog on a schedule under the D10 expiry rules; results deduplicated on reconnect | Offline and reconnect tests pass; expired catalogs never run | F2, B4 |
| **F5 — Event-triggered reconciliation** | Re-check on assignment or revision change, agent reconnect, new enrolment and fact change; deduplication and cooldown | Events trigger at most one bounded check per host per cooldown | F1 |

### Stage G — Safe rollouts

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **G1 — Batches and stop conditions** | Batch size, maximum failure threshold, automatic pause | A 100-host rollout pauses at the threshold and reports per-batch state | Stage D (E for real use) |
| **G2 — Canary and health gates** | Canary batch first; health gates via a capability or provider check | A failed gate stops the rollout | G1 |
| **G3 — Approval, limits, recovery** | Approval per stage (ADR-066); blast-radius limits per assignment; rollback only for reversible types, documented compensation for the rest | Limits enforced; recovery behavior documented and tested | G2 |
| **G4 — Multi-step workflows** | A versioned workflow of steps (run, capability, apply, health check, approval gate) with sequential and parallel stages, conditions, per-step timeouts and failure handling; covers maintenance sequences such as drain → stop → deploy → verify → start → return to service | Per-host and per-stage status and history; a failed step stops or compensates as declared | G3 |

### Stage H — Governance and explainability

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **H1 — `explain`** | `machinarchy explain host|item`: desired, observed, last plan, last apply, assignment, revision, actor, audit events | A failed apply can be understood from `explain` alone | Stage F |
| **H2 — Provenance** | Link configuration revision → plan → Operation → audit chain in API and CLI | Any applied change traces to a revision and a person | H1 |
| **H3 — Policy checks** | Small detect-only policy layer on configurations and assignments, checked at plan time | Violations shown in the plan; no enforcement yet | H2 |
| **H4 — Git source** | Optional Git source for configurations; commit reference stored on each revision | A revision traces to its commit | H2 |
| **H5 — Impact analysis** | Before apply, show affected items, dependent items and declared host/service relationships; show which failures caused which skips | The plan lists everything a change can touch | E5, H1 |
| **H6 — Policy enforcement** | Enforcement mode for H3 policies; policy versioning; host and environment policies; test a policy against current state before enforcing it | A policy can be tested, then enforced, with every decision explainable | H3 |
| **H7 — Compliance and baselines** | Small security baseline packs (for example SSH hardening) as policies; compliance reports per host and environment; remediation only through normal plan and apply | Report shows pass/fail per check with evidence | H6, E6+ as needed |
| **H8 — Review and promotion** | Change-review integration for the Git source; promote a revision from one environment to the next; roll back by re-assigning a prior revision through a normal plan; content-addressed revisions for reproducibility | Every promotion and rollback is a plan with an audit trail | H4 |

### Stage I — Ecosystem (backlog, demand-driven)

Not phased yet. Each item becomes its own phase only when there is demand:

- **Identity and tenancy:** multiple workspaces (already planned in `status.md`), SSO/OIDC/LDAP.
- **Secrets:** external secret managers, credential expiry and automatic rotation.
- **Agent:** staged upgrades, upgrade channels, upgrade verification and recovery.
- **Event-driven automation:** rules that react to events (host unhealthy, agent disconnected, service stopped, disk threshold, certificate expiry, drift, new enrolment, failed operation) with deduplication, cooldowns, loop prevention, bounded concurrency, authorization, action allow lists and audit.
- **Platforms and sources:** more operating systems, Windows, network devices, cloud inventory (AWS, GCP, Azure).
- **Security content:** full CIS profiles, vulnerability-aware package inventory, certificate renewal integration.
- **Scale:** multi-controller HA beyond the existing leases, only after the scale profile is measured.
- **Interfaces:** web UI, topology visualization, provider SDK (after the provider contract has been stable for two releases).
- **Experimental:** AI-assisted diagnostics (only after `explain` exists), cost-aware scheduling.

---

## 6. Postpone or avoid

- A custom configuration language (D4).
- Shell-script item providers (D2).
- A third broker engine, or Kafka (D8); the broker stays optional.
- Multi-controller topologies beyond the existing leases, before the scale profile is measured.
- Large catalogs of item types before the E1 harness exists.
- A plugin marketplace before the provider contract is stable.
- Inferred topology presented as fact; declared dependencies come first.
- Reimplementing secret managers, service meshes or monitoring systems; integrate with them instead.

---

## 7. Done means (per feature)

- **Correctness:** behavior is documented; inputs are validated; success, failure, timeout and cancellation are explicit; a second run makes no change; partial failure is reported per host and per item.
- **Security:** authorization is enforced server-side; secrets are masked; transport identity is verified; privileged actions are audited.
- **Reliability:** contexts and deadlines propagate; retries, queues and concurrency are bounded; restart and network-failure behavior is tested.
- **Observability:** Operation, host and item outcomes can be inspected; logs carry context without secrets.
- **Compatibility:** API, protocol and schema changes come with a compatibility note; controller–agent version behavior is defined.
- **Testing:** unit tests plus real-boundary tests on SQLite **and** PostgreSQL; race detector; lint; results recorded in `ChangeLogAI.md`.

---

## 8. Measures

Set targets only after a baseline exists (stages A–B):

- time from install to the first managed host;
- share of repeat applies that correctly report no change;
- time to detect drift;
- time to understand a failed Operation from `explain` output;
- share of disruptive changes made with plan, limits and gates;
- tested host count and concurrency on SQLite and PostgreSQL;
- agent reconnect and result-recovery success after outages.

---

## Appendix — coverage of the earlier draft

Every checklist item and section of `tmp/feature-roadmap.md` (128 checklist items) and where it lives now. "Done" means shipped (§2).

| Draft section | Items | Here |
|---|---|---|
| §1 vision, positioning | — | §1 |
| §2 competitive landscape | — | §1 reference products |
| §3 pillars | — | Stages B–H |
| §4.1 inventory | registration and lifecycle, static inventories (import), labels and environments, host health and connectivity | Done |
| | OS/kernel/arch, CPU/memory/disk/network facts, interface discovery | B2 |
| | dynamic targeting and grouping by facts | B3 |
| | installed packages, custom facts, fact history | B6 |
| | groups and nested groups | B7 |
| §4.2 connectivity | SSH profiles, credentials, host keys, timeouts, diagnostics (`hosts check`), bounded execution; agent enrolment, heartbeats, capability and version reporting, reconnection, revocation | Done |
| | mTLS, assignment epochs | B4 |
| | host can switch transport without changing its configuration | D3 (parity rule in ADR-067) |
| §4.3 declarative CM | model, desired/observed state, versioning, validation, authorization | D1 |
| | provider contract, idempotent operations | C2, D2 |
| | per-item status and change reporting | D5 |
| | dependencies, ordering, cycle detection | E5 |
| | resource families: files, directories, packages, services, users, groups | D2, E1–E4 |
| | repositories, sysctl, cron, firewall, SSH, containers, certificates | E6+ |
| §4.4 remote execution | single host, groups/selectors, bounded parallel, sequential (concurrency 1), timeouts, cancellation, stdout/stderr, exit codes, streaming, history, authorization and allow list | Done |
| | retry policies, idempotency safeguards | B8 |
| | scheduling | B9 |
| §4.5 operations | IDs, persistence, per-host status, logs, progress, cancellation, history, filtering, timestamps, correlation with audit | Done |
| | per-item status | D5 |
| | safe retry, duplicate-request handling | B8 |
| §4.6 orchestration | bounded concurrency, timeouts, cancellation, approval | Done |
| | dependency graphs | E5 |
| | sequential/parallel stages, conditions, gates, failure handling, per-stage status, workflow history | G1–G4 |
| §4.7 security | authentication, RBAC, scoped access, encrypted secrets, secret references, host keys, audit, agent enrolment, manual rotation | Done |
| | TLS/mTLS for agents | B4 |
| | secret masking in output | B8 (runs), D4–D5 (plans and applies) |
| | expiry, automatic rotation, external secret managers | Stage I |
| §5.1 safe changes | preview, approval | Done |
| | before/after diffs, plan with targets | D4 |
| | plan with dependencies | E5 |
| | batches, failure threshold, auto pause | G1 |
| | canary, health gates | G2 |
| | blast-radius limits, rollback/compensation | G3 |
| | maintenance windows | F3 |
| §5.2 convergence | periodic, drift detection and classification, history | F1 |
| | enforcement modes, remediation, bounded retry | D1 (modes), F2 |
| | maintenance windows, suppression, loop detection | F3 |
| | event-triggered | F5 |
| §5.3 explainability | desired, observed, diff, last attempt and change, operation, actor, revision, policy decision, skip and failure reasons | H1, H2, H6 |
| §5.4 agent lifecycle | enrolment, capability/version discovery, health, revocation, durable results, local state | Done (agent ledger and outbox) |
| | certificate lifecycle | B4 |
| | one-command install | B5 |
| | safe behavior during outages | D10, F4 |
| | staged upgrades, channels, recovery | Stage I |
| §5.5 dependency graph | explicit dependencies, ordering, cycles | E5 |
| | host/service relationships, impact, failure relationships | H5 |
| | safe restart and maintenance sequences | G4 |
| §5.6 GitOps | Git source, provenance | H2, H4 |
| | validation before apply | D1, D4 |
| | review integration, promotion, rollback to a prior revision, reproducible releases | H8 |
| | reconciliation after approved changes | F5 |
| §5.7 event-driven automation | triggers and safeguards | Stage I |
| §5.8 policy and compliance | constraints, validation policies, detect-only | H3 |
| | host/environment policies, versioning, testing, enforcement mode | H6 |
| | baselines, compliance reporting, controlled remediation | H7 |
| §6 later capabilities | all 14 rows | Stage I (basic baselines in H7, basic certificates in E6+) |
| §7 phases A–F | — | Stages A–I |
| §8 postpone/avoid | — | §6 (adjusted: brokers and HA leases already exist) |
| §9 engineering principles | — | §3 |
| §10 acceptance criteria | — | §7 |
| §11 success measures | — | §8 |
| §12 open decisions | — | §4 (D1–D10) |
| §13 immediate focus | — | Stages A–D |
| §14 final principle | — | §3 (first paragraph) |
