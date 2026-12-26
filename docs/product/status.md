# Machinarchy Product and Engineering Roadmap

> Future product direction (change control, with configuration management as one kind of change) is set in [`product-vision.md`](product-vision.md), [ADR-067](../adr/ADR-067-configuration-management-direction.md) and [ADR-121](../adr/ADR-121-change-control-is-the-product.md). This file stays the record of shipped status.

Status refers to shipped behavior, not intent. The product is a self-hosted control plane for SSH hosts and `machinarchy-agent` hosts: inventory, bulk import, and command execution as managed Operations (default-off, previewed, audited).

## Product direction

Make it straightforward and safe for operators to inventory, verify, and eventually operate fleets of 10–100+ SSH hosts. Preserve a credible path to larger fleets by measuring latency, database contention, SSH fan-out, and failure behavior before adding distributed components.

Design principles:

- Keep a modular monolith with explicit domain, service, transport, and storage boundaries.
- Treat authentication, authorization, network egress, secrets, and audit as core capabilities, not deployment afterthoughts.
- Make inventory import and remote execution explicit operations with bounded work, cancellation, and per-host outcomes.
- Prefer safe, repeatable operations and clear previews over implicit side effects.
- Add infrastructure only for a defined reliability or scale requirement.
- Never execute commands as a side effect of registering or importing hosts.

## Near-term tenancy and authorization direction

For the current single-team product, treat one Machinarchy installation as one shared tenant. Environments such as `development`, `staging`, and `production` organize inventory; they are not separate customer workspaces or authorization boundaries by themselves. Apply a simple installation-wide RBAC policy:

- **Reader:** read inventory and operational records.
- **Operator/Writer:** reader access plus inventory changes.
- **Owner/Admin:** operator access plus account, token, and other administrative controls.

Accounts in one installation now share a default workspace (workspace 1): self-registered accounts join it as `reader`, the first owner comes from the bootstrap configuration, and owners promote others through the members API. The workspace key stays as an internal single-tenant boundary so multiple workspaces can return later; do not require customers to manage multiple workspaces or treat each environment as a workspace. Databases created before the single baseline schema are refused at startup (see `docs/operator/threat-model.md`), so no supported database holds per-account workspaces and no consolidation path is planned.

Do not grant elevated roles merely because someone can self-register. Define a trusted bootstrap/provisioning path and assign each account its installation-wide role through that path. Environment-specific roles and access lists are deferred until there is a concrete need for different users to access different environments.

Planned direction (owner, 2026-12-01): the default workspace stays, and the ability to add further workspaces (with their own members, roles and policies) is a planned later feature, not shipped yet and not scheduled in the current plan. Organizations may then have separate workspaces, member invitations and role assignment, and possibly environment-level policies. That future feature must be designed as an explicit organization lifecycle and authorization model, rather than emerging from account signup. Before changing the shipped workspace behavior, provide a reviewed migration that identifies which existing workspace's data becomes shared; never silently merge independently owned workspaces.

## Shipped capabilities by stage

Stages are defined in [`product-vision.md`](product-vision.md) §5; versions are in [`CHANGELOG.md`](../../CHANGELOG.md). Everything below is released (latest: v0.38.2, 2026-12-11). Known limits are what was recorded when each stage closed. Several stage exit checks used simulated Hosts or local systemd containers, and the HA scenarios (`test/ha`) and the 2 h soak were often not run; stage J closes those gaps.

