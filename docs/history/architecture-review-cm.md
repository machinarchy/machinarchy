# Architecture review and target architecture for configuration management

> **Status:** Option B accepted by the owner on 2026-12-01, with changes (§10): the broker code is kept as an optional delivery engine, legacy API shapes are not kept, and the schema may be rebuilt freely during development. No code changed yet.
> **Date:** 2026-12-01.
> **Scope:** `machinarchy` at `ai/p19-config-leftovers` (`eb035d3`); `machinarchy-agent` at `ai/protocol-auto-tag` (`708fd47`).
> **Method:** read the code, schema, ADRs and audits; built the package import graph by hand. **No build, test or benchmark was run** (no Go toolchain on the review machine).
> **Question answered:** what architecture lets Machinarchy become the configuration-management platform in [`product-vision.md`](../product/product-vision.md) **without** a god object, duplicated engines or extra infrastructure, and what is the best target (not the fastest)?

---

## 0. Summary

The foundation is better than average: ports and adapters, a level-triggered reconcile engine, a transactional outbox, fenced leases, durable Operations, a hash-chained audit trail and a signed agent protocol. The weak point is not quality but **shape**. Execution grew as three special cases inside one worker, the two transports (SSH and agent) can do different things, and agent commands pass through an external broker that duplicates what the database already guarantees.

Adding CM on the current shape (Option A) would make each of those problems worse. The recommended target (**Option B, "one executor, one task model, one engine"**) is:

1. **One host-side program, two modes.** The `machinarchy-agent` binary runs either resident (today's agent, gRPC) or **ephemeral over SSH** (copied, verified, run once). Both run the same capabilities and providers, so SSH and agent hosts behave the same by construction. It replaces the 396-line `runner.sh`.
2. **Operations carry a generic task** (`name` + JSON input), not a `Run`/`Capability` union. A command run, a fact collection, a configuration plan and an apply are all tasks. The Operation core never needs a new kind.
3. **One reconcile engine.** Operations, Hosts, and later configuration assignments and rollouts are all controllers in the existing `controlmanager` engine. Controllers create Operations; dispatchers execute them. The separate operation-worker scheduler goes away.
4. **The database is the default way to deliver agent commands.** Agent commands are already durable rows. The gateway replica that holds an agent's stream claims that agent's rows from the database. PostgreSQL `LISTEN/NOTIFY` wakes it; SQLite is single-process. The NATS and RabbitMQ adapters are **kept** as an optional delivery engine behind the same port (owner decision), for installations that need broker fan-out later. A default install needs no broker.
5. **Plan = an observe-only Operation; apply = an Operation bound to the plan's hash.** Approval, preview, audit, cancellation and retention work for CM unchanged.

The result has **fewer moving parts than today** for a default installation, while supporting everything in the product vision. The cost is a staged refactor (stage R, §7) before the first CM item ships.

---

## 1. What to keep

These are sound and the recommendation builds on them:

| Strength | Where |
|---|---|
| Modular monolith with API, control-manager and monolith roles sharing one composition root | `cmd/*`, `internal/bootstrap` |
| Level-triggered, edge-driven reconcile engine with a bounded, rate-limited queue and periodic resync | `internal/controlmanager` (ADR-013, ADR-014) |
| Transactional outbox with claim/retry/quarantine and `SKIP LOCKED` | `internal/store/resources/outbox.go` (ADR-017) |
| Fenced per-resource leases for multi-replica safety | `resource_leases`, `LeaseStore` (ADR-048) |
| Durable Operations with per-target state, restart recovery that never replays, cancellation, retention, export, preview hash and approval | `internal/domain/resource/operation.go`, ADR-033, ADR-066 |
| Signed, versioned agent protocol with replay ledger and result redelivery | `machinarchy-agent/protocol/agentv1`, `internal/dispatch` |
| Hash-chained, append-only audit with external anchors | `audit_events`, ADR-040, ADR-063 |
| CLI only uses the public API (enforced by a test) | ADR-035 |
| Store contract suite for both database engines | `internal/store/*_contract_test.go` |

---

## 2. Findings

Severity is about the impact on the CM direction and on maintainability, not on current users.

### F1 — Two scheduling engines (High)

`controlmanager.Engine` reconciles Hosts. `operationworker.Worker` has its own scan loop, queue, lease acquisition, renewal, recovery scan and outbox consumption for Operations. The engine's package comment says it outright: "Imperative Operations use a separate worker path". Both solve the same problem (durable keyed work, leases, retries, resync) twice. Every CM loop (assignments, drift, rollouts) would have to pick one of them or add a third.

### F2 — The operation worker is three executors in one (High)

`internal/operationworker` (`worker.go` 831 lines, `poller.go` 486, `capability.go` 309, `detached.go` 252) contains:
- attached SSH runs;
- detached SSH runs driven by a remote shell supervisor and a poller;
- agent capability dispatch with its own relay, overdue sweeper and result handler.

`execute()` branches on `op.Kind` and on `Spec.Run.Detach`. Optional storage features are discovered by type assertion (`deps.Operations.(resource.DetachedTargetRepository)`, `(resource.CapabilityRepository)`). The domain package declares 16 repository interfaces, most of them slices of one store. Adding `Apply` here would be a fourth executor in the same struct.

### F3 — The Operation model is kind-specific (High)

- `OperationSpec` is a union of `Run *RunSpec` and `Capability *CapabilitySpec`.
- `operation_targets` has detached-only columns (`launch`, `live`).
- The database `CHECK` lists kinds.
- The approval policy is applied only in `SubmitOperation` (Run), not in `SubmitCapability`. That is the open item "agent capability runs are not held for approval" in `ROADMAP.md`. It is a symptom: each kind re-implements lifecycle rules.
- The service mirrors the union: `SubmitOperation`/`SubmitCapability` and `SubmitOperationForRule`/`SubmitCapabilityForRule`.

### F4 — The two transports can do different things (High for CM)

ADR-057 §2 makes argv runs SSH-only and capabilities agent-only. CM requires the same item to apply identically over both. Meanwhile, the SSH side already ships code to the host: `internal/hostaccess/runner/runner.sh` (396 lines of POSIX `sh`) is sent with every detached session and keeps state under `~/.local/state/machinarchy`. In effect it is an ephemeral executor written in shell. User argv is single-quoted for the remote **login shell** (`domain.QuoteArgv`), so the "no shell" guarantee depends on that shell being POSIX (documented in `SECURITY.md`).

### F5 — The broker duplicates the database (High for operability)

A capability command takes this path:
1. it is written to `operation_agent_commands` in the same transaction as the targets (durable);
2. a relay inside the worker publishes it to the broker;
3. the broker stores it in a durable per-agent queue (durable again);
4. the gateway, **in the same control-manager process**, pulls it back from the broker;
5. the gateway streams it to the agent over gRPC.

Results come back through the gateway straight into the database. NATS runs embedded only in tests. In production, an operator using agents must run and secure a separate NATS server (provided in `deployments/infra.docker-compose.yml`, with operator-mode accounts generated by `deployments/nats/generate`, plus TLS) or RabbitMQ (`amqps`). Two engines are supported, each with contract tests, CI services (ADR-065) and HA scenarios. The only thing the broker adds over the database is routing a command to the replica that holds the agent's stream. At the target scale (hundreds of agents, low command rates), a database claim plus `LISTEN/NOTIFY` does that. This contradicts ADR-018 and ADR-049 ("adopt brokers only on measured need").

### F6 — ADR-059 says the NATS agent path is gone; the code still has it (Medium, security-relevant)

ADR-059: "Per-agent NATS user JWT … Dropped: no broker credential leaves the controller" and "the gateway stops exposing agent-facing NATS". In the code:
- `agentgateway/gateway.go` still fills `response.NATSUserJWT` via `broker.CredentialIssuer` on register and renew, so with the NATS engine every agent still receives a per-agent NATS user JWT (`broker/nats/issuer.go` `Mint`, permissions from `agentv1.AgentPermissions`: publish its results, consume its commands);
- `broker/nats/nats.go` still serves the agent-facing request subjects `agentv1.SubjectRegister` and `SubjectLeaseRenew`, and the controller's NATS user is still granted them (`ControllerPermissions`).

Whether this is exploitable depends on whether NATS is reachable from agent networks. Either way, it is undocumented attack surface and contradicts an accepted security ADR.

### F7 — The engine is generic in its interface but Host-specific in its resync (Medium)

`Engine.resync` lists `Hosts.ListHostKeys`, uses a lease named `managed-hosts` with `WorkspaceID: 1` hard-coded, and fans out Access Profile events to hosts. A second controller kind cannot be resynced without changing the engine.

### F8 — The Agent is not a domain entity (Medium)

`Agent` is defined in `internal/agentgateway`. `internal/hostaccess` (the SSH package) and `internal/store/agents` import the gateway to use it, so an adapter depends on another adapter. Bindings, leases and revocation are agent-domain concepts living in a transport package.

### F9 — Two audit trails (Medium)

`audit_events` is hash-chained and anchored; `management_audit_events` (runtime config and secret management) is neither. "Every change is traceable" (vision §1) needs one trail.

### F10 — Inconsistent data representation (Low–Medium)

PostgreSQL stores timestamps as RFC 3339 `TEXT` and JSON as `TEXT`, while the agent tables use Unix-nanosecond `BIGINT`. This prevents native time and JSON queries (needed for drift history, explain, reporting) and mixes three conventions.

### F11 — One service for everything managed (Low–Medium)

`ManagedResourceService` handles hosts, environments, access profiles, credential rotation, operations, approvals, export, output and host-key trust (671 lines plus queries and batch files). CM would add configurations, assignments and plans to it unless it is split by aggregate.

### F12 — Limits that conflict with the vision (Low)

`MaxOperationTargets = 200` (decision C-05, "final") is below the proposed 500-host profile. A fleet-wide plan or drift check would need to be split by the caller.

### F13 — Verification claims disagree (Process)

`AUDIT/21` reports PostgreSQL contracts as required and the HA harness passing; `ROADMAP.md` says the PostgreSQL half "has been written but not yet observed running"; `PLAN.md` says phases 2–15 were not re-verified. Stage A1 of the vision resolves this. Until then, treat the claims as unverified.

### F14 — Minor layering issues (Low)

- `pkg/sshclient` and `pkg/netpolicy` import `internal/domain`, so `pkg/` is not reusable.
- `operationworker` imports the concrete `store/resources` package.
- CLI production code (about 19k lines across `internal/cli/...`) is larger than the server core. That is not wrong, but it is a maintenance cost to watch.

### F15 — Remote I/O inside reconcile steps (Medium)

The engine has one shared queue, 4 workers and a 30 s step timeout (`controlmanager.DefaultConfig`). The Host step makes live SSH connections (`HostReconciler.ReconcileHost` calls `connector.Verify` and host-key scans). A few slow or unreachable hosts can therefore occupy every worker and delay all other reconciles. Adding more controllers to the same queue would spread this to them.

---

## 3. Requirements for the target architecture

From `product-vision.md` and ADR-067:

1. **Parity:** an item or task behaves the same over SSH and the agent.
2. **One lifecycle:** run, collect facts, plan, apply, drift check and rollout step share preview, approval, audit, cancellation, retention and history.
3. **Plan before apply:** an apply is bound to a plan's hash and refuses to act if the host changed since the plan.
4. **Continuous convergence:** periodic and event-triggered drift checks with bounded enforcement.
5. **Safe rollouts:** batches, canary, gates, pause, built from the same pieces.
6. **Offline agents:** bounded autonomy with expiry (D10).
7. **Explainability:** desired → plan → apply → result → audit is one navigable chain.
8. **Operable by a small team:** PostgreSQL (or SQLite) plus Machinarchy, nothing else required.
9. **500-host profile** with room to measure beyond.

---

## 4. Options

### Option A — Extend the current shape

**Idea:** keep today's structure and add CM next to it.

- Add `OperationKindApply` and an `ApplySpec` to the union; add a fourth executor branch to the worker.
- Add a `ConfigAssignment` controller to the engine (after making resync generic).
- **Providers on SSH hosts** are argv step sequences built from allow-listed programs (`stat`, `install`, `apt-get`, `systemctl`), extended `runner.sh` logic, or both.
- **Providers on agent hosts** are new agent capabilities written in Go.
- Keep the broker.

```mermaid
flowchart LR
  API --> OPS[(operations)]
  CM[controlmanager<br/>Host + Assignment controllers] --> OPS
  OW[operation worker<br/>attached SSH / detached SSH / agent / apply] --> SSH[SSH argv + runner.sh] --> HostA[SSH host]
  OW --> CMD[(agent commands)] --> RELAY[relay] --> BRK[(NATS or RabbitMQ)] --> GW[gateway] --> AG[agent capabilities] --> HostB[agent host]
```

| Pros | Cons |
|---|---|
| Smallest first step; no refactor before CM work | Two implementations of every provider (shell/argv and Go), so parity is a permanent testing burden and will drift |
| Familiar to current contributors | The worker becomes four executors; F1–F3 grow with every feature |
| | SSH providers in argv or shell are fragile: output parsing, locale, distribution differences, many round trips |
| | Broker and its operations cost stay |
| | Approval and lifecycle rules keep being re-implemented per kind (F3) |

**Verdict:** fastest to start, most expensive to own. Not recommended.

### Option B — One executor, one task model, one engine (recommended)

**Idea:** make the host side uniform and the controller side generic, then add CM as data plus controllers.

```mermaid
flowchart LR
  subgraph Controller
    API[API] --> DB[(PostgreSQL / SQLite)]
    ENG[Reconcile engine] <--> DB
    ENG --- C1[Host controller]
    ENG --- C2[Operation controller]
    ENG --- C3[Assignment controller]
    C2 --> D1[Agent dispatcher<br/>writes command rows]
    C2 --> D2[SSH dispatcher<br/>runs ephemeral executor]
    GW[Agent gateway<br/>claims rows for its streams] <--> DB
  end
  D1 --> DB
  GW <-->|gRPC, signed envelopes| AGR[machinarchy-agent<br/>resident mode]
  D2 -->|SSH: upload once, verify, run| AGE[machinarchy-agent<br/>ephemeral mode]
  AGR --- P[(Providers + capabilities<br/>one Go library)]
  AGE --- P
```

**Core ideas:**

1. **Executor.** The agent binary gains an ephemeral mode, for example `machinarchy-agent exec --stdio`. Over SSH, the dispatcher:
   - makes sure the right binary version is present under the state directory (upload if missing, then verify its SHA-256 and rename atomically);
   - starts it with a fixed, validated command line;
   - sends a signed task envelope on stdin and reads results from stdout.

   The same `agentv1` envelopes, capability registry and providers run in both modes. Detached runs become the executor detaching itself (`systemd-run --user` or `setsid`, as `runner.sh` does today), so `runner.sh` and argv quoting for the login shell are retired. User argv reaches `execve` directly on the host.
2. **Task.** An Operation carries `task {name, input, timeoutSeconds}`. Examples: `exec.run {argv, detach}`, `system.facts`, `service.status`, `config.observe {items}`, `config.apply {items, planFingerprints}`. The worker never looks inside the input. Policies (execution allow list, approval) are evaluated per task by a small policy table keyed by task name, not by branching on Operation kind.
3. **Dispatchers.** A `Dispatcher` port with two adapters (agent, SSH) does `Dispatch(target, task)`, `Cancel(target)`, and reports results to one result sink. Concurrency limits live in the dispatchers.
4. **One engine.** Operations become a controller kind. The Operation controller starts queued Operations, applies deadlines and approval expiry, propagates cancellation, and finishes Operations when all targets are terminal. Each step is short and level-triggered. Long-running execution belongs to the dispatchers. Every kind provides its own lister for resync (fixes F7). **One engine means one framework, not one queue:** each controller registers with its own queue, worker count, rate limit and timeout (like `MaxConcurrentReconciles` in controller-runtime); the engine shares only outbox intake, resync scheduling, leases, metrics and shutdown. **Controllers never do remote I/O:** Host connectivity checks and key scans become dispatcher probes whose results return as events (fixes F15). Probes are internal dispatcher jobs, not audited Operations. Dispatchers reserve slots per work class (probes, plans/applies, user runs) so no class can starve another.
5. **Ownership.** Operations get `owner_kind`/`owner_id`. When an Operation finishes, an outbox event wakes its owner, for example an assignment. This is the Deployment → ReplicaSet pattern from Kubernetes, without a generic API server.
6. **Agent delivery: database by default, broker optional.** Delivery is a port (`AgentDelivery`) with two engines: `database` (default) and `broker` (the existing NATS/RabbitMQ adapters). With `database`, a gateway replica records which agents it holds streams for. It claims due command rows for those agents (`FOR UPDATE SKIP LOCKED`, per-agent order by creation) and marks them delivered after the agent's acknowledgement. Wake-ups use `LISTEN/NOTIFY` on PostgreSQL, an in-process channel on SQLite, and a 1–2 s poll as a backstop. The agent's replay ledger still deduplicates. Results already go gateway → database. With `broker`, the command rows are still the source of truth and the relay publishes them as today; the broker only routes.
7. **CM on top:**
   - `Configuration` (immutable revisions) and `ConfigAssignment` (revision + selector + mode) are ordinary resources.
   - A **plan** is an Operation running `config.observe`. Its per-host result is the observed state and per-item diff, and the plan hash covers targets, diffs and revision.
   - An **apply** is an Operation running `config.apply` with the plan's per-item fingerprints. The executor re-observes each item and refuses it with `stale_plan` if the host changed since the plan.
   - The **assignment controller** creates plan Operations for drift checks and, in `enforce` mode, apply Operations subject to approval policy.
   - **Rollouts** are the assignment controller creating apply Operations batch by batch.
   - Providers live in the agent repository. The controller validates configurations against JSON schemas published in the protocol module and never runs provider code.

| Pros | Cons |
|---|---|
| Parity by construction: one provider implementation for both transports | Staged refactor (stage R) before the first CM item: worker split, task model, broker removal, executor mode |
| Fewer components than today: no broker required by default, no shell supervisor, one scheduler | Hosts need a supported OS/architecture for the executor (initially Linux amd64/arm64); others fall back to "inventory only" |
| Operation core is closed for modification: new capabilities and CM need no new Operation kinds | Executor upload adds a first-run cost per host and version (cached afterwards) |
| Approval, audit, retention and export apply to every task automatically (closes F3's approval gap) | Agent and controller releases must be coordinated through the protocol version (already needed) |
| Real `execve` for user commands; removes the POSIX-login-shell assumption | `LISTEN/NOTIFY` is PostgreSQL-specific (SQLite is single-process anyway) |
| Drift checks, rollouts and plans reuse the same lifecycle; explain follows owner links | |

**Effort and risk:** high up front, low afterwards. Every step in stage R keeps the system working and can be verified on its own (§7).

### Option C — Agent-first pull model (Puppet/CFEngine style)

**Idea:** CM requires the resident agent. The controller compiles a catalog per host (all assigned items) and sends it when it changes. The agent converges locally on a schedule and on change, and reports results. SSH is used for inventory, ad-hoc runs and installing the agent.

```mermaid
flowchart LR
  API --> DB[(database)]
  COMP[Catalog compiler<br/>per-host catalog revisions] --> DB
  GW[gateway] <--> DB
  GW <-->|catalog.update, reports| AG[agent: local scheduler + providers] --> Host[host]
  SSHX[SSH: inventory, ad-hoc runs, agent bootstrap] --> Host2[any host]
```

**Preview:** the agent runs the new catalog as a dry run and reports the diff. The controller activates the catalog only after approval.

| Pros | Cons |
|---|---|
| Best scaling and offline behavior: convergence continues without the controller | No agentless CM: loses Ansible-like adoption and conflicts with "SSH and agent hosts behave the same" |
| Controller does little per host during convergence | Two execution semantics remain (ad-hoc Operations versus autonomous convergence) |
| Mature, proven model | Fleet-wide preview is asynchronous and distributed: every agent must report its dry run before approval |
| | Approval of autonomous changes is coarse (per catalog activation, not per apply) |
| | Still needs Option B's controller clean-ups (F1–F3, F5–F9) for ad-hoc work |

**Verdict:** a strong model, but it removes agentless CM and doesn't fix the controller problems. The useful part (autonomous convergence) can be added on top of Option B later as vision phase F4: the resident executor re-applies the last approved apply task under expiry rules.

---

## 5. Comparison

| Criterion | A: extend | **B: one executor/task/engine** | C: agent-first |
|---|---|---|---|
| SSH/agent parity | Two implementations | **By construction** | Agent only for CM |
| Components an operator runs | DB + broker | **DB only (broker optional)** | DB (+ broker unless made optional) |
| Controller complexity over time | Grows per kind | **Flat (tasks are data)** | Medium |
| Lifecycle uniformity (approval, audit, export) | Per kind | **Uniform** | Split ad-hoc and catalog |
| Plan/apply fidelity (hash, stale-plan guard) | Possible, per kind | **Built in** | Asynchronous dry runs |
| Offline convergence | No | Later (F4) on the same executor | **Native** |
| Fits existing ADRs | Keeps current drift (F5, F6) | Makes the broker optional (amends ADR-059/062); aligns with ADR-018/049/057 | Conflicts with ADR-067 parity rule |
| Up-front effort | **Low** | High | High |
| Long-term cost | **High** | **Low** | Medium |

**Recommendation: Option B.** It is the only option that meets every requirement in §3 while reducing the number of moving parts. Option A is cheaper to start and more expensive to own. Option C is a later capability, not a foundation.

---

## 6. Recommended architecture in detail

### 6.1 Components before and after

| Today | Target |
|---|---|
| `controlmanager` engine (Host only) | Same engine, generic resync; controllers for Host, Operation, ConfigAssignment (later Rollout) |
| `operationworker` (scan loop + three executors) | **Removed.** Lifecycle → Operation controller; execution → dispatchers |
| `hostaccess` SSH connector + `runner.sh` | SSH dispatcher that uploads and runs the executor; host-key and target-address policy unchanged |
| `agentgateway` + `broker` (NATS, RabbitMQ, memory) | Gateway behind an `AgentDelivery` port: `database` engine by default; NATS/RabbitMQ kept as the optional `broker` engine |
| Agent: resident only, 4 capabilities | Agent binary: resident **and** ephemeral modes; capabilities plus providers |
| `operation_targets.launch/live` (detached only) | Generic per-target progress (any long task) |
| `audit_events` + `management_audit_events` | One chained audit trail |
| `ManagedResourceService` | Services per aggregate: hosts, access, operations, configuration |

### 6.2 Flow: plan, approve, apply

```mermaid
sequenceDiagram
  actor U as Operator
  participant API
  participant DB as Database
  participant OC as Operation controller
  participant D as Dispatcher (SSH or agent)
  participant X as Executor on host
  U->>API: plan assignment (revision + selector)
  API->>DB: Operation{task: config.observe} + targets
  OC->>D: dispatch observe per target (bounded)
  D->>X: signed task
  X-->>D: observed state + per-item diff + fingerprints
  D-->>DB: target results
  OC->>DB: plan finished, plan hash
  API-->>U: diff per host and item, plan hash
  U->>API: apply(plan hash)
  API->>DB: Operation{task: config.apply, planRef, fingerprints} (PendingApproval if policy)
  Note over API,DB: second person approves (ADR-066), same for every task
  OC->>D: dispatch apply (bounded, batches later)
  D->>X: signed task
  X->>X: re-observe; refuse item if fingerprint changed (stale_plan)
  X-->>D: per-item results
  D-->>DB: results; Operation finished; outbox wakes owner
```

### 6.3 Other flows

- **Ad-hoc command:** `run` creates `task exec.run`. The allow list is checked by the controller at submit and again by the executor. Approval follows the same policy table.
- **Facts:** the Host controller schedules `system.facts` tasks for every host, whichever transport it uses (vision B2–B3), and stores the results as observed facts.
- **Drift:**
  - the assignment controller creates an observe Operation per interval (`detect` mode);
  - a non-empty diff sets a `Drifted` condition with a summary;
  - in `enforce` mode it creates an apply Operation, subject to approval policy, backoff and attempt caps (F2–F3).
- **Rollout:** the assignment's strategy (batch size, canary, failure threshold, gates) makes the assignment controller create one apply Operation per batch, with an observe or health task as a gate between batches.
- **Offline agent:** commands expire as today. Later (F4), the resident executor may re-apply the last approved apply task locally until its expiry. Results are deduplicated through the existing ledger and outbox.

### 6.4 Package layout (controller)

```text
internal/domain/            principals, roles, selectors, policy types
internal/domain/resource/   Host, AccessProfile, Agent (moved from gateway), Operation (generic), Configuration, ConfigAssignment
internal/app/               one service per aggregate (hosts, access, operations, configuration, members, audit)
internal/controlmanager/    engine + controllers (host, operation, assignment)
internal/dispatch/          Dispatcher port; agent/ and ssh/ adapters
internal/agentgateway/      gRPC-facing enrolment, leases, streams; DB-backed command claim
internal/store/             one store per aggregate on store/sqlx; one audit trail
```

On the agent side, providers live beside the capabilities (`internal/capabilities`, a new `internal/providers`). Their input and output types and JSON schemas live in `protocol/agentv1`, which the controller imports for validation and display.

### 6.5 Data model changes

- `operations`: replace `kind` with `task_name`; encrypted `task_input`; add `owner_kind`, `owner_id`, `plan_ref`.
- `operation_targets`: generic `progress` (encrypted) replaces `launch`/`live`; add a `result_detail` JSON for per-item results (encrypted).
- `operation_agent_commands`: add `delivered_by` (gateway replica) and `delivered_at` for the `database` engine; the publish-state fields stay for the `broker` engine.
- New tables: `configurations`, `configuration_revisions`, `config_assignments`, and observed facts per host.
- Revisit `MaxOperationTargets` (200) against the scale profile.
- **PostgreSQL:** `TIMESTAMPTZ` and `JSONB` everywhere. The baseline is rebuilt rather than migrated (development stage, owner decision; ADR-055). SQLite keeps `TEXT` through the `store/sqlx` dialect helpers.
- Merge `management_audit_events` into the chained trail.

### 6.6 Security changes

- **Executor integrity:** the controller ships executor builds for each supported platform, with checksums from the release manifest. It uploads them over the pinned-host-key SSH channel and verifies the SHA-256 on the host before an atomic rename; content-addressed file names prevent mixing versions. Every task is a signed envelope the executor verifies, so a tampered binary is caught at the next upload check, and a forged task is refused.
- **User commands** run with `execve`, without the login shell.
- **Approval and allow lists** apply to every task through one policy table, which closes the capability approval gap.
- **No broker credential ever reaches an agent**, with either engine: the per-agent NATS JWT and the agent-facing NATS register/renew subjects are removed, which resolves F6. The broker, when used, is reachable only by controller processes.
- The **agent's identity, enrolment, leases and revocation** are unchanged (ADR-050 mTLS work continues in vision B4).

### 6.7 What does not change

API style, CLI-as-client, the selector language, the preview hash, the approval rules (ADR-066), retention and export, the outbox, leases, the signed protocol, host-key policies, the target-address policy, the two database engines and the deployment roles.

---

## 7. Migration: stage R (reshape the core)

Insert after vision stage C1 (which accepts this design) and before stage D. Each step keeps the system releasable and has one exit check. Stage A (verification) must be done first.

| Step | Change | Exit check |
|---|---|---|
| **R1 — Agent into the domain** | Move `Agent`, bindings and lease types to `domain/resource`; the gateway and `hostaccess` depend on the domain, not on each other | Import graph has no adapter → adapter edges |
| **R2 — Generic engine** | Per-kind lister and resync lease; per-controller queue, workers, rate limit and timeout; remove the hard-coded workspace; owner references and an `OperationFinished` event | A test kind resyncs without engine edits; a starvation test (flood one controller) keeps another controller's queue wait under its bound |
| **R3 — Task model** | `OperationSpec` becomes `task`; Run → `exec.run`, Capability → `<name>`; one policy table for allow list and approval; old API shapes removed at once (no legacy, owner decision); schema rebuilt in the baseline | All existing run and capability tests pass; capability tasks honor approval |
| **R4 — Dispatchers and Operation controller** | Split the worker into the Operation controller (lifecycle) plus agent and SSH dispatchers; move Host SSH checks and key scans into dispatcher probes; per-class dispatcher slots; an import test forbids controllers from importing dispatchers or transports; delete the worker's own scan, queue and lease code | `test/e2e`, `test/ha` and restart-recovery tests pass; worker package removed |
| **R5 — Database-backed agent delivery** | `AgentDelivery` port; `database` engine (gateway claims command rows per connected agent, `LISTEN/NOTIFY` wake-up) as the default; existing NATS/RabbitMQ adapters become the optional `broker` engine; remove `CredentialIssuer`, the `NATSUserJWT` field and agent-facing NATS subjects | Agent e2e and gateway-sharing HA scenario pass on PostgreSQL with no broker running, and still pass with each broker engine |
| **R6 — Ephemeral executor** | Agent `exec --stdio` mode; SSH dispatcher uploads, verifies and runs it; `exec.run` and detached runs through the executor; retire `runner.sh` and login-shell quoting | Same run results over SSH and agent for the existing run tests; detached restart tests pass |
| **R7 — One audit trail** | Fold management audit events into the chained trail | `audit verify` covers runtime-config and secret changes |

After R7, vision stage D shrinks. D3 ("executors") is done, and D4/D5 (plan and apply) become two new task names plus the assignment controller.

Order notes:
- R1–R2 are small and safe.
- R3 and R4 are the core of the change.
- R5 can run in parallel with R6 once R4 is done.
- Vision B4 (agent mTLS) is independent of R and can run in parallel.

---

## 8. ADRs to write or supersede

The numbers 068–072 below were proposals and have since been used for other decisions. Written ADRs take the next free number: "Operation lifecycle is a controller" is [ADR-074](../adr/ADR-074-one-reconcile-engine-and-dispatchers.md) (accepted 2026-12-03). "Host executor with resident and ephemeral modes" is [ADR-075](../adr/ADR-075-one-host-executor-resident-and-ephemeral.md) (accepted 2026-12-03); it differs from §9 on privilege: root goes through one socket-activated, root-owned executor service that both transports use, with its own key file and allow list, instead of a sudoers rule.

| ADR | Content | Effect on existing ADRs |
|---|---|---|
| ADR-068 Host executor with resident and ephemeral modes | One binary, signed tasks, SSH upload and verification, supported platforms | Amends ADR-028/031; replaces the runner protocol (AUDIT/10b) |
| ADR-069 Operations carry tasks | Generic task, policy table, owner references | Amends ADR-033, ADR-057 (§1–§2), ADR-066 (approval for all tasks) |
| ADR-070 Operation lifecycle is a controller | One engine; dispatchers | Amends ADR-013, ADR-030 |
| ADR-071 Agent delivery port | `database` engine by default (row claim, `LISTEN/NOTIFY`); `broker` engine optional; no broker credential to agents | Amends ADR-059, ADR-062 and ADR-065; consistent with ADR-018/049 |
| ADR-072 One audit trail | Merge management audit | Amends ADR-040 |
| (vision C2) Configuration model | Configuration, assignment, plan and apply tasks, stale-plan guard | Implements ADR-067 |

---

## 9. Risks of the recommendation

| Risk | Mitigation |
|---|---|
| Hosts that cannot run the executor (non-Linux, unusual architectures, `noexec` home) | Configurable state directory; a published support matrix; such hosts stay inventory-only, with a clear condition reason |
| Executor upload cost on large fleets. Measured 2026-12-01 on the current agent build (macOS x86_64, stripped, includes gRPC): 12.7 MB raw, 5.0 MB gzip, 3.8 MB xz; Linux builds are similar. About 2.5 GB per version for 500 hosts | Version the executor separately from the controller and bump it only when tasks or providers change; the controller supports executor N and N-1; uploads go through SSH dispatcher slots, with optional low-priority pre-staging; gzip on the wire, unpacked with `gzip -dc` (fallback: raw); temp name + SHA-256 + atomic rename, so retries are harmless; the controller records each host's version; keep two versions on disk. A build without gRPC for one-shot mode only if measurements require it; no binary packers |
| Privilege becomes coarse: CM items need root, so sudoers allows the executor binary instead of individual commands; version-named paths would break sudoers rules on upgrade | Stable executor path with checksum verification; the task allow list is enforced inside the executor too; document the trust model (same as Puppet/Salt agents) |
| Devices that can never run the executor (network gear, appliances, BusyBox) | A deliberate "limited host" profile that allows only `exec.run` over plain SSH, instead of an accidental second path |
| Less visibility on the host: logs show `machinarchy-agent exec --stdio`, not the command | The executor writes a local, owner-only log line per task (task name, Operation ID, outcome) |
| One engine shared by all kinds can starve one kind (an Operation burst delays Host reconciles); today's Host step already does SSH I/O (F15) | Per-controller queues, workers and limits (R2); no remote I/O in controllers, enforced by an import test, with Host checks as dispatcher probes (R4); per-class dispatcher slots; per-controller and per-class wait-time metrics with an alert |
| `LISTEN/NOTIFY` needs a dedicated connection and does not work through PgBouncer transaction pooling | Dedicated listener connection outside the pool; the poll backstop keeps correctness; document the pooler limitation |
| Task inputs are JSON, so type errors surface at runtime | JSON Schemas per task in the protocol module, validated at submission; generated Go types on both sides |
| Big refactor of execution (R3–R4) | Land behind the existing e2e, HA and restart tests; one step per branch; the schema is rebuilt, not migrated, during development |
| `LISTEN/NOTIFY` delivery gaps | The poll backstop keeps correctness; notifications only lower latency (same rule as the outbox today) |
| Keeping two delivery engines costs test time | The broker engine stays under the existing contract and e2e tests (ADR-065); both engines run the same delivery contract suite |
| Two repositories must move together | Tagged protocol module (vision A4); compatibility tests between the controller and the previous agent minor version |

---

## 10. Owner decisions (2026-12-01)

1. **Option B is the target.** Stage R is added to the vision.
2. **Platforms:** CM starts on Linux amd64/arm64; other platforms are added when needed. Until then such hosts are inventory-only.
3. **Broker code is kept.** NATS and RabbitMQ stay as the optional `broker` delivery engine behind the `AgentDelivery` port. The default is `database`. The F6 leftovers (agent NATS credentials, agent-facing NATS subjects) are removed in both engines.
4. **No legacy.** Old API shapes (`run`/`capability` union) are removed at once; no compatibility period.
5. **Development stage.** Code and schema can change freely; the baseline is rebuilt instead of migrated.

---

## 11. How Option B differs from today and from Kubernetes

### 11.1 From today

| Area | Today | Option B |
|---|---|---|
| Work loops | Two engines: `controlmanager` (outbox consumer, resync, pool) for Hosts and `operationworker` (its own outbox consumer, 500 ms scan, poller, relay, approval-expiry loop, pool) for Operations | One engine. Host, Operation and later Assignment controllers register with it |
| What an Operation is | A kind (`Run` or `Capability`) with a different spec, different target columns and different rules | A generic envelope around a task (`name` + input). The core never branches on the task |
| Who executes | The worker itself: SSH attached, SSH detached (via `runner.sh` + poller), agent (via relay + broker) | Dispatchers. The Operation controller only decides *what* should run; an agent dispatcher or SSH dispatcher sends it |
| Code on the host | SSH: a shell script sent per session. Agent: Go capabilities | One Go binary in both cases: resident (agent) or one-shot over SSH |
| What SSH hosts can do | argv commands only | Every task the agent can do (facts, service checks, configuration items, commands) |
| Policy (allow list, approval) | Checked in Run-specific code paths; capabilities skip approval | One policy table keyed by task name, applied at submission for every task |
| Agent command delivery | DB rows → relay → broker (durable) → gateway in the same process | DB rows → gateway claims them (default), or the same rows through the broker (optional) |
| Long-running progress | Detached-only `launch`/`live` columns | Generic per-target progress for any task |
| Relation between objects | None: an Operation does not know why it exists | Owner references: an assignment owns its plan and apply Operations; finishing wakes the owner |
| Audit | Two tables, one chained | One chained trail |

What stays the same: the API style, CLI, selectors, preview hash, approval rules, leases, outbox, signed protocol, host-key and address policy, both databases, and the deployment roles (API, control manager, monolith).

### 11.2 From Kubernetes

Option B borrows Kubernetes' **pattern** (desired state, observed state, small controllers, ownership) but not its **machinery**.

| Kubernetes | Option B | Why different |
|---|---|---|
| Generic API server stores any object kind (CRDs) | Typed tables and typed services per kind | A handful of fixed kinds; typed schemas give better validation and queries with less machinery |
| `watch` streams from etcd | Transactional outbox plus periodic resync | Same "edge-triggered, level-correct" effect without a watch cache |
| Many controller processes, each with its own client | One engine in one process role with registered controllers | Simpler to deploy and debug at the target scale |
| Deployment → ReplicaSet → Pod | ConfigAssignment → Operation (plan or apply) → per-host target | Same ownership idea; one level less, because an Operation already fans out to targets |
| kubelet on every node pulls desired Pods and reports status | Executor: resident agent (push over a gRPC stream) **or** one-shot over SSH (agentless) | Kubernetes requires a node agent; Machinarchy keeps agentless management |
| Pods run indefinitely; controllers keep them running | Tasks run once and finish; convergence is repeated plan/apply | Configuration items are checked and corrected, not kept running as processes |
| Admission webhooks enforce policy on every write | Policy table at submission and plan time (later H3/H6 policies) | Same choke point, in-process instead of webhooks |
| `kubectl apply` is declarative; no built-in plan or approval | Explicit plan with a hash, approval, and a stale-plan guard on apply | Infrastructure changes on real hosts need preview and a second person; closer to Terraform here |
| Scheduler places Pods on nodes | Selectors pick hosts; there is no placement | Hosts are given; nothing to schedule |
| Eventual consistency everywhere | Strong consistency inside one database transaction (outbox, leases, audit) | One database is simpler and stricter at hundreds of hosts |
