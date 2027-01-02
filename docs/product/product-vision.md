# Machinarchy Product Vision and Feature Roadmap

> **Status:** Accepted direction ([ADR-067](../adr/ADR-067-configuration-management-direction.md), 2026-12-01). Stages A–H are released (v0.38.2, 2026-12-11); stage J is done; stage K (web UI) is accepted (2026-12-16); stage M (change control) and §1 as written here are accepted (2026-12-24, [ADR-121](../adr/ADR-121-change-control-is-the-product.md)); stage I is backlog. [`status.md`](status.md) records what shipped.
> **Baseline:** first written against the code on 2026-12-01 (`ai/p19-config-leftovers`; `main` at 0.0.4); stage J added on 2026-12-11 against v0.38.2; stage K drafted on 2026-12-16 against v0.38.4.
> **Replaces:** `tmp/feature-roadmap.md` in the stack folder (a generic draft that did not reflect shipped work).
> **Relation to other documents:** [`status.md`](status.md) is the record of what has shipped. This document sets direction and the order of future phases. When they disagree about shipped behavior, `status.md` and the code win. Decisions live in ADRs, not here.

---

## 1. Vision

Machinarchy is **change control for Linux servers**. Run a command or change a configuration: you see exactly what will happen, the right person says yes, it is sent once, and it is written down ([ADR-121](../adr/ADR-121-change-control-is-the-product.md)).

Every change goes through five steps, whoever or whatever asks for it:

1. **Propose** — a person, a schedule, an API token or a drift check asks for a change. A command and a configuration are the two kinds.
2. **See** — the exact command and hosts, or what would change on each host, before anything is sent.
3. **Approve** — a rule says whether the right person must agree first. `enforce` means that this kind of change was agreed to beforehand.
4. **Do** — under explicit limits: batches, a canary, a stop on failure. An attempt with an unknown outcome is never repeated by itself.
5. **Prove** — who asked, who agreed, what ran, what resulted, in an audit chain.

**Strategy:** the engine for both kinds of change exists. Make the gate in front of it as good as the engine, then make configuration easy to switch on and complete for one real job (stage M). Do not rebuild Puppet, Chef, CFEngine, Ansible and Salt at once.

**For whom:** teams of about 2 to 20 people with 10 to 500 Linux servers who need to know, or to show, who changed what and who agreed. This is an assumption; the trials test it.

**Differentiators** to protect in every design:

- **Safe by default.** Nothing changes without a resolved target set, a preview, limits and an audit record. Registration and import never execute anything.
- **Approval of the change itself.** The approver sees the exact command or the difference on each host, and that is what is sent. A host that changed in the meantime is refused.
- **The host has the last word.** For work as root, the host checks each request against its own keys and its own allow list, which the controller cannot change unless the host allows it.
- **One model for SSH and agent hosts.** The same configuration applies to a host however it is reached. Commands are the exception: they run over SSH only.
- **Explainable.** For any host or configuration item you can answer: what is desired, what is observed, what changed, who or what caused it, and why something was skipped or failed.

### Scale profile (decision D6)

The first supported profile is **up to ~500 hosts per installation**: one controller process, or API and control-manager processes sharing PostgreSQL, with a measured baseline at 100 hosts. Larger profiles are planned only after measurements show what breaks. Comparisons with Puppet or Salt describe features, not scale.

### Reference products (functional benchmarks only)

| Product | What to learn | What Machinarchy does differently |
|---|---|---|
| Rundeck | Jobs, schedules and run history for people without server access | The approval covers the exact command and hosts; configurations go through the same gate |
| Terraform | What was reviewed is what gets applied | The same idea for files, packages, services and accounts on existing hosts; no cloud resources and no state file |
| Puppet / Chef | Declarative items, catalogs, dependencies, convergence reports | Smaller model, plan-first, explainable results |
| CFEngine | Autonomous agents, convergence while disconnected | Agent autonomy only under explicit expiry and authorization rules |
| Ansible | Agentless SSH, low adoption cost, idempotent modules | Persistent state, drift detection and durable Operations, not one-shot runs |
| Salt | Targeting, remote execution, event-driven reactions | Preview-bound targets, approvals and bounded fan-out by default |