| Stage | Released | Capabilities | Known limits |
| --- | --- | --- | --- |
| A — Verify the foundation | v0.1.0–v0.1.2 | Unrun checks run (e2e, PostgreSQL contract suite, HA scenarios), work merged and released, docs corrected, protocol module pinned to a tag, PostgreSQL benchmark baseline; audit anchoring, run approval and credential rotation (v0.1.0) | |
| B — Finish the host platform | v0.1.1–v0.2.6 | Failed-login audit, SSH-target and SQLite-manager gap fixes, agent mTLS with binding epochs and capability approval, host facts (OS, disks, interfaces, packages, custom facts, history), targeting by facts, one-command agent install, named groups, idempotency keys, output masking, opt-in retry, scheduled runs | Agent client certificates are optional by default; B10 benchmarks on real hosts are not recorded here |
| C — Decide the configuration model | v0.2.7 | Decision stage: ADRs for the execution and configuration models (no feature) | |
| R — Reshape the core | v0.3.0–v0.8.0 | One generic control-loop engine, task model, at-most-once dispatch with split dispatchers, database-backed agent delivery, verified ephemeral SSH executor, one audit trail for configuration and secrets | Breaking: databases from 0.2.7 or earlier, then each baseline up to 000017, must be recreated |
| Privileged executor (extra) | v0.9.0 | Privileged tasks, root service routing, `hosts prepare` | Root service not tried on a non-container systemd host; `hosts prepare` cannot write the `config.*` scope lines (`assignments allow-list` prints them) and replaces the allow list |
| D — Configuration vertical slice | v0.10.0–v0.13.0 | Configurations and assignments, `file` items, plan and apply over SSH and agent, secret references | Exit confirmed on local systemd containers, not in CI; secret retirement does not check revisions; only the latest apply of a plan is readable |
| E — Core item types | v0.14.0–v0.18.0 | `directory`, `package`, `service`, `user`/`group` items; item dependencies (`requires`, ordering, skipped results) | Account items need fixed uid/gid in e2e; other types (`repository`, `cron`, `sysctl`, …) are not built |
| F — Drift and convergence | v0.19.0–v0.23.0 | Drift detection (15 min default), enforce mode, flapping suspension, maintenance windows, suppression, agent-local convergence with signed catalogs, event-triggered checks | Not tried against a real agent; history row written outside the plan transaction; no API/CLI view of enforcement attempts; fixed 5 min event cooldown |
| Hardening (extra) | v0.24.0–v0.24.1 | Process logging with level override, HTTP API and agent gateway hardening | Non-JSON bodies get 415, cookie writes need `Origin`, browser sessions end |
| G — Safe rollouts | v0.25.0–v0.29.0 | Batched rollouts with pause on failure, canary batches and health gates, approval, batch limits, rollback; versioned workflows with parallel stages, conditions, approval and compensation (API and `machinarchy workflows`) | HA not run; exit checked with simulated Host results; a held apply is approved one Operation at a time; no workflow deletion or scheduling, no Host maintenance state; listing rollouts not built |
| H — Governance and explainability | v0.30.0–v0.37.0 | Explain API/CLI, provenance, detect-only and enforced Config Policies, Git source, Host relationships with impact analysis, compliance baseline packs and reports, review evidence, promotion and rollback | Not tried on real Hosts |
| Review follow-ups (extra) | v0.38.0–v0.38.2 | Workspace-scoped secrets, composition and contract tightening, bounded agent rate limiters, leak checks, pprof, soak harness | Breaking in 0.38.0 (see [`CHANGELOG.md`](../../CHANGELOG.md)); HA and the 2 h soak not run; lease fence still uses the wall clock |

## Current-state assessment

### Verified capabilities

- Separate API, control-manager, monolith, and CLI entry points exist; the agent is a separate repository reached through the agent gateway.
- Echo HTTP API, JWT authentication, SQLite and PostgreSQL adapters, versioned SQL migrations, NATS JetStream event plumbing, agent command delivery from the database by default or through an optional broker (`MACHINARCHY_BROKER_ENGINE`: `nats`, `rabbitmq`; ADR-062, ADR-082; RabbitMQ is tested against a live server in CI: contract, `amqps` and agent end-to-end, ADR-065), health endpoints, Prometheus metrics, and OpenTelemetry HTTP/NATS instrumentation exist.
- SSH host keys follow the `tofu`, `approve`, `pinned` or `ca` policy and fail closed on a mismatch. The SSH client uses the Go SSH library, applies timeouts/cancellation, and caps captured command output.
- SSH operations have a process-local concurrency limit. Host credentials are encrypted by the storage adapters and omitted from ordinary host JSON responses.
- Environments, managed Host list/create/update/delete, Operation history, and CLI context configuration are present.
- Workflows (ADR-088): versioned stages of steps run over Hosts in batches, with parallel stages, conditions, approval steps and declared compensation, through the API and `machinarchy workflows` (released in v0.29.0; see the stage table above for limits).
- Accounts are assigned a workspace; inventory and Operation queries are workspace-scoped. Human JWT access rechecks current membership on each request.
- Workspace owners can issue operator or reader API tokens. Tokens are random, shown once, stored as SHA-256 hashes, expire within 365 days, and can be revoked immediately. API token permissions are intersected with the user's current workspace role.