---

## 2. Where we are

[`status.md`](status.md) records what has shipped. This document keeps no status table of its own, so the two cannot disagree. The gaps that shaped the phases below were assessed against the code on 2026-12-01.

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
11. **One gate** (ADR-121). Commands and configuration changes share the rules, the approval and the record, whoever or whatever asks for them. Stage M makes this true everywhere.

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
| D6 | **Scale profile** | — | **Decided 2026-12-09:** up to ~500 hosts per installation (§1), with a 15-minute drift-check interval. Not yet measured at that size; stage J5 measures it. First CM platforms: Linux amd64/arm64 (decided 2026-12-01). |
| D7 | **Protocol module** | Keep `protocol/` in the agent repo with tags; a separate `machinarchy-protocol` repo | Keep it in the agent repo with tags (already automated). Replace `replace ../machinarchy-agent/protocol` with a tagged version, and use `go.work` locally, so the controller builds on its own. Update the stack README. |
| D8 | **Brokers** | Keep NATS and RabbitMQ; keep one | **Decided 2026-12-01:** the database delivers agent commands by default; NATS and RabbitMQ are kept as the optional `broker` engine (stage R5). |
| D9 | **Secrets in configuration** | Inline values; secret references | **Secret references only.** They are resolved at apply time for that purpose (ADR-038), never stored in configuration revisions, and masked in plans and output. |
| D10 | **Offline agent behavior** | — | No item runs from a cached catalog once its approval or expiry has passed. Results are deduplicated on reconnect, using the existing agent ledger. |

---

## 5. Phases

Phases are grouped into **stages** (A–M; stages J, K and M are placed before the stage I backlog and run first; L is kept for the polish phases that follow stage K) and labelled `A1`, `A2`, … so they do not collide with the step numbers in `PLAN.md`.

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

### Stage J — Production readiness (proposed 2026-12-11; gate: owner accepts this stage and D11–D17)

Stages D–H passed their exit checks, but several were checked with simulated Hosts. HA, the root executor and the soak were often not run. Stage J proves the product that already exists before stage I adds more. It adds no features: it changes tests, CI, docs and ADRs, fixes the defects it finds, and makes the code follow decisions D14–D16. It has at most five phases. Anything else goes to stage I.

Starting point (2026-12-11):

- CI runs unit, contract and agent end-to-end tests (NATS and RabbitMQ) on SQLite and PostgreSQL 16 for every pull request.
- The HA scenarios run only after a push to `main`, and the release job does not wait for them (`.github/workflows/ci.yml`).
- The root-executor end-to-end test (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`) and the systemd suite (`test/systemd`) run only by hand (until step 89.1, which adds the `real-hosts` CI job).
- `make shellcheck` is not in CI and fails on `scripts/dev/setup-local.sh`. Running `make gosec` on its own reports older findings.
- The fleet benchmark measures 100 Hosts (`test/bench`), while D6 promises about 500. The 2 h soak (`make test-soak`) has no recorded run.
- Several breaking changes have no upgrade note yet.
- Agent-local convergence (F4) shipped without the ADR that ADR-080 §2 requires; its decisions are in a planning note outside the repository. No ADR covers drift-check cadence, enforcement limits, windows, suppression or event triggers (F1–F3, F5), or the move of secrets into workspaces (migration `000045`).
- Four ADRs differ from the code. ADR-029 rejects trust on first use, but `tofu` is a host-key policy accepted in production. ADR-037 starts production with no permitted destinations, but once a port is allowed every public address is. ADR-041's approval for widening egress cannot exist while egress is a startup setting. ADR-069 (with ADR-050 and ADR-079) says no released agent presents a client certificate, but agent v0.13.1 does.
- 28 ADRs that later ADRs amend do not name them, and several ADRs still say "Nothing here is implemented" about shipped work.

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **J1 — Docs match what shipped** | [`status.md`](status.md) rewritten as capabilities per stage A–H, each with its release and known limits; the ADR index statuses corrected against releases, and a docs test that every ADR has exactly one index row with an allowed status; a phase → pull request → release table in `docs/history/` so the ADR references to plan steps (for example "roadmap 73.2") resolve; an `Amended by` line on every amended ADR, with a docs test that each `Amends:` has its back-link; stale status text inside ADRs corrected; upgrade notes for breaking changes not yet written down | Every shipped capability and every breaking change is documented with its release, no ADR status contradicts a release, and every amended ADR names what amended it | Stage H |
| **J2 — Decisions match the code** | ADRs recording what shipped: agent-local convergence, checked rule by rule against ADR-080 §2 and with the offline window of D17; drift-check cadence, enforcement limits, windows, suppression and event triggers (F1–F3, F5); workspace-scoped secrets (migration `000045`) against ADR-026, ADR-027 and ADR-083. Amendments of ADR-029, ADR-037 with ADR-041, and ADR-069 as D14–D16 decide, with the code changes those decisions need and their tests | Every gap in the starting point above has an accepted ADR, and tests show the code does what it says | J1 |
| **J3 — Checks gate releases** | `make shellcheck` in CI and passing; `make gosec` passes, or each finding is a reviewed exclusion; the flaky `TestDetachedPollHostKeyFailureQueuesAHostRecheck` fixed; the release job waits for the HA scenarios (D11); a database created by the previous release, with data in it, upgrades and still serves its data | No release can be cut from a commit whose HA, lint, security, shellcheck or upgrade checks failed or did not run | J1 |
| **J4 — Real Hosts in CI** | The configuration path (plan, apply, drift, enforce, a rollout with a canary) runs against real systemd Linux Hosts over SSH, with the pinned and the root executor, and through a real agent, including agent-local convergence (F4); the root-executor end-to-end test and `test/systemd` run in CI (D12) | The exit checks of stages D–F pass in CI against real systemd Hosts over both transports, on SQLite and PostgreSQL | J3 |
| **J5 — Scale profile measured** | Fleet benchmark and HA soak at the D6 profile (about 500 Hosts, 15-minute drift checks) on PostgreSQL; a recorded 2 h soak; a baseline and a target for every measure in §8 | About 500 Hosts are drift-checked within 15 minutes, goroutines and memory stay flat over 2 h, and §8 has a measured baseline and a target for each measure | J3 (J4 for numbers from real Hosts) |

Owner decisions before stage J starts:

| # | Question | Options | Recommendation |
|---|---|---|---|
| D11 | **What holds a release?** | (a) the release job waits for the HA jobs on the same push (about 25 minutes longer); (b) a nightly HA run whose latest result must pass; (c) as today, HA reports only | **(a)**: the same commit is proven; the delay only affects releases. |
| D12 | **Where do real Hosts come from in CI?** | (a) systemd containers on the CI runners (`test/systemd` and the root-executor test exist); (b) virtual machines; (c) self-hosted runners | **(a)** first; move to (b) only if containers hide a defect. Record what containers cannot prove (kernel, real `sshd` hardening). |
| D13 | **What does the stage J exit mean for versioning?** | Tag 1.0 at the exit; stay at 0.x | **Decided 2026-12-15: stay at 0.x**, with the compatibility promise in [ADR-101](../adr/ADR-101-stay-at-0x-after-stage-j.md). |
| D14 | **May production use `tofu` host keys?** | (a) refuse `tofu` when the environment is production, keep it for development; (b) allow it with a startup warning; amend ADR-029 either way | **Decided 2026-12-11: (b)**, [ADR-098](../adr/ADR-098-tofu-host-keys-in-production.md). Recommended was **(a)**: ADR-029's reason (an attacker on first contact gets pinned) holds, and production already defaults to `approve`. |
| D15 | **What may production reach, and who approves widening it?** | (a) production requires `MACHINARCHY_SSH_ALLOWED_CIDRS` to be set (`0.0.0.0/0` when every public address is meant), and ADR-037/041 say egress and execution are deploy-time settings reviewed with the deployment; (b) keep public addresses allowed once a port is, and amend the ADRs to say so; (c) move egress into runtime configuration with an in-app approval | **Decided 2026-12-11: (a)**, [ADR-099](../adr/ADR-099-production-requires-ssh-allowed-cidrs.md): closes the gap with ADR-037 for one setting. It breaks installations that set no CIDRs, so it needs an upgrade note. (c) is a feature, not stage J. |
| D16 | **Should production require agent client certificates?** | (a) `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` defaults to `required` in production once every supported agent version presents one; (b) keep `optional` and only correct the ADRs | **Decided 2026-12-11: (a)**, [ADR-100](../adr/ADR-100-production-requires-agent-client-certificates.md), after checking which agent versions the controller supports; the upgrade note says to set `optional` until every agent is upgraded. |
| D17 | **How long may an agent apply a catalog without contact?** | (a) keep today's limit of up to 24 h (default 1 h); (b) a lower controller ceiling, such as 4 h, with the agent's own limit unchanged | **Decided 2026-12-22: (b), 4 h**, [ADR-095](../adr/ADR-095-agent-local-convergence.md), implemented 2026-12-22 (roadmap 120.9b): ADR-080 asks for a short window, because a withdrawal or revocation reaches an offline Host only at expiry. Decide it in the agent-local convergence ADR (J2). |

After stage J, stage K runs; stage I items are picked by demand, one phase each.

### Stage K — Web UI (accepted by the owner 2026-12-16; D18 decided 2026-12-16; K8: D20 decided, ADR-110 accepted)

Every action is reachable through `/api/v1` and the CLI, but the steps where a person must look and judge (a host key fingerprint, run output across hosts, another person's change) are hard in a terminal. Stage K adds a web UI that is one more API client (ADR-102 §3): the same session, the same RBAC, only endpoints that exist. The first release reads everything a member may read and does five things: add a host, check its key, start a run, follow its output, approve or reject a change (ADR-102). Editing stays in the CLI until K8. The frame and colours follow ADR-103 and [`docs/brand/`](../brand/README.md), workspaces stay hidden (ADR-104), and the stack is React, TypeScript and Vite embedded in the server (ADR-105). The [web UI design file](https://claude.ai/artifact/6Ri8aQroe6pYaAfRWGbVJ9) holds every screen; it is private to its owner.

Starting point (2026-12-16):

- `main` has no web UI and no Node build step.
- ADR-102 to ADR-105 are accepted (D26–D28 and the stack).
- A K1 thin slice exists, not yet merged, on branch `stage-k1-thin-slice`: sign-in, the app frame, Hosts list, Host detail, a Run drawer with live output; Server-Sent Events for hosts and Operations; `make build`, CI and the Dockerfile build the UI with Node 22.12+. HA checks have not run on it.
- An earlier stage K draft with a screens-per-phase table and questions D18–D25 is cited by ADR-102 and ADR-103 but is not in the repository. The phases and questions below restate what the ADRs fix and propose the rest.

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **K1 — Thin slice** | `web/` app embedded with `go:embed`, its own content security policy; sign-in; top bar, tabs and collapsible section sidebar; Hosts list and Host detail; a Run drawer for an allowed program with argument boxes and live output over Server-Sent Events; Node in `make build`, CI and the Dockerfile; a test that refuses colour literals in the UI's styles | A member signs in to a binary built by `make build`, opens a host, runs an allowed program on it and watches its output arrive live; CI builds and tests the UI; streams end within the request deadline and on shutdown | Stage J |
| **K2 — Run templates** | A run template (D18): a named, versioned program, argument schema and default target, created through the API and CLI and audited; the Run drawer offers templates before raw programs | A run started from a template in the UI records the template and revision in its Operation and audit event, and a member without the run permission sees the button disabled with who can use it | K1, D18 |
| **K3 — Follow a run** | Runs list; a run page with output split by host and a status per host; **Retry failed hosts**; output bounded as the API bounds it | A run on several hosts where one fails shows each host's output live; retry starts a new run on only the failed hosts and links the two | K1 |
| **K4 — First check in five minutes** | First visit ("Start here"); **Add a host** with **Test connection** (what `machinarchy hosts check` checks); **Check a host key** by comparing the fingerprint's last characters (as `hosts trust`); the first successful check; empty states with the calm-moment lines (ADR-103 §3) | A new user reaches a first read-only check in the browser in about five minutes, tested by hand with two people (ADR-102) | K1, K3 |
| **K5 — Approvals** | Approvals page; the "Needs you" bell; approve or reject a waiting change with its plan shown, on a 390 px phone screen too; RBAC-disabled buttons say who can act | A second member approves a held apply from a phone-width browser, the apply proceeds, and the approval is audited exactly as the same approval made through the API | K3 |
| **K6 — Read the configuration** | Read-only Configurations, Assignments and drift, Plan and apply, Rollouts with canary batches, Policies and compliance; each page shows the CLI command for its actions | Every Configuration-tab screen in the design file shows live data for a Reader, and no page sends a write | K1 |
| **K7 — Read automation and settings** | Read-only Workflows, Schedules, Groups and relationships; Settings › Workspace (members, SSH access and secret names, agents, audit) and Settings › Server; search (⌘K); not found, no permission and server-problem pages | Every Automation and Settings screen in the design file shows live data for a Reader, secret values never reach the browser, and ⌘K finds hosts, runs and pages | K1 |
| **K8 — First editing forms** | Editing for the kinds the owner picks by demand (D20); each form validates on the server and every change still goes through plan, approval and audit | The chosen kinds can be created and changed in the UI with the same validation, plan and audit as the CLI, shown by tests on both | K4–K7, D20 |

K1–K7 make up the first UI release of ADR-102; K8 is the first change to that scope.

Owner decisions still open (numbers to be checked against the earlier draft's D18–D25). D18 was decided on 2026-12-16; D20 was decided on 2026-12-21; D19 blocks no phase:

| # | Question | Options | Recommendation |
|---|---|---|---|
| D18 | **What is a run template?** | (a) a server resource: a named, versioned program with an argument schema and a default target, created by the API and CLI and audited; (b) a saved form kept in the browser; (c) a Configuration item | **(a)**: the server checks arguments and records which template a run came from; (b) cannot be shared or audited, and (c) mixes one-off runs into desired state. Needs its own ADR. **Decided 2026-12-16: (a), [ADR-106](../adr/ADR-106-run-templates.md).** |
| D19 | **Is an MCP server part of stage K?** | (a) yes, a phase after K5 that exposes the read API and runs to AI agents; (b) no, it stays in stage I with the other interfaces | **(b)**: stage K is the UI; an MCP server is another API client with its own security questions, and stage I's rule (demand first) fits it. |
| D20 | **Which editing forms come first in K8?** | Configurations and assignments; members and invitations; schedules; access profiles and secrets | **Decided 2026-12-21: Configurations and assignments first** ([ADR-110](../adr/ADR-110-web-ui-editing-forms-for-configurations.md), accepted); then schedules, members and invitations; secrets last, with a review of their own; access profiles through ADR-108. |


### Stage M — Change control (accepted 2026-12-24; D29 is still to be decided before M3, D31 before M8)

Stages D to K built the engine for both kinds of change. Stage M makes the gate in front of it as good as the engine, then makes configuration usable for one real job. It adds no item types and no workflow features.

The stage is done when one story works on real hosts, from the browser or the CLI: change the nginx configuration on ten servers, see the difference on each host, have a second person approve it, try one server, do the rest, restart nginx where its file changed, and read afterwards who asked, who agreed and what happened.

Starting point (2026-12-24, v0.53.0):

- Approval is off until it is set. It knows the number of hosts and the program's name, not the environment or the arguments, and changing it needs a restart. `sh -c uptime` starts at once where `uptime` waits, if the execution policy allows `sh`.
- Four places decide an approval, and only owners may give one. An owner can add an account, make it an owner and approve with it.
- Nothing in the product writes the lines a configuration needs in a host's allow list. `hosts prepare` accepts a bare `config.apply`, which allows nothing on the host, and it always needs a second owner.
- A changed file does not restart its service, and an `enforce` assignment cannot be rolled out in batches.
- The plan, the preview, batches with a canary and a health gate, and the audit chain work.

| Phase | Scope | Exit check | Depends on |
|---|---|---|---|
| **M1 — One person cannot be both** (done 2026-12-25, released in 0.56.0) | An account that the requester added or made an approver cannot approve that person's changes for a set time (D30); a membership stores who added it, who last changed its role, and when; one check used in all four places; a warning at every production start without an audit anchor | Adding an account, promoting it and approving with it is refused for a run, a rollout, a workflow run and an `enforce` assignment, on SQLite and PostgreSQL | D30 |
| **M2 — Configuration can be switched on** (done 2026-12-24, released in 0.54.0) | A command that prints the allow-list lines an assignment needs on each host; `hosts prepare` refuses `config.observe` and `config.apply` without a scope and says why | An end-to-end run that uses only the printed lines reaches a compliant host, over SSH and through an agent | — |
| **M3 — Rules that know the change** | Approval rules as a versioned resource (D29): environment, command with arguments, task, number of hosts; one function decides in all four places; the settings of today become the first revision; the preview says whether a change waits, why, and whether anybody can approve it (`PLAN.md` 125.1) | With one set of rules, `systemctl status` starts and `systemctl restart` waits in production, for a typed run, a template, a schedule and a workflow step; the preview says the same as the submission | M1, D29 |
| **M4 — The right people decide in time** | A role that may approve and not run, for the workspace or one environment (D30); one signed webhook for a waiting or failed change (`PLAN.md` 109.2–109.5) | A person who is no owner approves a production change from the link in the message, and cannot start one | M3 |
| **M5 — A stolen password is not enough** (built 2026-12-26, released in 0.62.0) | A second factor for owners, and a fresh code before execution or the network rules are widened (`PLAN.md` 104) | An owner signs in with a code and recovers after losing the device; widening execution without a fresh code is refused | — |
| **M6 — Hosts are prepared from Machinarchy** (built 2026-12-29: released in 0.62.0 for two owners, in 0.63.0 for one owner and with the command after an import; not tried on a real server) | `hosts prepare` takes scopes, adds to the host's list instead of replacing it and shows the list before and after; an owner alone may use it with a fresh code (the first part of `PLAN.md` 117) | From an assignment to a compliant host without editing a file on that host, with one owner and with two | M2, M5 |
| **M7 — A changed file restarts its service** | A service item may name the files it depends on; the restart is remembered on the host before the file changes; needs its own ADR and a change in the agent repository | A changed nginx file restarts nginx once; stopping the executor between the two does not lose the restart; protected units stay protected | M2 |
| **M8 — A new revision reaches enforced hosts in batches** | Each host has its own effective revision, which moves when its batch is released (D31) | A canary that fails stops the rollout; the hosts not released yet stay enforced on the earlier revision | M3 |

Order: the open work of `PLAN.md` (144, 147, 109, 142, 141 and 130) comes first. The small trial (`PLAN.md` 128.6) can start now. M1 and M2 are fixes and may run beside it; M5 is built before the trial too (owner, 2026-12-25); M3, M4 and what follows start after its findings are in (`PLAN.md` 129) and may change with them. What `PLAN.md` lists after 130, such as the demo, company sign-in and the comfort phases, comes after stage M, unless the trial asks for it earlier. AI agents that propose changes (`PLAN.md` 131) need M3, M4 and M5.

If nobody outside the project keeps using it after the trials, stop here and look at §1 again before building more.

Owner decisions:

| # | Question | Options | Recommendation |
|---|---|---|---|
| D29 | **How are approval rules written?** | (a) a versioned resource with a closed set of conditions, the strictest matching rule wins; (b) more startup settings; (c) an expression language or an outside policy engine | **(a)**: it can be shown in a preview, audited and changed without a restart. (b) can do none of these; (c) is more than an approver can read. |
| D30 | **Who may approve?** | (a) owners only, as today; (b) a role of its own, and an account the requester added or promoted waits before it may approve that person's changes; (c) two approvers for everything | **Decided 2026-12-24: (b)**, with 7 days and an exception for the first day of a new server. How it works is [ADR-122](../adr/ADR-122-accounts-one-person-set-up-count-as-one.md) (accepted 2026-12-25). An owner stays trusted with everything: this makes a way around slow and visible, not impossible. |
| D31 | **How does a new revision reach `enforce` hosts?** | (a) all at once, or by switching to `detect`, rolling out and switching back, as today; (b) in batches, with an effective revision for each host | **(b)**: the mode that keeps hosts correct should not be the only one without a canary. |
| D32 | **Do NATS and RabbitMQ stay (D8)?** | (a) keep both; (b) remove both after one release of warning | **(b)**: the database delivers by default, and no measurement asks for a broker. Blocks no phase. |

### Stage I — Ecosystem (backlog, demand-driven)

Not phased yet. Each item becomes its own phase only when there is demand:

- **Identity and tenancy:** multiple workspaces (already planned in `status.md`), SSO/OIDC/LDAP.
- **Secrets:** external secret managers, credential expiry and automatic rotation.
- **Agent:** staged upgrades, upgrade channels, upgrade verification and recovery.
- **Event-driven automation:** rules that react to events (host unhealthy, agent disconnected, service stopped, disk threshold, certificate expiry, drift, new enrolment, failed operation) with deduplication, cooldowns, loop prevention, bounded concurrency, authorization, action allow lists and audit.
- **Platforms and sources:** more operating systems, Windows, network devices, cloud inventory (AWS, GCP, Azure).
- **Security content:** full CIS profiles, vulnerability-aware package inventory, certificate renewal integration.
- **Scale:** multi-controller HA beyond the existing leases, only after the scale profile is measured.
- **Interfaces:** topology visualization (the web UI is stage K), provider SDK (after the provider contract has been stable for two releases).
- **Experimental:** AI-assisted diagnostics (only after `explain` exists), cost-aware scheduling.

---

## 6. Postpone or avoid

- New item types, templating, workflow features and compliance packs while stage M is open (ADR-121).
- Creating machines or cloud resources; Machinarchy starts where a server exists.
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

Baselines and targets: [operations](../operator/maintenance.md#product-measures-baselines-and-targets).

- time from install to the first managed host;
- share of repeat applies that correctly report no change;
- time to detect drift;
- time to understand a failed Operation from `explain` output;
- share of disruptive changes made with plan, limits and gates;
- tested host count and concurrency on SQLite and PostgreSQL;
- agent reconnect and result-recovery success after outages.

---

## Appendix — coverage of the earlier draft

Every checklist item and section of `tmp/feature-roadmap.md` (128 checklist items) and where it lives now. "Done" means shipped as of 2026-12-01.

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