### Verified gaps and risks

- The installation uses one shared workspace. Owners can list members and change roles through `/api/v1/members` (never leaving the workspace without an owner); owners can also remove a member (`DELETE /api/v1/members/{id}`, which deletes the member's API tokens); owners can invite people by email (`POST /api/v1/members/invitations`, ADR-060: single-use hashed token, 8 hours, reader or operator); the invitee accepts with `machinarchy login SERVER --invite`; owners can also add a person without email (`POST /api/v1/members`, a one-time activation token for a locked account, 24 hours, reissued with `POST /api/v1/members/{id}/link` only while the account has no password); the web UI has the page Members for this and `/join`, where a link opens (ADR-130); there is still no workspace switching. Role changes and removals are recorded in the audit trail. API tokens provide the automation identities.
- Public account signup defaults off in production and on in development. When enabled, each new account joins the one shared workspace with the reader role; owners come from the bootstrap flow or a role change (`internal/store/accounts/accounts.go`).
- Workspace authorization is covered by SQLite integration tests, and migrations and repositories by the shared store contract suite on SQLite and PostgreSQL; exhaustive HTTP denial-path coverage is still outstanding.
- Managed hosts, Access Profiles and Operations are listed with keyset pagination. Bulk import exists: `POST` batch registration (max 100, `validate_only`, per-host outcomes) and `machinarchy hosts import FILE` (YAML, CSV, `~/.ssh/config`, Ansible inventories; preview before apply). Host names are unique per workspace.
- Commands run as managed Operations (`POST /api/v1/managed/operations`, CLI `run`) when execution is enabled. The agent lives in a separate repository; the controller side is the agent gateway (gRPC, ADR-059) and agent capabilities run as Operations (ADR-057). Facts from successful `system.facts` runs are stored per host, shown on host detail and optionally refreshed ([operations](../operator/observability.md#host-fact-refresh)); SSH hosts report basic facts through a built-in read-only collector (refresh is a separate opt-in). Selectors test both with `facts.` keys.
- The control-manager reconciles Hosts (`internal/controlmanager`), and Host changes commit with a transactional outbox event (ADR-017); a consumer Inbox table does not exist.
- The SSH capacity limit is process-local (separate for runs and for Host checks). Multiple Control Manager (and, for on-demand checks, API) replicas multiply the effective limit. Credential rotation is implemented as manual, owner-only repointing to a secret version (ADR-064); external secret references remain undesigned. An append-only, hash-chained audit trail for inventory and access changes is implemented; authorization denials (`authz.denied`) are audited, as are failed logins of existing accounts and rejected tokens tied to a workspace (both rate-bounded; unknown accounts and unattributable tokens are only logged or counted), and an optional off-database anchor sink (ADR-063: `file` or `http`, `audit verify --anchors`) is implemented; export and owner-run retention (`audit export`, `audit prune`, ADR-061) are. The SSH target address policy and DNS-rebinding-safe dialing (`pkg/netpolicy`) are implemented; only listed TCP ports are dialed (`ssh.allowedPorts`; a new server lists 22, ADR-117) and the address and port are re-checked on every dial, and registration, import and update refuse a denied IP literal or numeric port. Hostnames are checked only at dial.
- The repository still has sparse test coverage outside the authorization baseline. A shared store contract suite (users, members, hosts, uniqueness, environments, API tokens, migrations) runs on SQLite and, when configured, PostgreSQL, and CI provisions a PostgreSQL service for it. CI requires the PostgreSQL half to run and pass. A 100-host control-plane benchmark (`test/bench`) has SQLite and PostgreSQL baselines ([operations](../operator/maintenance.md#100-host-baseline-on-postgresql)); real-host runs are outstanding.

## Architecture decisions

1. **Keep the modular monolith.** Existing command entry points already separate deployment roles. Preserve shared domain and service code; split processes further only when measured scale or fault-isolation requirements justify the operational cost.
2. **Keep ports at real boundaries.** Domain/service interfaces isolate HTTP, SSH, event broker, and SQL implementations. Avoid interfaces that only wrap a single internal function without a testing or evolution benefit.
3. **Enforce workspace authorization at the storage boundary.** Users have workspace membership and owner/operator/reader roles. Host, environment, job, history, and API-token reads and writes carry workspace identity into repository queries. API tokens are workspace-bound, least-privilege credentials whose effective permission cannot exceed the current membership role. Do not implement isolated `owner_id` columns that leave alternate access paths unscoped.
4. **Keep SSH as a transport adapter.** Retain the Go SSH implementation and strict host-key pinning. Define address/egress policy, identity rotation, and secret references before adding discovery or broad execution.
5. **Keep event delivery distinct from job execution.** NATS JetStream currently carries control-plane events. Do not use it as a general-purpose job scheduler until delivery, idempotency, retries, cancellation, and recovery guarantees are defined.
6. **Treat SQLite as single-instance storage.** Use SQLite for local/single-process installations; use PostgreSQL for API/control-manager processes sharing state. Do not promise multi-writer behavior from SQLite.
7. **Use previews and explicit approval for fleet changes.** A future fleet operation should resolve targets before dispatch and return the exact selected host set before execution when the operation is destructive or broad.

## Reference-system evaluation

Machinarchy should reuse the problems solved by established tools without copying their internals or terminology:

- Salt demonstrates flexible host targeting by identity, labels/grains, lists, and compound selectors. Machinarchy targets by ID, name, environment, built-in fields, and validated labels through a deliberately small selector language (AND-only requirements, set membership, simple wildcards, no regular expressions or OR/NOT grouping), with preview and authorization semantics settled before any execution exists. [Salt targeting reference](https://docs.saltproject.io/en/3008/topics/targeting/index.html)
- Ansible emphasizes repeatable task execution and separates changed-state notifications from ordinary tasks. Machinarchy should require idempotency declarations or safe retry semantics for reusable workflows; arbitrary shell commands must remain explicitly non-idempotent unless proven otherwise. [Ansible playbooks and idempotency](https://docs.ansible.com/projects/ansible-core/devel/playbook_guide/playbooks_intro.html) and [handlers](https://docs.ansible.com/projects/ansible/latest/user_guide/playbooks_handlers.html)
- Terraform shows why shared infrastructure state needs concurrency protection, secure storage, and an inspectable plan before applying changes. Machinarchy should add operation previews, durable audit records, and conflict control before concurrent fleet mutation. [Terraform state](https://developer.hashicorp.com/terraform/language/state) and [state locking](https://developer.hashicorp.com/terraform/language/state/locking)

These are functional references only. Machinarchy remains SSH-first and should avoid duplicating another product's control plane or introducing a new DSL until concrete workflows demand it.

## Milestones

### Phase 0 — Assessment and architecture

- **Objective:** Establish an evidence-based baseline, risk ordering, and target boundaries.
- **Scope:** Repository and dependency review; current behavior inventory; architecture decisions; roadmap and security assessment; production signup default.
- **Prerequisites:** None.
- **Deliverables:** This roadmap, `docs/operator/threat-model.md`, architecture updates, signup setting and handler guard.
- **Acceptance criteria:** Implemented and planned features are distinguished; the highest-priority known access risk and residual limitation are stated; production signup is disabled unless explicitly enabled; tests cover configuration defaults and the route guard.
- **Security considerations:** The signup change reduces public account creation but does not grant or enforce per-resource privileges.
- **Tests required:** Configuration tests for development/production/override/invalid values and an HTTP handler test for disabled signup.
- **Status:** Completed for the initial assessment. Revisit when authorization and import designs are approved by implementation evidence.

### Phase 1 — Reliable host inventory and authorization

- **Objective:** Make inventory durable, bounded, correctly scoped, and safe to query or mutate.
- **Scope:** Workspace and membership model; owner/operator/reader capabilities; workspace-scoped hosts, environments, jobs, and metrics history; host-to-environment scope validation; API-token issue/list/revoke; deterministic migration of existing rows.
- **Prerequisites:** Choose a trusted owner for legacy data and take a verified database backup before the migration.
- **Deliverables:** Domain authorization contracts, SQLite/PostgreSQL migrations, workspace-aware repositories and HTTP handlers, hash-only API tokens, token lifecycle endpoints, security guidance, and cross-workspace integration coverage.
- **Acceptance criteria:** Protected API paths carry workspace identity into storage; missing membership blocks JWT requests; API token role is capped by current membership role; token expiry/revocation takes effect on the next request; cross-workspace resource lookups are non-disclosing; legacy rows have one deterministic owner.
- **Security considerations:** Prevent broken object-level authorization on indirect routes and references; keep API-token secrets out of storage and logs; preserve backup data; do not accept credentials that can grant a role higher than their issuer.
- **Tests required:** Role/permission tests; SQLite migration and repository isolation tests; API token expiry/revocation tests; HTTP allow/deny tests; PostgreSQL migration and integration tests.
- **Status:** Core authorization and token lifecycle implemented. A bootstrap-owner flow and owner-only member role management are implemented. Member invitation/removal (ADR-060), audit export and owner-run retention (ADR-061) and keyset pagination are implemented. The store contract suite runs on PostgreSQL in CI (required), and HTTP denial-path tests exist (Phase 13).

### Phase 1 follow-up — Shared installation and global roles

- **Objective:** Make the current single-team installation usable by multiple accounts without turning environments into tenant boundaries.
- **Scope:** One shared default workspace per installation; installation-wide reader/operator(owner-admin) roles; trusted account provisioning and role assignment; preserve workspace-scoped storage as the internal tenant boundary; defer per-environment ACLs.
- **Prerequisites:** Decide how an operator bootstraps the first owner and creates or promotes additional accounts. Review existing workspaces and data ownership before migration.
- **Deliverables:** A safe provisioning/role-assignment flow, migration plan for existing account workspaces, updated signup behavior, and docs distinguishing environment grouping from tenant isolation.
- **Acceptance criteria:** Authorized accounts in one installation see the same inventory; each request still enforces the caller's assigned role; self-signup cannot grant operator/admin privileges; environment IDs cannot bypass installation-wide authorization; no existing workspace data is merged without explicit operator selection and backup.
- **Security considerations:** Keep owner/admin assignment privileged; preserve server-side authorization for every route and storage query; document that environments alone do not isolate access.
- **Tests required:** Multi-account shared-inventory integration tests; reader/operator/admin allow/deny matrix; signup/provisioning privilege tests; migration tests proving explicit ownership selection and no accidental data loss.
- **Status:** In progress. Implemented: one shared default workspace, read-only self-registration, a bootstrap owner from configuration (no built-in credential), and owner-only role management with last-owner protection. Invitations, member removal, audit retention and export are now implemented (Phases 2 and 3 of the current plan). Legacy per-account workspace consolidation is not needed: pre-baseline databases are refused at startup. Multi-account HTTP integration tests for the shared inventory exist (Phase 13).

### Phase 2 — Bulk onboarding

- **Objective:** Import many hosts safely with clear partial-success semantics.
- **Scope:** Start with bounded synchronous batch registration for small files/requests; evaluate YAML/CSV only after a stable host schema; define validate-only and dry-run modes, deduplication keys, per-record outcomes, and idempotent re-import behavior. Add asynchronous jobs only if measured request duration requires them.
- **Prerequisites:** Phase 1 identity, authorization, validation, and duplicate rules.
- **Deliverables:** Versioned import schema, batch API/use case, CLI import command, bounded worker pool, resumable job model only if required, per-item result report.
- **Acceptance criteria:** A malformed or unreachable record does not erase successes unless atomic mode is explicitly selected; repeated imports produce documented outcomes; cancellation stops queued work and reports completed/in-flight items; maximum concurrency and memory are bounded; no command executes during registration.
- **Security considerations:** Enforce body/file size limits, reject unsafe YAML features, sanitize errors, constrain egress, and audit who imported which records.
- **Tests required:** Table-driven malformed/duplicate/partial-failure tests, cancellation and concurrency-limit tests, parser fuzzing, and representative 100-host import benchmark.
- **Status:** In progress. Bounded synchronous batch registration (max 100, partial success, `validate_only`, duplicate detection, bounded workers, sanitized per-record errors) is implemented. YAML/CSV import (`hosts import`, size limit, parser fuzz target, preview before apply) and per-host chained audit events (who registered which host) are implemented. A 100-host control-plane benchmark exists (`test/bench`, SQLite and PostgreSQL, no real hosts). Not done: resumable asynchronous imports. Host uniqueness is enforced in the database.

### Phase 3 — Secure SSH connectivity

- **Objective:** Make trust, authentication, and connectivity checks operable at fleet scale.
- **Scope:** Preserve current pinned fingerprint checking; add an explicit validation endpoint (fingerprint acquisition/rotation is built), and credential references/rotation interface. Define address policy and safe DNS resolution/dial behavior.
- **Prerequisites:** Phase 1 authorization and target validation; operator workflow for trust bootstrapping.
- **Deliverables:** SSH transport contract, trust lifecycle, egress policy configuration, structured error taxonomy, bounded check operation, and operational guidance.
- **Acceptance criteria:** Unknown or changed host keys fail closed; checks have caller and server timeouts; cancellation releases connections; credentials never appear in logs or API responses; private networks work only under the chosen explicit policy; per-host failures are independently reported.
- **Security considerations:** Mitigate MITM, SSRF, DNS rebinding, credential leakage, and lateral movement; test private, loopback, link-local, and public destinations under policy.
- **Tests required:** SSH integration tests with ephemeral test servers and host keys, cancellation/resource cleanup tests, host-key rotation tests, address policy tests, and race detector.
- **Status:** In progress. Implemented: host-key policies (`tofu`, `approve`, `pinned`, `ca`); a controller scan that records `status.observedHostKeys`; owner-only `POST /managed/hosts/{id}/trust` and `machinarchy hosts trust` (typed check, `--fingerprint`, `--all-pending`, `--replace` for a changed key) with one audit event and a metric on a key change; fail-closed `HostKeyChanged` / `HostKeyPendingApproval` / `HostKeyNotTrusted` conditions; a process-local capacity limit; a configurable target address policy with resolve-once/dial-validated-IP behavior; and a reason set on the Host's Ready condition (`docs/operator/runbook.md`, "Host condition reasons"). An on-demand check, `POST /managed/hosts/{id}/check` and `machinarchy hosts check` (operator; one check per host at a time, 30 s limit, no command, no trust change), is implemented. Credential rotation (`POST /managed/access-profiles/{id}/rotate-credential`, `machinarchy access rotate`, `secret retire-version`, ADR-064) and a tested stability promise for the reason names are implemented; external secret managers and automatic rotation are not. SSH behavior is covered by integration tests against an in-process SSH server (`internal/testutil/sshtest`): pinned-key success, wrong or missing fingerprint, key rotation, wrong password, key and passphrase auth, refused/hung/non-SSH hosts, cancellation, output caps, and connection release; `go test -race` over `internal/hostaccess`, `pkg/sshclient` and `pkg/netpolicy` passed on 2026-11-27.

### Phase 4 — Fleet targeting and execution

- **Objective:** Execute explicit operations against a previewed, authorized host set with predictable partial failures.
- **Scope:** Exact ID, environment, and label targeting; selector preview; bounded concurrency; per-host timeouts/results; dry-run; audit; safe argument model; execution policy.
- **Prerequisites:** Phases 1 and 3; signed-off execution threat model and permissions.
- **Deliverables:** Fleet service and executor interface, operation/run records, API endpoints, status/result model, CLI preview/execute workflow.
- **Acceptance criteria:** Preview and execution use the same normalized target selection; concurrency and output limits are enforced; unreachable hosts do not block the fleet; cancellation and retry semantics are explicit; sensitive actions have immutable initiator/target/outcome audit records.
- **Security considerations:** Prevent command injection, overbroad targeting, privilege escalation, replay, and cross-tenant execution. No automatic execution on host import.
- **Tests required:** Deterministic selector tests, bounded fan-out tests, partial-failure/cancellation tests, authorization tests, output cap tests, race detector, and 100-host latency/resource benchmarks.
- **Status:** In progress. Commands run as managed Operations: argv without a shell, a preview-bound targets hash, a separate `runs:execute` permission, default-off execution with a program allow list, a bounded worker pool, cancellation, restart recovery (never replayed), sanitised per-target results and audit events. The CLI `run` command previews, confirms and submits. `concurrency` bounds parallel targets per Operation. A 100-host control-plane benchmark exists (`test/bench`, fake connector). Run output retention, `run ID --export` (finished runs, audited) and an opt-in approval step (`runs:approve`, owner-only, off by default) are implemented ([ADR-066](../adr/ADR-066-run-output-retention-export-and-approval.md)). Not done: benchmarks against real SSH/agent hosts; the approval step covers capability runs except read-only ones, which are held only when listed by name (ADR-069).

### Phase 5 — Operational maturity

- **Objective:** Make deployment health, persistence, recovery, and SLOs observable.
- **Scope:** Extend the audit trail (denied attempts, run events, export, retention) and complete structured logging, actionable dependency health, DB integration coverage, backup/restore guidance, outbox where event delivery is business-critical, queue semantics only where jobs need durability, metrics cardinality review, measured capacity targets, and build artifact integrity.
- **Prerequisites:** Operational semantics from Phases 1–4.
- **Deliverables:** Deployment profiles, test containers or equivalent integration setup, recovery playbooks, runbook SLOs, performance baselines, and a SHA-256 checksum manifest generated after successful `go build` output creation.
- **Acceptance criteria:** Liveness remains independent of transient dependencies; readiness checks only required dependencies and active worker state; restart recovery has documented guarantees; load tests report p50/p95/p99 and resource usage at 100 hosts; no unbounded goroutine, queue, label, or result growth.
- **Artifact integrity criteria:** The build workflow writes checksums for every distributed binary only after all builds succeed, names each artifact unambiguously, and documents how consumers verify the checksum before installation or execution.
- **Security considerations:** Least-privilege DB/broker credentials, secure backup handling, audit retention, secret redaction, TLS verification, and bounded metrics labels.
- **Tests required:** SQLite and PostgreSQL integration suites, failure/restart tests, race/vet/lint, benchmark baselines, and backup/restore exercise.
- **Status:** In progress. Health, metrics, tracing, and JetStream infrastructure exist; PostgreSQL contract tests, failure scenarios and 100-host control-plane baselines exist; broad test coverage and targets measured on real hosts do not. The `test/ha` harness starts agents through the gateway and runs its scenarios (`MACHINARCHY_HA=1`). A restore exercise (`TestRestoreExercise`), recovery objectives, deployment profiles, service objectives and a metrics-cardinality review are in `docs/operator/maintenance.md`; a checksum manifest is produced after builds. RabbitMQ runs in contract and e2e tests. Backup and restore times are measured at an assumed 500-host size on one laptop (`docs/operator/maintenance.md`). Open: benchmarks on real hosts; PITR and backup transfer times.

### Phase 6 — CLI and automation

- **Objective:** Provide a scriptable, safe operator workflow over the authorized API.
- **Scope:** Extend current context-aware CLI with host add/check/import, filtered/paginated listing, preview-first fleet commands, stable JSON/YAML output, and clear auth/bootstrap ergonomics.
- **Prerequisites:** Stable API contracts and authorization; Phases 1–4 as applicable.
- **Deliverables:** Modular Cobra commands, generated help/reference docs, shell completion, examples, backward-compatible output and exit codes.
- **Acceptance criteria:** Interactive and non-interactive use has explicit context selection; secrets are read from secure input sources and never echoed; destructive/broad operations show the selected target set; machine output is stable and errors have nonzero exits.
- **Security considerations:** Protect local token files, avoid secrets in process arguments/history, and apply server-side authorization regardless of CLI behavior.
- **Tests required:** Command tests with fake API clients, config merge precedence tests, output golden tests, and end-to-end CLI/API smoke tests.
- **Status:** In progress. Context configuration, host add/list/import, `run`, `members` and `audit` commands exist (see `docs/user/commands.md`). Tab completion exists. Stable JSON/YAML output has schema goldens for the main commands (see `docs/reference/cli-spec/`); a few `-o` commands still have none. `-o name` prints one ID per line for lists, `version --remote` shows the server release, and `completion` is listed in root help.

### Phase 7 — Advanced orchestration and optional agents

- **Objective:** Add desired-state workflows or alternative transports only for demonstrated product needs. (The agent gateway, ADR-059, and agent capability runs already exist; the open work is workflows, scheduling, agent hardening and release.)
- **Scope:** Reusable declarative workflows, idempotent modules, schedule/approval, additional agent transports, additional backends, and scale-out partitioning.
- **Prerequisites:** Reliable authorization, execution/audit/recovery model, support and threat model, measured evidence that SSH-only central execution is insufficient.
- **Deliverables:** Versioned workflow model, execution engine extensions, signed agent identity and upgrade lifecycle if agents are justified.
- **Acceptance criteria:** Reconciliation is idempotent and observable; workflows are versioned and reviewable; agent support has authenticated enrollment, revocation, secure updates, and bounded resource use; scale claims are benchmarked.
- **Security considerations:** Prevent untrusted workflow code, supply-chain compromise, agent impersonation, and privilege escalation.
- **Tests required:** State transition/property tests, compatibility tests, agent protocol security tests, upgrade/revocation tests, and scale benchmarks.
- **Status:** Largely shipped as stages R–H; see "Shipped capabilities by stage". Remaining work is stage J (production readiness) and the stage I backlog.

## Risks and sequencing

| Risk | Mitigation / dependency |
| --- | --- |
| Legacy rows become owned by the earliest account during migration | Superseded: the single baseline schema refuses pre-baseline databases at startup, so this migration path no longer exists. If workspace ownership ever needs correction, use a reviewed, auditable forward migration with explicit source/target selection; do not edit production rows ad hoc. |
| Without an anchor sink the audit trail is not administrator-proof; unknown-account logins and unattributable 401s are only logged or counted, and repeated attempts are aggregated | Keep signup disabled in production; bootstrap a trusted owner, invite or add members deliberately, use reader/operator tokens for automation, and record the audit head hash externally (`audit export`) until anchoring is configured (ADR-040 is partially implemented: chain heads go to a `file`/`http` sink, ADR-063; richer event export is not built). |
| SSH target inputs can reach unintended networks | Mitigated: address and port policy with DNS-safe dialing (`pkg/netpolicy`), and denied literals are refused at registration and update. Hostnames are checked only at dial and allowed private ranges stay reachable, so keep network egress controls. |
| Two control managers on one SQLite file | Mitigated on one machine by an advisory startup lock (ADR-047); never share the file over a network filesystem, and use PostgreSQL for more than one manager. |
| Per-process SSH limits multiply across replicas | Use fleet-level admission control only if measurements show the local bound is inadequate; until then, document aggregate capacity as replicas × process limit. |
| Event publication can be lost after host persistence | Mitigated: the transactional outbox exists (ADR-017) with at-least-once delivery; consumers must tolerate duplicates. |
| Test coverage is uneven (see AUDIT/03) | Add coverage for untested packages before expanding execution features. |
| Scale target is asserted without evidence | Baseline 100-host import/list/check/execute scenarios and record latency, resource use, error rates, and environment before making claims. |

## Definition of done for roadmap changes

A milestone is complete only when its acceptance criteria and required tests pass, documentation matches shipped behavior, security limitations are explicit, migrations are reversible or have a documented recovery plan, and `ChangeLogAI.md` records the actual update and checks.
