# ChangeLogAI

## 2026-12-14 — AI workflow: enforce more repository rules automatically

- **Changed:** the `pre-commit` hook rejects a commit that does not change `ChangeLogAI.md` (merges and message-only amends excepted; `CHANGELOG_CHECK=skip` for a fixup) and one that stages `PLAN.md`, `.plan/` or `.claude/commands/`. It applies to everyone who has the hooks enabled. `CONTRIBUTING.md` says so.
- **Changed:** the Claude Code guard also blocks `git add` of everything, `git config` changes to signing and hook settings, and the changelog skip.
- **Changed:** `.claude/settings.json` asks before merge, rebase, amend, stash and commands that discard changes, denies edits to `CHANGELOG.md`, and sets `GOWORK=off` so a `go.work` outside the repository is not used.
- **Limits:** the ask rules match the usual command form only (`git -C . merge` is not matched), and `git commit -a` is not blocked.
- **Checks:** `scripts/dev/test-githooks.sh` (12 cases), `scripts/dev/test-claude-guard.sh` (75 cases) and `shellcheck` passed on macOS Bash 3.2; the settings file parses as JSON. Not run: the ask and deny rules one by one, Linux, Go tests (no Go change).

## 2026-12-14 — AI workflow: format Go files after Claude edits them

- **Added:** `.claude/hooks/gofmt-edited.sh`, a `PostToolUse` hook for Claude Code's Edit and Write tools, runs `gofmt -w` on an edited `.go` file (not under `vendor/`), so it matches `make fmt`. A file that does not parse is reported to Claude; a missing `jq` or `gofmt` is ignored. `scripts/dev/test-claude-gofmt.sh` tests it.
- **Limits:** Go files written by a shell command or a generator are not formatted; the Git pre-commit hook still rejects them.
- **Checks:** `scripts/dev/test-claude-gofmt.sh` (8 cases, macOS Bash 3.2), `shellcheck` and `scripts/dev/test-claude-guard.sh` passed; the hook formatted a throwaway file in a live session. Not run: Linux, Go tests (no Go change in the repository).

## 2026-12-14 — AI workflow: protect secrets and block dangerous commands

- **Added:** `.claude/settings.json` denies Claude Code's file tools the local secret files (env files except `.env.example`, `data/`, PEM, key and token files, `.ssh/`, `.secrets/`), denies push, hard reset, clean, recursive forced removal and the flags that skip hooks or signing, and allows the usual build, test and read-only git commands without a prompt.
- **Added:** `.claude/hooks/guard-secrets.sh` checks every Bash command for the same paths and commands, because file rules do not cover everything a shell can do; a hook that times out or cannot start blocks the command too. `scripts/dev/test-claude-guard.sh` tests it (needs `jq`).
- **Changed:** `.gitignore` tracks `.claude/settings.json` and `.claude/hooks/`; the rest of `.claude/` stays local, even where a clone's own exclude file hides the folder.
- **Limits:** a guard against mistakes, not a security boundary: a script, a Make target or a recursive search that never names a secret file can still read it. Write rules are left out because Claude Code matches file writes against Edit rules. The Claude Code sandbox is not enabled.
- **Checks:** `scripts/dev/test-claude-guard.sh` (55 cases, macOS Bash 3.2) and `shellcheck` passed; the settings file parses as JSON, and the hook blocked a probe in a live session. Not run: the permission rules one by one, Linux, Go tests (no Go change).

## 2026-12-14 — CI: fewer Dependabot runs

- **Dependabot:** minor and patch bumps are grouped into one pull request per ecosystem, and the OpenTelemetry modules into one. Major bumps and the agent protocol module stay separate. `main` requires up-to-date branches, so fewer pull requests also means fewer reruns.
- **CI:** pull requests that change only `deployments/infra.docker-compose.yml`, `release.yml` or `template-docker.yml` now skip the build, test, security, image and real-Host jobs, as documentation changes do; no pull request job used those files. The `changes` output `docs_only` is now `untested_only`. `ci-gate` is unchanged.
- **Limits:** a bad compose change or release-workflow bump is no longer seen by any pull request check (none tested it before either).
- **Checks:** the skip filter from `ci.yml` run locally against skipped and non-skipped paths, both YAML files parsed, and `go test ./docs/` passed. Not run: the workflow on GitHub, `actionlint` (not installed), Dependabot (it reads the config only from `main`).

## 2026-12-14 — J4: configuration path through the agent transport (89.4)

- **Added:** `TestPrivilegedTaskThroughTheRootExecutorService` starts a second agent systemd container and runs `testConfigurationPath` (plan, canary rollout, drift in detect mode, enforce) over the two agent Hosts, after `testLocalConvergence`. The SSH run is unchanged apart from the path now taking a name, so both runs can use one controller. Agent enrolment is shared between the two agent Hosts.
- **Limits:** SQLite only; PostgreSQL in CI is 89.5. Canary failure and the health gate are not covered.
- **Changed:** on failure, `testLocalConvergence` now prints the agent's state file (envelopes and key seed blanked) and the root executor journal; the earlier dump matched nothing.
- **Timing failure and fix:** `testLocalConvergence` (89.3a) could fail depending on wall-clock time, and so could the whole e2e. The agent ran a new catalog at once and again at its next offset slot; when both fell in one 150 s replay window the root executor refused the second as `replayed`, and the agent skipped an interval, longer than the test waits. Fixed in `machinarchy-agent` (`598bf51`, branch `ai/fix-local-run-replay-window`); until that is in the agent `main`, which CI builds, this e2e can still fail there.
- **Checks:** `golangci-lint run ./test/e2e/...` passes. Root-executor e2e (SQLite): passes with the fixed agent (692 s); with agent 9f7cbe0 it failed twice in `testLocalConvergence`. Not run: PostgreSQL, the CI workflow.

## 2026-12-12 — J4: agent-local convergence on a real agent (89.3a)

- **Added:** `test/e2e/local_convergence_test.go`, run inside the root-executor e2e on the agent systemd container: the agent is set to keep catalogs, an `enforce` assignment with `localConvergence` (300 s interval) is enforced by the controller and its catalog installed, then the agent is cut off from the controller with an iptables rule (no restart: a restarted agent blocks in registration while the controller is unreachable, which is a separate agent gap and not covered here), the file is changed, and the test waits for the agent alone to restore it. After reconnecting, the controller must show the local run with the changed item and no suspended catalog.
- **Changed:** the agent gateway now uses the bound Host resource ID as the gateway HostID (`internal/agentgateway`, `internal/domain/resource/agent.go`, `internal/store/agents`) with unit and store contract tests. The root-executor test image gets `iptables`. The call runs after the socket-count assertions because the 1 min drift checks also use the executor. `real-hosts` e2e step timeout 900 s to 1800 s for the longer run.
- **Limits:** step 89.3 is only partly done. The plan, rollout and drift path through the agent transport (needs a second agent Host) and a PostgreSQL run of the e2e are not covered.
- **Checks:** `MACHINARCHY_E2E_ROOT_EXECUTOR=1 go test ./test/e2e -run RootExecutorService` passed (572 s, SQLite); `go build ./...`, `go vet` and `go test -race` for `internal/agentgateway`, `internal/domain/...`, `internal/store/...` passed. Not run: PostgreSQL e2e, full suite, golangci-lint, the CI workflow itself.

## 2026-12-12 — J4: configuration path on real systemd Hosts over SSH (89.2)

- **Added:** `test/e2e/config_path_test.go`, run inside `TestPrivilegedTaskThroughTheRootExecutorService` (so by the `real-hosts` job): on two SSH systemd containers (pinned executor carries the tasks, root executor service changes the Hosts) it plans an assignment (nothing written), applies it as a rollout with a canary (`batchSize` 1, `canarySize` 1; one Host per batch, both succeed), changes a file by hand and waits for the periodic drift check to report `drift` while detect mode leaves it alone, then switches the assignment to `enforce` and waits for the controller to restore the file and the next check to report `compliant`.
- **Changed:** the e2e server runs with `MACHINARCHY_DRIFT_CHECK_INTERVAL=1m` (the minimum) and a second SSH Host container; the test takes about 5 minutes (was about 1.5). `.github/WORKFLOWS.md` now says `real-hosts` gates `ci-gate` and releases (stale since 89.1); `deployments/testing/README.md` lists the fourth container.
- **Limits:** a canary that fails and aborts the rollout, and the health gate, are not covered here. Only the SQLite engine ran locally; the PostgreSQL run and the agent transport are 89.3. Containers share the runner's kernel and use a stock `sshd`.
- **Checks:** `MACHINARCHY_E2E_ROOT_EXECUTOR=1 go test ./test/e2e -run RootExecutorService` passes locally (306 s, SQLite, Docker on macOS). See the commit for the others.

## 2026-12-12 — J4: `real-hosts` gates CI and releases (89.1)

- **Changed:** the agent gateway now uses the bound Host resource ID as the gateway HostID (`internal/agentgateway`, `internal/domain/resource/agent.go`, `internal/store/agents`) with unit and store contract tests. The root-executor test image gets `iptables`. The call runs after the socket-count assertions because the 1 min drift checks also use the executor. `real-hosts` is now a need of `ci-gate` and of the release job (`.github/workflows/ci.yml`). It passed on GitHub for commit 736b635 (pull request run 48883599892), including the root-executor e2e. A skipped run (docs-only, release commit) still passes the gate.
- **Limits:** containers share the runner's kernel and use a stock `sshd`; they do not prove kernel behavior or `sshd` hardening.
- **Checks:** workflow YAML parse and the GitHub run above; the gated run itself not yet seen. Local full suite not run.

## 2026-12-11 — Fix size guard failure in `internal/bootstrap/runtime.go`

- **Fixed:** `TestNoFileExceedsSizeLimit` failed in CI: `runtime.go` had grown to 1022 lines (cap 1019) through the D14–D16 steps. The read-only secret and profile binding types moved to `internal/bootstrap/bindings.go` (no behavior change); the allow-list cap for `runtime.go` is now 967.
- **Checks:** `go test ./internal/` and `./internal/bootstrap/`, `go vet`, `make lint` pass. Full race suite not run locally.

## 2026-12-11 — J3: shellcheck SC2015 in two scripts (fix for 88.1)

- **Fixed:** CI's `make shellcheck` (newer shellcheck than the local one) reported SC2015 (`A && B || C`) in `scripts/dev/bench-real-hosts.sh` and `scripts/smoke.sh` cleanup functions. They are now `if` blocks with the same behavior: errors from `down`, `kill` and `wait` are still ignored.
- **Checks:** `make shellcheck` passes locally, local shellcheck 0.11.0 did not report SC2015 before the change, so the CI run is the real check. `bash -n` on both scripts passes. `make smoke` not run.

## 2026-12-11 — J4: real systemd Hosts in CI (89.1)

- **Added:** CI job `real-hosts` (`.github/workflows/ci.yml`, D12 option a): runs `test/systemd/run.sh` (pinned executor over SSH on a systemd container) and `TestPrivilegedTaskThroughTheRootExecutorService` (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, SSH host, agent host and prepared host) on the runner's Docker, with `machinarchy-agent` checked out. Runs on pushes and pull requests unless docs-only or a release commit. `.github/WORKFLOWS.md`, `deployments/testing/README.md` and the vision text updated.
- **Not done:** it is not in `ci-gate` or the release needs until it has passed on GitHub. Containers share the runner's kernel and use a stock `sshd`, so they do not prove kernel behavior or `sshd` hardening.
- **Checks:** workflow YAML parses; not run on GitHub; `test/systemd/run.sh` passes locally (8 of 8 subtests); the root-executor e2e could not run locally: the sibling `machinarchy-agent` checkout lacks a `go.sum` entry for `golang.org/x/net@v0.64.0`, so the Linux agent does not build (agent repo, not changed). Full suite, race, HA not run.

## 2026-12-11 — J3: upgrade test from the previous release's database (88.5)

- **Added:** `TestUpgradeFromThePreviousRelease` (`internal/store/upgrade_release_test.go`). It builds the real schema of the previous release (the embedded migrations up to `previousReleaseSchema` = 45, v0.38.2's last), writes a user, membership, Host and Operation with SQL valid at that schema, opens the store with this build, and checks the data is served and that new Hosts and users can be created. SQLite always; PostgreSQL with `MACHINARCHY_TEST_POSTGRES_URL` (`make test-postgres`). Raise `previousReleaseSchema` when a release is cut.
- **Changed (test support only):** the migrator has an unexported `stopAfter` limit that only `export_test.go` (`MigrateUpTo`) sets; `newFixtureOf` in the contract tests can return an unmigrated fixture. No production behavior change.
- **Checks run:** `go build ./...`, `go vet ./internal/store/`, `gofmt`; `TestUpgradeFromThePreviousRelease` on SQLite and PostgreSQL 16 (`scripts/db/test-postgres.sh`) pass; the rest of `internal/store/...` passes on both engines except `TestRestoreExercise/postgres`, which fails because the local `pg_dump` is 15.1 and the server is 16 (environment, not this change). Not run: full suite, race detector.
- **Limits:** the data is a small seed, not a dump written by a real v0.38.2 binary; the Operation row is checked by count only (its sealed data is not readable).

## 2026-12-11 — J3: the release job waits for the HA scenarios (88.4)

- **Changed:** decision D11 (a): `orchestrate-release` in `.github/workflows/ci.yml` now needs `ha` as well as `checks`, `test`, `coverage`, `security` and `images`, so a release is cut only from a commit whose three HA engine jobs passed. A failed or cancelled `ha` job blocks it; on the release commit `ha` is skipped, which still passes. `ha` stays off pull requests and out of `ci-gate`. `.github/WORKFLOWS.md` updated.
- **Cost:** releases start about 25 minutes later.
- **Checks:** workflow reviewed by reading only; the YAML parses; not run on GitHub.

## 2026-12-11 — J3: deflake `TestDetachedPollHostKeyFailureQueuesAHostRecheck` (88.3)

- **Fixed:** the test waited 30 s for the poller's recheck although it takes 5–13 s alone, so a loaded full suite could exhaust it; the deadline is now 90 s, as in the sibling detached tests. `hostKeyRechecks` also kept `root-executor-changed` calls (only `" executor-changed"` was dropped); it now keeps only `host-key-rejected` calls. Test-only change.
- **Cause not reproduced:** 9 runs under `-race` and `make`-less load passed before the change; the fix follows from timing and the filter, not from an observed failure.
- **Checks:** `go vet ./internal/dispatch` and the two host-key recheck tests ×5 with `-race` pass; full suite, HA, PostgreSQL not run.

## 2026-12-11 — J3: `make gosec` passes (88.2)

- **Fixed:** standalone `gosec` ignores `//nolint:gosec`, so it reported 6 findings the lint run already excluded (G304 on user-chosen file paths in `audit.go`, `audit_prune.go`, `runexport.go`; G101 on audit action names in `internal/domain/audit.go`). Each is now a reviewed `// #nosec <rule> -- <reason>` exclusion, which both gosec and golangci-lint honor. No behavior change.
- **Checks:** `make gosec` 0 issues (with `.claude/` excluded: local gitignored worktrees there are scanned by default and hold copies of old code); `make lint` 0 issues; `go test ./internal/domain/ ./internal/cli/...` pass. Full suite, HA, PostgreSQL not run.

## 2026-12-11 — J3: shellcheck gates CI (88.1)

- **Fixed:** `scripts/dev/setup-local.sh` began with a blank line before the shebang (SC1128); removed it.
- **Added:** CI step `make shellcheck` after Vet in the checks job (`.github/workflows/ci.yml`; shellcheck is preinstalled on GitHub's ubuntu runners, not verified here).
- **Checks:** `make shellcheck` passes locally; CI workflow not run.

## 2026-12-11 — J2: ADR-100 production requires agent client certificates (87.6)

- **Added:** decision D16 (a) as the owner confirmed it: an unset `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` resolves to `required` in production when the agent gRPC listener is served, otherwise `optional` (`AgentGatewayConfig.WithClientCertDefault`, called from `bootconfig.Load`). Explicit values are kept. `docs/adr/ADR-100-production-requires-agent-client-certificates.md` amends ADR-069, ADR-050 and ADR-079 (back-links, index rows; the "no released agent presents a certificate" text corrected, agents present one from 0.2.0). Agents docs, upgrade note, threat model and `.env.example` updated.
- **Supported agents checked:** the controller supports agents from 0.4.0 (runbook), all of which present a certificate over TLS.
- **Breaking:** production installations that serve the listener and never set the variable now refuse agents without a certificate and TLS-terminating proxies; set `optional` to keep the old behavior. Listed in `docs/operator/upgrade-notes.md` as "Unreleased".
- **Not built:** a startup warning for explicit `optional` in production.
- **Checks:** see commit; HA, PostgreSQL and e2e tests not run.

## 2026-12-11 — J2: ADR-099 production requires `MACHINARCHY_SSH_ALLOWED_CIDRS` (87.5)

- **Added:** decision D15 (a) as the owner confirmed it: in production `bootconfig.Load` refuses to start unless `MACHINARCHY_SSH_ALLOWED_CIDRS` lists at least one CIDR or IP (`0.0.0.0/0` for every public address). Development is unchanged. `docs/adr/ADR-099-production-requires-ssh-allowed-cidrs.md` amends ADR-037 and ADR-041 (back-links, index rows); upgrade note, `.env.example`, threat model and runbook updated.
- **Breaking:** production installations with no CIDRs, including the container image defaults, no longer start. Listed in `docs/operator/upgrade-notes.md` as "Unreleased".
- **Not built:** runtime egress configuration with in-app approval (D15 c, ADR-041 step-up); the check applies to every process type, including ones that never dial.
- **Checks:** see commit; HA, PostgreSQL and e2e tests not run.

## 2026-12-11 — J2: ADR-098 `tofu` host keys in production (87.4)

- **Added:** decision D14 as the owner chose it: `tofu` stays allowed in production when set explicitly, instead of being refused. The server logs a warning at every start in that case (`Config.HostKeyPolicyWarning`, `internal/platform/bootconfig/sshpolicy.go`, logged from `internal/bootstrap/runtime.go`). `docs/adr/ADR-098-tofu-host-keys-in-production.md` amends ADR-029; operator docs updated.
- **Unchanged:** defaults (`approve` in production, `tofu` in development) and the `source=tofu` audit event. Agent promotion for password or `tofu` Hosts is backlog, not built. The warning is log-only.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go test` for `bootconfig`, `bootstrap` and `docs`, and `golangci-lint` on the touched packages pass. HA and PostgreSQL tests not run.

## 2026-12-11 — J2: ADR-097 workspace-scoped secrets (87.3)

- **Added:** `docs/adr/ADR-097-workspace-scoped-secrets.md` records workspace-scoped secrets (migration `000045`, AAD v3, v1/v2 re-sealed on rewrap, installation-wide names, audit chain and keys) against ADR-026, 027 and 083; index row "Implemented". ADR-083 §2 is amended (`Amended by` back-link and index note).
- **Known limitation:** read from the code in `internal/secrets/secrets.go`, migration `000045` and the 61.1 changelog entry; store-level queries and tests were not re-read.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J2: ADR-096 drift checks and enforcement limits (87.2)

- **Added:** `docs/adr/ADR-096-drift-checks-and-enforcement-limits.md` records the shipped cadence, enforcement limits, windows, suppression and event triggers (F1–F3, F5) from `docs/operator/observability.md`, which it reuses as source; index row "Implemented".
- **Known limitation:** numbers were taken from the operator documentation and spot-checked in code (minimum interval, 3 attempts, 20 pauses, 5 minute event cooldown); 8 calm intervals, 20 checks per step and the 7/30 day pause limits were not re-read.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J2: ADR-095 agent-local convergence (87.1)

- **Added:** `docs/adr/ADR-095-agent-local-convergence.md` checks the shipped catalogs (v0.22.0) against each ADR-080 §2 rule, citing the controller code and agent ADR-0015; index row "Partially implemented".
- **Known limitation:** D17 is not answered by the owner. The ADR records the recommended lower controller ceiling (e.g. 4 h) as a recommendation; the code still allows windows up to 24 h. The agent-side rules were read from agent ADR-0015, not re-tested here.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J1: upgrade notes for breaking changes (86.7)

- **Added:** `docs/operator/upgrade-notes.md`: per-release table of breaking and behaviour changes (0.3.0–0.8.0 recreated databases, 0.24.1 hardening, 0.38.0 sealing), checked against `CHANGELOG.md`; linked from `docs/README.md`, `docs/operator/README.md` and `maintenance.md`.
- **Known limitation:** controller/agent version compatibility is not tabulated; "Release notes owed" in the plan was matched to changelog entries, not re-run on a live upgrade.
- **Checks:** `GOWORK=off go test ./docs/...` (see commit); docs only.

## 2026-12-11 — J1: stale "nothing implemented" ADR status text (86.6)

- **Changed:** the `**Status:**` line of ADR-074, 076, 077, 078, 079, 080 and 084 no longer says "Nothing here is implemented"; each now says it is implemented and points to the index row. ADR-093 already read correctly. ADR-075's dated implementation notes ("not implemented, as of 44.3/46.2") are history, left as is.
- **Checks:** `GOWORK=off go test ./docs/...` passes (docs only).

## 2026-12-11 — J1: ADR "Amended by" back-links (86.5)

- **Changed:** 26 ADRs that later ADRs amend (23 of them new, ADR-059, 062 and 065 already had one) gain an `**Amended by:**` line naming each amending ADR; generated from the `**Amends:**` lines, plus ADR-084 amending ADR-076 §5. The plan said 28; the lines name 26 distinct ADRs.
- **Added:** `docs/adr_amends_test.go`: every ADR named on an `**Amends:**` line has an `**Amended by:**` line linking the amender.
- **Checks:** `GOWORK=off go test ./docs/...` passes (docs only).

## 2026-12-11 — J1: phase, pull request and release table (86.4)

- **Added:** `docs/history/phases.md` maps phases and stages to pull requests and first releases, from `git log` and `CHANGELOG.md`; linked from `docs/history/README.md`. Phases 2–18 are left to this changelog.
- **Known limitation:** PRs #88 and #89 are not on `main` as separate commits and have no row; stage D rows are labelled 47–51 as a group.
- **Checks:** `GOWORK=off go test ./docs/...` passes (docs only; history is not link-checked).

## 2026-12-11 — J1: ADR index statuses match releases (86.3)

- **Changed:** `docs/adr/README.md`: 19 ADRs whose rows said "Accepted" or "Partially implemented" with "not implemented yet" notes now read "Implemented" with the release or roadmap step (ADR-057, 058, 062, 070–074, 076–080, 084–088, 091–093). Notes of ADR-094 and others already correct are untouched.
- **Added:** `docs/adr_index_test.go`: each ADR file has exactly one index row, each row points at an existing file, and each status is an allowed word.
- **Not done:** status lines inside the ADR files (86.6) and `Amended by` links (86.5). Release numbers for ADR-076 to 079 are given as the stage D range, not per step.
- **Checks:** `GOWORK=off go test ./docs/...` passes. No other tests run (docs and a docs test only).

## 2026-12-11 — J1: status.md lists shipped capabilities per stage (86.2)

- **Changed:** `docs/product/status.md` gains "Shipped capabilities by stage" (stages A–H and the extra phases, each with releases, capabilities and known limits, from `CHANGELOG.md` and the plan). The workflow bullet no longer says "not yet released" (v0.29.0), and Phase 7 status points to the table.
- **Not done:** the rest of the document (older phase text) is not rewritten; the ADR index, `Amended by` links and upgrade notes are 86.3–86.7. Stage A–C rows summarise the vision's phases, not each pull request.
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run.

## 2026-12-11 — ADR template and leftover ADR wording

- **Added:** `docs/adr/TEMPLATE.md` (status line records acceptance only, `Amends`/`Amended by`, references to pull requests and releases instead of plan steps), linked from `docs/adr/README.md` with the rule that an amending ADR adds `Amended by` to the one it amends.
- **Changed:** "Proposed decision" headings in ADR-005 to ADR-018 and "Decision (proposed)" in ADR-066 now read "Decision"; ADR-066's answered open questions point to its owner decisions; ADR-006 drops "if the owner approves this ADR". Migrations 000007 to 000010 named in ADR-066, 071, 072 and 073 are marked as now part of baseline 000017 (ADR-055). The product vision's header states that stages A–H are released, stage J is proposed and stage I is backlog. No decision changed.
- **Not done here:** the `Amended by` back-links, ADR status corrections and the ADR gaps found in the review are stage J work (J1, J2).
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run.

## 2026-12-11 — Stage J draft: ADR review findings and decisions D14–D17

- **Added (proposed, not accepted):** phase J2 "Decisions match the code" in `docs/product/product-vision.md`: ADRs recording agent-local convergence (F4, which ADR-080 §2 requires), drift-check cadence, enforcement limits, windows, suppression and event triggers (F1–F3, F5) and workspace-scoped secrets (migration `000045`), plus amendments of ADR-029, ADR-037/041 and ADR-069 with the code changes they need. Owner decisions D14 (`tofu` in production), D15 (production egress default), D16 (agent client certificates required in production) and D17 (offline catalog window). J1 also adds `Amended by` back-links with a docs test and fixes stale status text inside ADRs. Former J2–J4 are now J3–J5; the stage allows five phases.
- **Why:** a review of all ADRs found that F4 shipped without its required ADR, that ADR-029 (TOFU rejected), ADR-037 (no permitted destinations), ADR-041 (approval for widening egress) and ADR-069 (no agent presents a client certificate; agent v0.13.1 does) differ from the code, and that 28 amended ADRs do not name what amended them.
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run. The agent claim was checked against the agent repository source at its latest tag, not against the version the controller pins.

## 2026-12-11 — Draft stage J (production readiness) in the product vision

- **Added (proposed, not accepted):** stage J in `docs/product/product-vision.md` §5. It runs before the stage I backlog and has four phases: J1 makes the docs match what shipped (`status.md`, ADR index statuses and a docs test for them, a phase → pull request → release table, upgrade notes still owed); J2 makes checks hold releases (shellcheck in CI, gosec, the flaky detached-poll test, HA before release, an upgrade test from the previous release); J3 runs the configuration path against real systemd Hosts in CI over SSH and the agent; J4 measures the D6 profile (about 500 Hosts, 15-minute drift checks, a recorded 2 h soak, §8 targets). Gated on the owner accepting the stage and the new decisions D11 (what holds a release), D12 (where real Hosts come from in CI) and D13 (what the exit means for versioning).
- **Why:** stages A–H are released, so the roadmap had no phases left. Many phase exits record HA, root-executor or real-Host checks as not run; the CI evidence for each starting point is in `.github/workflows/ci.yml`, `test/systemd`, `test/e2e/privileged_test.go` and `test/bench`.
- **Changed:** decision D6 is shown as decided (2026-12-09, about 500 hosts, 15-minute drift checks) in the vision and in `docs/operator/maintenance.md`, matching the drift-check entry below. It has not yet been measured at that size.
- **Checks:** `GOWORK=off go test ./docs/...` passes (links). Docs only; no code tests run.
## 2026-12-11 — Fix flaky tampered-session denial test

- **Fixed:** `TestCredentialDenialPaths` replaced the last two characters of the session JWT with `xx`. The final base64url character carries unused padding bits, so about 1 in 1000 sessions decoded to the same signature and stayed valid (seen once in CI on postgres, PR 157). The test now changes a character inside the signature (`tamperToken`), which always alters the decoded bytes. Test-only; no production change.
- **Checks:** `go test -count=3 -run TestCredentialDenialPaths ./internal/bootstrap` passes (sqlite engine locally; postgres leg not run).

## 2026-12-11 — Split `cli/commands` into one package per command group (Phase 65.4)

- **Changed:** `internal/cli/commands` (one package of 81 files) is now 20 command-group packages (`access`, `account`, `assignments`, `audit`, `compliance`, `configs`, `envs`, `explain`, `home`, `hosts`, `management`, `members`, `policies`, `runs`, `schedules`, `settings`, `tokens`, `trace`, `version`, `workflows`) plus `commands/shared` for the helpers more than one group uses (listing and pagination, run execution and watching, configuration/policy clients, output helpers). The split was generated from a type-checked dependency graph, so shared declarations were exported mechanically (e.g. `printMessage` is `shared.PrintMessage`). `commands` keeps `registry.go` (`DefaultGroups`, `Home`). No behaviour or output change; the CLI goldens, schema and vocabulary tests are unchanged and still run from `commands` as black-box tests of the whole tree.
- **Added:** `TestCommandPackagesDoNotImportEachOther` (`internal/architecture_test.go`): groups may import only `shared`. The `oversizedFiles` allow list follows the moved files (`accessentries.go` dropped under the limit and left the list). Test hooks `hosts.SetAddPoll` and `home.SetBudget`; `shared.PollInterval` is exported for the run-poll hook. `hostsimport_parse_test.go` and `sendnote_test.go` moved to `commands/hosts`. Doc links in `docs/developer/flows` updated.
- **Limitations:** `shared` is large (about 2.4k lines) because the run helpers, `get`, `configs` client and schedule helpers are used by many groups; shrinking it (e.g. moving run helpers into a `runs` API) is not done. Tests still live in `commands` rather than beside each group, except the two moved. Archived spec notes (`docs/reference/cli-spec/M*-notes.md`) still name the old file paths.
- **Checks:** `make build`, `make lint`, `make smoke`, `go test ./internal/... ./docs` and `make test` pass (`make test-postgres` and HA not run).

## 2026-12-11 — Size guard for Go files (Phase 65.3)

- **Added:** `TestNoFileExceedsSizeLimit` (`internal/architecture_test.go`) fails on a non-test Go file over 600 lines. The 14 current offenders sit on an `oversizedFiles` allow list capped at their current length; the test also fails when a listed file grows, drops under the limit (remove the entry) or no longer exists. No production code changed.
- **Checks:** (`GOWORK=off`) `go test -count=1 ./internal/`, `make fmt` and `make lint` pass.

## 2026-12-11 — Group top-level folders into `jobs/` and `platform/` (Phase 65.2)

- **Changed:** moved `factshistory`, `outputretention` and `auditanchor/job` under `internal/jobs/` (`jobs/auditanchor` keeps package name `job`, imported with an alias), and `telemetry`, `buildinfo`, `sessionkey`, `healthcheck`, `runtimeconfig`, `bootconfig` under `internal/platform/`. Imports, ldflags (`mk/config.mk` via `BUILDINFO_PKG`, `Dockerfile`, `release.yml`), CLI import guard, `internal/README.md` code map and docs paths follow. No behaviour change. Archived `docs/history` paths are left as written.
- **Renamed:** `hostaccess.HostReconciler` is a read-only access probe (resolves the profile revision, checks authentication, no remote mutation), not a controller, so it is now `AccessChecker` (`NewAccessChecker`, file `access_checker.go`) and stays in `hostaccess`; avoids confusion with `controlmanager`. Swagger text for `see AccessChecker` updated by hand.
- **Checks:** `make build`, `make fmt`, `make smoke`, `machinarchy version` (ldflags injection), `make lint` and `go test -count=1 ./...` pass (`make test-postgres`, HA and `make vuln` not run). Also lowercased one error string in `store/secrets` that lint flagged.

## 2026-12-11 — Split `store/management` into `store/runtimeconfig` and `store/secrets` (Phase 65.1)

- **Changed:** the combined `internal/store/management` package is now `internal/store/runtimeconfig` (revisions, process status) and `internal/store/secrets` (Secret Store). `store.Stores.Management` is replaced by `Stores.RuntimeConfig` and `Stores.Secrets`; each has its own `New` and audit appender. No behaviour, schema or API change. Contract test `management_audit_contract_test.go` is renamed `config_secret_audit_contract_test.go` and covers both stores. Docs: `docs/developer/architecture.md`. `.gitignore` gains `!internal/store/secrets/`, because the existing `secrets/` rule would otherwise leave the new package untracked.
- **Limitations:** logger names are now `store-runtimeconfig` and `store-secrets` (was `store-management`). Each package carries its own small copies of the `New`, `bind`, `ts` and `audit` helpers.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go vet ./...`, `make fmt`, `go test` on all packages except `test/e2e`, and `scripts/db/test-postgres.sh` (`postgres:15-alpine`) pass. `test/e2e` fails to build the sibling `machinarchy-agent` (missing `go.sum` entry for `golang.org/x/net`), unrelated to this change. HA, lint and gosec not run.

## 2026-12-11 — Soak profile on the HA harness (Phase 67.7)

- **Added:** `TestSoak` (`test/ha/soak_test.go`) and `make test-soak` (`SOAK` duration, default 2 h, at least 10 m): steady Operations (capability, attached, detached), an agent reconnect every 10 minutes, `go_goroutines` and `process_resident_memory_bytes` sampled every 30 s from both API replicas and both Control Managers; it reports start and end values and fails when the last quarter's average exceeds the first quarter's (after a 10% warm-up) by 25% plus 20 goroutines or 50% plus 32 MiB. Opt-in (`MACHINARCHY_HA=1`, `MACHINARCHY_HA_SOAK`), not in CI. `TestSoakJudgement` runs without Docker. Alert examples and the soak are documented in `docs/operator/observability.md`.
- **Limitations:** a deliberately leaking build is shown by synthetic leaking series in `TestSoakJudgement`, not by a leaking binary (no production test hook was added). Agents have no `/metrics`, so they are not sampled; no host checks are in the load mix. Margins are untuned. The 2 h run was not executed.
- **Checks:** (`GOWORK=off`) `go vet`, `golangci-lint` on `./test/ha/` and `go test -run TestSoakJudgement` pass; `make -n test-soak` prints the expected command. The soak itself (Docker), HA, PostgreSQL and full-suite tests not run.

## 2026-12-11 — Opt-in pprof on the metrics listener (Phase 67.6)

- **Added:** `MACHINARCHY_PPROF_ENABLED` (default `false`, flag `--pprof-enabled`) serves `/debug/pprof/` on the metrics listener beside `/metrics`. It is refused at startup without `MACHINARCHY_METRICS_LISTEN_ADDR`; the API listener never serves it. With pprof on, the metrics listener's write timeout is 5 minutes so a 30 s CPU profile completes. Documented in `docs/operator/observability.md` (including that heap profiles can hold secret bytes and the listener must stay internal) and `.env.example`.
- **Changed:** the metrics listener now routes with a method-aware mux; a non-GET request to `/metrics` returns 405 instead of 404.
- **Limitations:** the metrics listener has no authentication; the Control Manager's operations server has no pprof.
- **Checks:** (`GOWORK=off`) `go vet`, `golangci-lint` and `go test -race -count=1` on `internal/transport/http/...` and `internal/bootconfig/...` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Fleet growth test (Phase 67.5)

- **Tests:** `TestFleetNoGrowth` in `test/bench` runs 2 and then 10 more Operations over the 100-host fleet and fails if goroutines grow by more than 5, or heap by more than 1.5× plus 16 MiB. It skips under `-short`. Observed: 13 goroutines and about 3.3 MiB both times. The fleet benchmark helpers now take `testing.TB`; its execute case is unchanged in behavior. No production code changed.
- **Limitations:** SQLite and a fake connector only; it is a short run, not the soak profile (67.7).
- **Checks:** (`GOWORK=off`) `go vet`, `golangci-lint` and `go test -race -run TestFleetNoGrowth ./test/bench/` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Goroutine leak check in package tests (Phase 67.4)

- **Tests:** `internal/dispatch`, `controlmanager`, `agentgateway`, `transport/grpc`, `delivery/brokered`, `delivery/database`, `broker/nats` and `broker/rabbitmq` run `goleak.VerifyTestMain`: a package whose tests leave a goroutine running now fails. `go.uber.org/goleak` v1.3.0 is a new test dependency. `broker` and `delivery` hold no tests of their own. `delivery/database` has no tests yet, so its check covers nothing until it gets some.
- **Fixed:** the RabbitMQ test helper left idle management HTTP connections open (the first leak the check found); it now uses its own client and closes them. No production code changed; no leak was found in it.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go vet` and `golangci-lint` on the broker and delivery packages, and `go test -race -count=1` on the packages above plus `internal/bootstrap`, pass, with RabbitMQ tests run against `rabbitmq:4.1-management-alpine`. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — One cancellation poller per Operation (Phase 67.3)

- **Fixed:** every running SSH target read its Operation's state from the database every 250 ms. Targets of one Operation now share one poller, so these reads grow with Operations, not targets. The poller stops when its last target stops watching, and each read is limited to 5 seconds so a hung one cannot hide a cancellation from all targets.
- **Limitations:** sharing is per controller process; cancellation is still polled, and the detached poller is unchanged.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go test -race ./internal/dispatch/...` and `golangci-lint` on `internal/dispatch/...` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — RabbitMQ publish dedupe no longer scans every ID (Phase 67.2)

- **Fixed:** each RabbitMQ publish walked the whole 15-minute map of message IDs under the publish lock to find expired ones. IDs are now also queued in publish order, so a publish touches only the expired ones. What is deduplicated, and for how long, is unchanged.
- **Limitations:** the dedupe is still held in one process and not shared between controllers.
- **Checks:** (`GOWORK=off`) `go build ./...` and `golangci-lint` on `internal/broker/rabbitmq` pass. `go test -race` on `internal/broker/...`, `internal/agentgateway`, `internal/bootstrap` and `test/e2e` (clean export of `machinarchy-agent` HEAD) passes against `rabbitmq:4.1-management-alpine`. `BenchmarkDedupe`: 224 ns at 100 IDs, 620 ns at 1,000,000. The full suite, PostgreSQL and HA tests not run.

## 2026-12-11 — Bounded Host recheck throttle (Phase 67.1)

- **Fixed:** the SSH dispatcher kept an entry for every Host that ever failed host-key verification. Entries older than the one-minute recheck interval are now dropped, in a sweep at most once per interval when a new recheck is recorded.
- **Limitations:** after failures stop, the entries of the last interval stay until the next recheck.
- **Checks:** (`GOWORK=off`) `go build ./...`, `go test -race ./internal/dispatch/...` and `golangci-lint` on `internal/dispatch/ssh` pass. The full suite, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — `hosts tag` retries when the host changed

- **Fixed:** `machinarchy hosts tag` failed with "the host changed while you were working on it" when the server recorded a check of the host between the command's read and write, which made `make smoke` fail in CI. It now reads the host again and applies the named tag changes, up to five attempts. A host that moved to another environment needs that environment confirmed.
- **Limitations:** other host commands that send a revision still report the conflict.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint`, `go test ./internal/cli/...` and `make smoke` (10 runs) pass. The full suite, race detector, PostgreSQL and HA tests not run.

## 2026-12-11 — Unit tests for the dispatch adapters (Phase 62.4)

- **Tests:** `internal/dispatch/ssh` gains tests for fact collection (masking, withholding, failure classes), the outcomes of privileged tasks and the error classes; `internal/dispatch/agent` for secret delivery and refusal, results from the wrong agent, local runs, catalog answers and results that cannot be stored. Own-package coverage goes from 3.5% to 18.0% (SSH) and 4.4% to 31.9% (agent). No production code changed.
- **Not covered here:** the attached, detached, poller and prepare paths and the command sweep are still tested only through `internal/dispatch`.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint smoke vuln`, `make test-race` and `make test-postgres` (`POSTGRES_IMAGE=postgres:15-alpine`) pass. `test/e2e` passes with `-race` against a clean export of `machinarchy-agent` HEAD; against the sibling checkout it failed to build the agent (missing `go.sum` entry). `make gosec` reports 17 issues, including in `.claude/worktrees`; its gosec rules in `make lint` pass. `test/systemd` and HA tests not run.

## 2026-12-11 — Injected clocks for expiry and schedule decisions (Phase 62.3)

- **Changed:** these now read an injectable clock instead of `time.Now` directly, so tests can set the time: approval expiry (runs, config plans and applies, rollouts, workflow runs) and schedule times in `internal/service`; lease and outbox times in the Control Manager engine; the Host leases of the prober and detached poller; agent lease and command expiry in the agent gateway. No intended behaviour change.
- **Not changed:** the resource store's lease fence check, target lease renewal (driven by its ticker) and other timestamps still use the wall clock.
- **Tests:** approval expiry and the next schedule firing (`internal/service/managed_clock_test.go`) and agent lease expiry (`internal/agentgateway/clock_test.go`) at set times. The engine, prober and poller clocks have no new test.
- **Checks:** (`GOWORK=off`) `make fmt`, `make lint`, `go test` on `service`, `controlmanager`, `agentgateway`, `dispatch/...` and `bootstrap`, and the new tests with `-race` (`service`, `agentgateway`) pass. The full suite, PostgreSQL and HA tests not run.

## 2026-12-11 — Deadlines for background contexts (Phase 62.2)

- **Changed:** loading the task signing key during startup now times out after 30 seconds instead of waiting without limit on the database or key provider (`internal/bootstrap/runtime.go`).
- **Documented:** every other `context.Background()` in non-test files under `internal/` (outside `cli`) either already had a deadline or now says in a comment why it has none.
- **Checks:** (`GOWORK=off`) `make fmt`, `go build ./...`, `make lint` and `go test` on the touched packages pass. No test covers the new timeout. The full suite, race detector, PostgreSQL and HA tests not run.

## 2026-12-11 — Bounded agent gRPC rate limiters (Phase 62.1)

- **Fixed:** when the agent gRPC service held more than 100,000 rate limiters, it dropped all of them, which reset the limit of every client. It now keeps at most 100,000 and evicts only the least recently used one (`internal/transport/grpc/limiters.go`).
- **Limitations:** an evicted client starts again with a full burst.
- **Checks:** (`GOWORK=off`) `make fmt`, `go test -race ./internal/transport/grpc/`, `go build ./...` and `make lint` pass. The full suite, PostgreSQL and HA tests not run.

## 2026-12-11 — Typed workspace ID (Phase 61.6)

- **Changed:** server code passes workspaces as `domain.WorkspaceID` (`internal/domain/workspace.go`) instead of a bare `int`, so the compiler refuses a user ID, limit or other integer in its place. `domain.DefaultWorkspaceID` has the new type. JSON, SQL, hashes and sealed-data formats are unchanged. No intended behaviour, API or schema change.
- **Not changed:** the CLI's anchor reader (`internal/cli/anchorcheck`) keeps `int`, because the CLI imports no server package (ADR-035).
- **Tests:** declarations and fakes use the new type; assertions are unchanged.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint smoke`, `make test-race` and `make test-postgres` (PostgreSQL 15) pass, with `test/e2e` against a clean export of `machinarchy-agent` HEAD. `test/systemd` was only compiled (`go vet -tags systemd`). HA tests not run.

## 2026-12-11 — Command structs for repository writes (Phase 61.5)

- **Changed:** the 17 repository writes in `internal/domain/resource` that took five or more arguments besides the context (Host, Host Group, Access Profile, Operation target and dispatch, agent lease and result, secret audit) now take a named command struct (`internal/domain/resource/commands.go`), so values of the same type cannot be swapped by position. Service and CLI method signatures are unchanged. No intended behaviour, API or schema change.
- **Tests:** callers and test fakes pass the new structs; assertions are unchanged.
- **Checks:** (`GOWORK=off`) `make fmt-check lint smoke`, `go vet ./...`, `make test` (see below), `-race` on the touched packages, and `make test-postgres` (PostgreSQL 15) pass. `test/e2e` could not build the sibling `machinarchy-agent` checkout (uncommitted `go.mod`/`go.sum`); it passes against a clean export of its HEAD. HA tests not run.

## 2026-12-11 — Dispatcher task registry (Phase 61.4)

- **Changed:** the dispatcher picks how to run a non-program task over SSH from a registry keyed by connector and task name (`internal/dispatch/dispatcher.go`), replacing a chain of conditions. A task not in it still goes to the agent path, so an unknown task on an SSH Host fails with `not_an_agent_host`. No intended behaviour change.
- **Tests:** the registry is checked against the task definitions, and an unknown task on an SSH Host is covered.
- **Checks:** (`GOWORK=off`) `make fmt-check lint vet build smoke`, `go test -race ./internal/dispatch/...` and `go test ./...` pass, except that `test/e2e` could not build the sibling `machinarchy-agent` checkout (uncommitted `go.mod`/`go.sum`); it passes against a clean export of its HEAD. PostgreSQL and HA tests not run.

## 2026-12-11 — Split ManagedResourceService by aggregate (Phase 61.3)

- **Changed:** the use cases of the one `ManagedResourceService` type now live on per-aggregate services (Hosts, Access Profiles, Host Groups, Operations, schedules, the config services, workflows) and a few shared parts, each listing only its own dependencies (`internal/service/managed_services.go`). `ManagedResourceService` remains as their composition, so its constructor and callers are unchanged. The HTTP handlers depend on one narrow interface per service. A test keeps every service at 25 methods or fewer. No intended behaviour, API or schema change.
- **Tests:** service tests reach replaced dependencies through `setDependency` or the owning service; assertions are unchanged.
- **Limitations:** controllers still take the whole composition. Some services refer to each other (for example enforcement and assignments).
- **Checks:** (`GOWORK=off`) `make fmt lint smoke`, `go vet ./...`, tests of `internal`, `pkg`, `cmd` and `test`, and `-race` on `internal/service`, `internal/transport/...`, `internal/bootstrap` and `internal/controlmanager`, pass. `test/e2e` ran against a clean export of `machinarchy-agent` HEAD because the sibling checkout does not build. PostgreSQL and HA tests not run.

## 2026-12-11 — Refuse unsealed Operation data (Phase 61.2)

- **Security:** Operation data is read only in the sealed form with a key ID and row-bound AAD. The fallback that decrypted values without AAD, which a database writer could move between rows, is removed, with `pkg/crypto.Encrypt`/`Decrypt` and `store.Config.PreviousSecrets`.
- **Upgrade:** no release wrote the old form. A database from a development build that still holds it needs `secret rewrap` on release 0.37 first. Otherwise the server starts, logs how many values are unsealed, and reading them or rewrapping the key fails.
- **Docs:** `docs/operator/maintenance.md`, ADR-056.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint build smoke vuln test-postgres` (PostgreSQL 15) pass. `make test-race` passes except `test/e2e`, which failed to build the sibling `machinarchy-agent` checkout (uncommitted `go.mod`/`go.sum`); `test/e2e` passes with `-race` against a clean export of its HEAD. HA tests and PostgreSQL 16 not run.

## 2026-12-11 — Scope secrets to a workspace (Phase 61.1)

- **Changed:** migration `000045` adds `workspace_id` to `secret_metadata` and `secret_versions`; existing rows move to the default workspace. Every secret lookup and change is scoped to the caller's workspace, and another workspace's secret is reported as not found. New secret values use AAD v3, which binds the workspace to the wrapped data key and the value. v1 and v2 rows still open, and a key rewrap re-seals them as v3. System secrets stay in the default workspace. No API or CLI change.
- **Upgrade:** a release without this change cannot open v3 secrets, so upgrade all replicas together.
- **Limitations:** multiple workspaces are still not offered. Secret names remain unique across the installation, secret audit events stay on the default workspace's chain (ADR-083), and v1/v2 rows move to v3 only when the key is rotated.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint build smoke test-race`, and `make test-postgres` on PostgreSQL 15, pass. End-to-end tests used a clean export of `machinarchy-agent` 0.13.1 because the sibling checkout had uncommitted changes. HA tests and PostgreSQL 16 not run.

## 2026-12-11 — Enable stricter linters (Phase 60.6)

- **Changed:** `.golangci.yml` also runs `contextcheck`, `noctx`, `rowserrcheck`, `sqlclosecheck`, `exhaustive`, `nilerr`, `gocritic` and `gocognit`, and its `std-error-handling` comment now matches the configuration. Database rows are closed in a deferred function literal so `sqlclosecheck` can see it, listeners are opened with `net.ListenConfig`, a few `gocritic` findings are rewritten and four store tests check `rows.Err`. No intended behaviour change.
- **Limitations:** test files and test-support packages are excluded from some linters; intentional cases carry a `//nolint` with a reason. 72 functions over the `gocognit` limit are marked rather than split.
- **Checks:** (`GOWORK=off`) `make fmt-check lint vet build api-docs`, `go test ./...` pass. Race detector, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Typed principal accessor in the HTTP middleware (Phase 60.5)

- **Changed:** authentication stores the principal with `middleware.SetPrincipal` under an unexported key, and handlers read it with `middleware.Principal`. The `principal`, `user_id`, `username` and `user` context strings are gone; `GET /api/v1/me` takes the username from the principal. No API behaviour change.
- **Checks:** (`GOWORK=off`) `make fmt`, `make lint`, `go build ./...`, `go test ./internal/transport/... ./internal/bootstrap/ ./internal/` pass. Race detector, PostgreSQL, e2e and HA tests not run.

## 2026-12-11 — Type the target error classes (Phase 60.4)

- **Changed:** every error class the controller writes on a target is a `resource.ErrorClass` constant (`internal/domain/resource/error_class.go`), replacing the string literals in `internal/dispatch` and the Operation controller. The OpenAPI document gains a `resource.ErrorClass` enum, and a test fails when it and the constants differ. Stored and returned values are unchanged.
- **Limitations:** the set is open: codes reported by a Host's agent or executor are stored as they come and are not all in the enum. Rollout, workflow and plan view classes remain strings.
- **Checks:** (`GOWORK=off`) `make api-docs`, `make lint`, `go vet ./...`, `go test ./internal/... ./pkg/...` pass. Race detector, e2e, PostgreSQL and HA tests not run.

## 2026-12-11 — Close layering leaks in service and dispatch (Phase 60.3)

- **Changed:** `service` and `dispatch` import no store or adapter, enforced by `internal/architecture_test.go` (`service` also not `pkg/sshclient`). Agent command and operation ID constructors, host CA parsing, secret value masking, the executor prepare types and the host access, executor, agent secret and broker errors moved to `internal/domain/resource`; the adapter packages keep their names as aliases where they used them. The agents API no longer imports `internal/broker`. No behaviour, API, CLI or schema change.
- **Checks:** (`GOWORK=off`) `make fmt`, `make lint`, `go build ./...`, `go vet ./...`, `go test ./internal/... ./pkg/...` pass. Race detector, PostgreSQL and HA tests not run.

## 2026-12-11 — Check store capabilities at compile time (Phase 60.2)

- **Changed:** the service, dispatcher and bootstrap take composite store ports (`resource.HostStore`, `resource.ApplicationOperationStore`, `resource.DispatchStore`, `store.OperationBackend`, `store.ProfileBackend`) with `var _` checks, replacing their runtime type assertions. A store lacking a capability no longer compiles. The three assertions left (output masker, sudo preparer, atomic owner creation) say why they are optional. No API, CLI or schema change.
- **Limitations:** the service's `nil` checks on those capabilities can no longer trigger and were not removed.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke` pass. PostgreSQL and HA tests not run.

## 2026-12-11 — Build ManagedResourceService from one factory (Phase 60.1)

- **Changed:** `NewManagedResourceService` takes a `ManagedResourceDeps` struct and refuses a missing repository or execution policy; its eight setters are gone. The API and every controller build it through one bootstrap factory, so the scheduler now has the secret reader and agent bindings the others already had. No API, CLI or schema change.
- **Checks:** (`GOWORK=off`) `go test ./...`, `make fmt-check tidy-check vet lint build smoke` pass; `go test -race` passes for `internal/service`, `internal/bootstrap`, `internal/hostaccess` and the managed resource handlers. PostgreSQL and HA tests not run.

## 2026-12-11 — Record who reviewed a configuration revision (Phase 84.3)

- **Added:** `configs create` and `configs publish` take `--git --review-url URL --reviewed-by NAME…`; the API takes `review` (ADR-094 §1, §2). It is stored on the revision, kept after the configuration is deleted, added to the audit event, and shown by `configs show`, `configs revisions` and `trace`. With `ifChanged`, a review is recorded even if the document did not change, unless the latest revision already has one.
- **Policy:** new Config Policy check `reviewed_revision` with optional `minApprovers` (§3).
- **Schema:** additive migration 000044, both dialects.
- **Limitations:** the review is the publisher's statement; the server checks its form only. A server from before this change cannot read a policy revision with the new check.
- **Docs:** `docs/user/commands.md`, ADR-094 status, API spec regenerated.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. All tests pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`). `make gosec` and `make shellcheck` fail with findings in files this change does not touch. `make test-ha` and a pipeline against a real Git host not run.

## 2026-12-11 — Promote and roll back a config assignment (Phase 84.7)

- **Added:** `assignments promote NAME --from OTHER` and `assignments rollback NAME --to N|sha256:…`, with `POST …/config-assignments/{id}/promote` and `/rollback` (ADR-094 §5). Each moves the assignment under the rules of an update, then plans it; nothing is applied. Refused while a plan, apply or rollout of the assignment is unfinished. If no plan can be created the move stands and the answer says why. No migration.
- **Audit:** new events `config_assignment.promoted` and `config_assignment.rolled_back`, written with the move: both revision numbers, the new digest and, for a promotion, the source assignment and its resource version.
- **Docs:** `docs/user/commands.md`, `docs/operator/execution.md`, ADR-094 status, API spec regenerated.
- **Not implemented:** review evidence and `reviewed_revision`.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. All tests pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`). `make gosec` and `make shellcheck` fail with findings this change did not introduce. `make test-ha` not run.

## 2026-12-11 — Name configuration revisions by digest (Phase 84.2)

- **Added:** `configs show`, `assignments create` and `assignments update` take `--revision sha256:DIGEST`; the API takes it as a config assignment's `revision` and in `GET …/configurations/{id}/revisions/sha256:…` (ADR-094 §4). It names the newest revision of that configuration with the document; the assignment pins its number. A stored document that does not match its digest is refused (409). No migration.
- **Docs:** `docs/user/commands.md`, ADR-094 status, API spec regenerated.
- **Not implemented:** review evidence, `reviewed_revision`, promote and rollback.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. All tests pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`); with the default PostgreSQL 16 image, `TestRestoreExercise` fails because the local `pg_dump` is 15. `make gosec` and `make shellcheck` fail with findings in files this change does not touch. `make test-ha` not run.

## 2026-12-11 — Accept ADR-094, review and promotion (Phase 84.6)

- **Changed:** ADR-094 and its index entry are Accepted by the owner.
- **Not implemented:** documentation only.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests not run.

## 2026-12-11 — Propose review and promotion (Phase 84.5)

- **Added:** `docs/adr/ADR-094-review-and-promotion.md` (status Proposed) and its index entry: review evidence sent by CI on publish, a Config Policy check that can require it, revisions named by digest, and promote and rollback that each create a plan and an audit event.
- **Not implemented:** documentation only; the ADR waits for the owner's acceptance.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests not run.

## 2026-12-11 — Add the compliance report (Phase 83.3)

- **Added:** `GET /api/v1/managed/compliance-report` and `machinarchy compliance report PACK [--environment E | --host H]` (ADR-093 §3–§5): `pass`, `fail` or `unknown` with a reason per Host and check, the drift check behind each item, and counts per environment. Needs `inventory:read` and `operations:read`. It is computed when read; no migration.
- **Incomplete reports:** no check passes if there are more than 200 assignments or if the targets of an assignment that declares a pack item cannot be resolved.
- **Docs:** `docs/user/commands.md`, ADR-093 status, API spec regenerated.
- **Limitations:** a pass shows what a drift check observed, not that a Host is secure; Hosts that have reported no facts are `unsupported_platform`. The counts evaluate every selected Host on each request.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint test-race build smoke vuln` pass. `make gosec` and `make shellcheck` fail with findings in files this change does not touch. All tests also pass against PostgreSQL 15 (`scripts/db/test-postgres.sh ./... -p 1`, run after the code commit). `make test-ha` and a report from real Hosts not run.

## 2026-12-11 — Add built-in compliance baseline packs (Phase 83.2)

- **Added:** packs `debian-base` and `debian-ssh` (ADR-093 §1) and `machinarchy compliance packs` / `packs show NAME`, which prints a pack as a configuration document and warns on standard error about SSH lockout (§2, §6). The server serves them from `GET /api/v1/managed/compliance-packs` (`inventory:read`), since the CLI may only use the HTTP API (ADR-035).
- **Docs:** `docs/user/commands.md`, new "Compliance baselines" section, which says the checks are optional and change nothing until applied; API spec regenerated.
- **Not implemented:** the compliance report (83.3).
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint build smoke` and `go test ./internal/... ./docs/...` pass; `go test -race` passes on the CLI, domain, service, transport and bootstrap packages. PostgreSQL, `make test-ha` and applying a pack to a real host not run.

## 2026-12-11 — Accept ADR-093, compliance baselines (Phase 83.6)

- **Changed:** ADR-093 and its index entry are Accepted by the owner.
- **Not implemented:** documentation only.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests not run.

## 2026-12-11 — Propose compliance baselines and reports (Phase 83.5)

- **Added:** `docs/adr/ADR-093-compliance-baselines.md` (status Proposed) and its index entry: built-in baseline packs made of configuration items, and a compliance report computed from drift-check observations.
- **Not implemented:** documentation only; the ADR waits for the owner's acceptance.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`. Code tests, race detector, PostgreSQL and `make test-ha` not run.

## 2026-12-11 — Combine Phase 82 with the Go 1.27.5 upgrade

- **Changed:** merged `ai/p82-policy-enforcement` into `ai/go-1.27.5`, so one pull request carries both.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint build smoke vuln test` pass on the merged code. Race detector, PostgreSQL and `make test-ha` not run on it.

## 2026-12-11 — Upgrade Go to 1.27.5 and `golang.org/x/net` to v0.64.0

- **Security:** clears the called vulnerabilities `make vuln` reported (GO-2026-7037, 7038, 7039, 7049, 7051, 7052).
- **Changed:** `go.mod` (also `golang.org/x/crypto` v0.60.0, required by the new `x/net`), `go.sum`, the Dockerfile build image digest and the Go version in `README.md`.
- **Checks:** (`GOWORK=off`) `make vuln tidy-check verify` and `docker build --target build .` pass. Race detector, PostgreSQL, `make test-ha` and the full runtime image not run.

## 2026-12-11 — List Config Policy decisions (Phase 82.10)

- **Added:** `GET /api/v1/managed/config-assignments/{id}/decisions` and `machinarchy assignments decisions NAME` list what enforcing Config Policy revisions allowed or blocked, newest first, at most 100 (ADR-092 §5). Needs `inventory:read`.
- **Docs:** `docs/user/commands.md` (new "Enforcing a config policy" section: test, publish, read decisions), API spec, ADR-092 status.
- **Checks:** (`GOWORK=off`) `make fmt-check tidy-check vet lint smoke` pass; `make test-race` (full suite, SQLite) failed only on the pinned CLI command list, and `./internal/cli/...` passes with `-race` after adding `decisions` to it; `make test-postgres` passes on PostgreSQL 15. Fail, in code or versions this step did not change: `make vuln` (advisories fixed in Go 1.27.5 and `golang.org/x/net` v0.64.0), standalone `make gosec`, `make shellcheck` (`scripts/dev/setup-local.sh` SC1128). `make test-ha`, PostgreSQL 16 and a real agent not run.

## 2026-12-11 — An enforcing Config Policy stops enforce mode and agent catalogs (Phase 82.9)

- **Added:** enforce mode leaves out the Hosts an enforcing Config Policy blocks, using no attempt, and applies the others. If all are blocked the check is held with the policy, revision and rule (ADR-092 §3).
- **Added:** no catalog is signed for a blocked Host and one it holds is withdrawn. Hosts without an agent are not part of the catalog decision.
- **Added:** decisions on the paths `enforce_mode` and `agent_catalog`. A catalog decision has no plan. A decision that allows is stored in the same transaction as the Operations or catalog.
- **Note:** an agent that does not receive the withdrawal runs its catalog until it expires.
- **Not implemented:** decisions are not listed by API or CLI (82.10).
- **Docs:** `docs/user/commands.md`, ADR-092 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/dispatch/... ./internal/controlmanager/... ./internal/agentgateway/... ./internal/cli/... ./internal/transport/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint`, and on PostgreSQL 15 `./internal/store/` and `./internal/service/ -run 'ConfigPolic|Catalog|Enforce'` pass. PostgreSQL 16, the full suite, `make test-ha` and a real agent not run.

## 2026-12-11 — An enforcing Config Policy stops rollouts and workflow runs (Phase 82.8)

- **Added:** starting, approving and resuming a rollout, and starting a workflow run with an apply step, are refused with HTTP 409 when an enforcing Config Policy blocks a Host to be changed (ADR-092 §3).
- **Added:** a rollout pauses instead of releasing a blocked batch, and a workflow run pauses before a blocked apply step, including the other steps of its parallel stage. The reason names the policy, revision and rule.
- **Added:** the decision that allows a batch or apply step is stored in the same transaction as its Operations. A start, approval or resume sends nothing, so only its refusals are stored.
- **Note:** starting a workflow run checks every Host its apply steps would change, whatever the step's condition.
- **Not implemented:** enforce mode and agent catalogs (82.9) are not stopped; decisions are not listed by API or CLI (82.10).
- **Docs:** `docs/user/commands.md`, ADR-092 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/dispatch/... ./internal/controlmanager/... ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint`, and on PostgreSQL 15 `./internal/store/` and `./internal/service/ -run 'ConfigPolic|ConfigRollout|WorkflowRun|ConfigApply|Approv'` pass. PostgreSQL 16, the full suite and `make test-ha` not run.

## 2026-12-11 — Add `.claudeignore`

- **Added:** `.claudeignore` lists build output, local data, `go.sum` and `docs/history/archive/` as paths an AI assistant should not scan. It is a convention only, not an access control.
- **Checks:** none applicable; no tests run.

## 2026-12-11 — An enforcing Config Policy stops a manual apply and an approval (Phase 82.7)

- **Added:** a manual apply, and the approval of a held `config.apply`, are refused with HTTP 409 when the latest revision of an enforcing Config Policy has a violation for a Host to be changed (ADR-092 §2–§4). The whole apply is refused and the message names the policy, revision and rule. An enforcing revision that cannot be read blocks every Host; a database error sends nothing.
- **Added:** every such decision, allowed or blocked, is stored (table `config_policy_decisions`, added to the unreleased migration 000043, both dialects). An allowed one is written in the transaction of the apply or approval; a blocked one is also the `config_policy.blocked` audit event. Identical decisions are stored once and the latest 100 per assignment are kept.
- **Changed:** the plan output of the CLI says "the plan blocks nothing" instead of "they block nothing".
- **Not implemented:** rollouts, workflow runs (82.8), enforce mode and agent catalogs (82.9) are not stopped; decisions are not listed by API or CLI (82.10).
- **Upgrade note:** a development database that already ran migration 000043 does not get the new table.
- **Docs:** `docs/user/commands.md`, ADR-092 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/dispatch/... ./internal/controlmanager/... ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite; the baseline upgrade test did not drop the new table, was fixed and `./internal/store/` rerun), `make fmt-check vet lint`, on PostgreSQL 15 `./internal/store/`, and on PostgreSQL 16 `./internal/store/...` subpackages and `./internal/service/ -run 'ConfigPolic|ConfigApply|Approv'` pass. On PostgreSQL 16 the restore exercise in `./internal/store/` failed because the local `pg_dump` is version 15. The full suite and `make test-ha` not run.

## 2026-12-11 — A Config Policy revision has a mode (Phase 82.5)

- **Added:** `mode: report` (default) or `mode: enforce` in a Config Policy revision (ADR-092 §1), stored beside the document and returned by the API. Migration 000043 (both dialects) makes every existing revision `report`.
- **Not implemented:** `enforce` blocks nothing yet; enforcement and the decision record are roadmap 82.7–82.10.
- **Docs:** `docs/user/commands.md`, `docs/api/swagger.{json,yaml}`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/store/... ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite; one test that used `mode` as an unknown field was updated and `./internal/domain/...` rerun), `make fmt-check vet lint`, and on PostgreSQL 15 `./internal/store/...` and `./internal/service/ -run ConfigPolic` pass. PostgreSQL 16, the full suite and `make test-ha` not run.

## 2026-12-11 — A Config Policy document can be tested before publishing (Phase 82.4)

- **Added:** `POST /api/v1/managed/config-policy-tests` and `machinarchy policies test -f FILE` (ADR-092 §6). For every assignment as it is now it returns the violations and the Hosts that would be blocked if the document were enforced. Read-only; needs `inventory:read`. At most 100 assignments are listed, violating ones first, with at most 500 blocked Hosts each; totals are always given.
- **Not implemented:** `mode: enforce` and blocking (82.5).
- **Docs:** `docs/user/commands.md`, `docs/api/swagger.{json,yaml}`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/bootstrap/ ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-11 — Config Policy revisions can be scoped (Phase 82.3)

- **Added:** an optional `scope` of `environments` and `hosts` in a Config Policy revision (ADR-092 §1). Names or IDs are accepted on write and stored as IDs. A plan is evaluated only against revisions covering one of its Hosts; a revision without a scope covers every Host, as before. No migration.
- **Fixed:** `machinarchy policies --help` no longer says plans do not show violations.
- **Not implemented:** nothing blocks a change; testing (82.4) and enforcement (82.5) are next.
- **Docs:** `docs/user/commands.md`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/domain/... ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/ ./docs/...` (SQLite), `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-11 — ADR-092 accepted (Phase 82.2)

- **Docs:** the owner accepted ADR-092 (Config Policy enforcement); its status and the ADR index say so.
- **Not implemented:** scope, testing and enforcement are roadmap 82.3–82.5.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-11 — ADR-092 proposed: Config Policy enforcement (Phase 82.1)

- **Docs:** `docs/adr/ADR-092-config-policy-enforcement.md` proposes an `enforce` mode and a Host/environment scope on Config Policy revisions, which paths a violation stops, a record of every decision, and a read-only test before publishing. ADR index updated.
- **Not implemented:** nothing in the code changes; the ADR waits for the owner (82.2).
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-11 — Plans show their declared impact (Phase 81.8)

- **Added:** a plan view has an `impact` section: the declared Host Relationships that lead to a Host the plan may change, direct and transitive, at most 5 steps and 100 entries (`truncated` when more). `machinarchy assignments plan` prints it.
- **Unchanged:** computed when the plan is read; the plan hash, approval and apply are as before.
- **Docs:** `docs/user/commands.md`, `docs/api/README.md`, regenerated `docs/api/`, ADR-091 status.
- **Fixed:** the route authorization matrix test did not list the Host Relationship routes added in 81.7 and failed. It now does: listing for every role, create and delete for operators and owners.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./...` with PostgreSQL 15 and RabbitMQ 4 passed except that matrix test; `./internal/bootstrap/` passed after the fix. `make fmt-check vet lint`, `make smoke` and `make vuln` pass (`tidy-check` too). `make gosec` fails on 16 findings in `internal/domain/audit.go` and CLI file-path code, and copies of them under `.claude/worktrees/`; none is in code changed here. `make test-ha` not run.

## 2026-12-10 — Host Relationships can be declared (Phase 81.7)

- **Added:** `GET`/`POST /api/v1/managed/host-relationships`, `DELETE .../{id}` and `machinarchy hosts relationships [create|delete]`. Hosts are named by ID or name; an ambiguous name is refused. Listing needs `inventory:read`, changes `inventory:write`.
- **Not implemented:** plans do not show relationships yet (roadmap 81.8).
- **Docs:** `docs/user/commands.md`, `docs/api/README.md`, regenerated `docs/api/`, ADR-091 status.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./internal/ ./docs/...` (SQLite) passes after adding the new subcommand to the command-tree test; `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-10 — Host Relationships are stored (Phase 81.5)

- **Added:** the Host Relationship type, migration 000042 (`host_relationships`, SQLite and PostgreSQL) and its repository: at most 1000 per workspace and 100 per Host, each create and delete audited (`host_relationship.created`, `host_relationship.deleted`). Deleting a Host deletes the relationships naming it in the same transaction.
- **Not implemented:** nothing can declare one yet. The API and CLI are roadmap 81.7, the plan's `impact` section 81.8.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/store/... ./internal/domain/...` on SQLite and PostgreSQL 16 pass except `TestRestoreExercise/postgres` (local `pg_dump` 15 is older than the server); that test and the new ones pass on PostgreSQL 15. `go test ./internal/service/ ./internal/ ./docs/...`, `make fmt-check vet lint` pass. The full suite and `make test-ha` not run.

## 2026-12-10 — Plans show what depends on a drifted item (Phase 81.4)

- **Added:** in a plan, each drifted item lists as `dependents` every item of that Host that `requires` it, directly or through others, including compliant ones; `machinarchy assignments plan` prints them as `required by`. Items in conflict on the Host are left out.
- **Unchanged:** derived when the plan is read; nothing is stored, and the plan hash, approval and apply are as before.
- **Not implemented:** Host Relationships (ADR-091) are roadmap 81.5.
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./internal/service/ ./internal/cli/... ./internal/transport/http/... ./docs/...` (SQLite), `make fmt-check vet lint` pass. PostgreSQL, the full suite and `make test-ha` not run.

## 2026-12-10 — ADR-091 accepted (Phase 81.2)

- **Docs:** the owner accepted ADR-091 (Host Relationships); its status and the ADR index say so.
- **Not implemented:** Host Relationships and the plan's `impact` section are roadmap 81.5.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — ADR-091 proposed: Host Relationships (Phase 81.1)

- **Docs:** `docs/adr/ADR-091-host-relationships.md` proposes operator-declared "depends on" relationships between Hosts or their services, listed in a plan with their transitive dependents. ADR index updated.
- **Not implemented:** nothing in the code changes; the ADR waits for the owner (81.2).
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — CI: build checks and race tests run in parallel

- **Changed:** the `verify` job is split into `checks` (tidy, gofmt, vet, build, smoke, lint), `test` (race tests in three shards: `service`, `store` with `dispatch`, and all other packages) and `coverage` (joins the shard profiles into the same `machinarchy-coverage` artifact). `ci-gate` and the release job need all three. `make coverage` takes `TEST_PKGS` (default `./...`).
- **Why:** `verify` took 9m16s, of which race tests were 7m08s. The new duration is not measured.
- **Note:** Go caches use new keys, so runs start cold until a push to `main` has saved them.
- **Checks:** the workflow YAML parses and every `needs` names a job; the shard script, run locally with `make` stubbed, selects every package exactly once (1 + 2 + 92); `make coverage TEST_PKGS=…` on three small packages and the profile merge work; `go test ./docs/` passes. `actionlint`, the full test suite and the workflow on GitHub not run.

## 2026-12-10 — Faster tests: SQLite databases are migrated once per package

- **Changed (tests only):** new `internal/testutil/sqlitetest` migrates one SQLite database per test binary and copies it for each fixture, instead of running every migration each time (about a second under the race detector). Tests of migrations and upgrades still run them. PostgreSQL fixtures are unchanged and are now the slower part.
- **Measured locally** (`go test -race`, PostgreSQL 15, the five slowest packages together): 469s before, 311s after. `service` 466s → 304s, `store` 347s → 263s, `dispatch` 159s → 116s, `bootstrap` 190s → 151s, `agentgateway` 156s → 106s. The effect on CI time is not measured.
- **Checks:** (`GOWORK=off`) `go test -race -count=1 ./...` with PostgreSQL 15, `make fmt-check vet lint tidy-check` pass. `make vuln`, `make smoke`, PostgreSQL 16 and `make test-ha` not run.

## 2026-12-10 — Revisions published from a Git commit (Phase 80.3)

- **Added:** `machinarchy configs create|publish --git` (with `--git-rev`, `--git-repository`) reads the document from a commit and records commit, path and repository on the revision (ADR-090). The API takes an optional `source` on both writes and `ifChanged` on publish (200 with the latest revision when the document is the same). The source is shown by `configs show`, `configs revisions` (new `COMMIT` column), `trace`, and in the revision, explain and provenance responses; it is in the publish audit event and kept after the Configuration is deleted.
- **Security:** the server does not contact Git and does not verify a source; it refuses user information, queries and fragments in the repository address, and the CLI removes them first.
- **Schema:** migration 000041 adds a `source` column to `configuration_revisions` and `configuration_revision_history`, both dialects.
- **Compatibility:** an older server refuses `--git` (unknown member, 400).
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`, ADR-090 status.
- **Checks:** (`GOWORK=off`) `make fmt fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` with PostgreSQL 16 passes except `TestRestoreExercise`, where the local `pg_dump` 15 refuses a 16 server; that test passes on PostgreSQL 15. `make shellcheck` fails on `scripts/dev/setup-local.sh` (SC1128, file not changed here). Standalone `make gosec` (lint includes gosec) and `make test-ha` not run.

## 2026-12-10 — ADR-090 accepted (Phase 80.2)

- **Docs:** the owner accepted ADR-090 (Git source); its status and the ADR index say so.
- **Not implemented:** `--git` and the revision source are roadmap 80.3.
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — ADR-090 proposed: Git source (Phase 80.1)

- **Docs:** `docs/adr/ADR-090-git-source.md` proposes that the CLI publishes revisions from a Git commit and records commit, path and repository on each; the server never contacts Git, and the source is not verified by it. ADR index updated.
- **Not implemented:** nothing in the code changes; the ADR waits for the owner (80.2).
- **Checks:** (`GOWORK=off`) `go test ./docs/...`.

## 2026-12-10 — Plans show Config Policy violations (Phase 79.4)

- **Added:** each new plan (requested or drift check) is evaluated against the latest revision of every Config Policy (ADR-089 §3). The result is stored with the plan and shown as `configPolicies` in the plan API and by `machinarchy assignments plan`.
- **Unchanged:** detect only. The plan hash, approval, apply, rollouts, workflows, enforce mode and exit codes do not depend on violations.
- **Schema:** the unreleased migration 000040 also adds `config_plan_policy_results`, both dialects. A database that already ran the earlier 000040 (a development build of 79.3) does not get the table and must be recreated.
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`, ADR-089 status.
- **Checks:** (`GOWORK=off`) `make fmt fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` with PostgreSQL 16 passes except `TestRestoreExercise`, where the local `pg_dump` 15 refuses a 16 server; that test passes on PostgreSQL 15. `make shellcheck` fails on `scripts/dev/setup-local.sh` (SC1128, file not changed here). Standalone `make gosec` (lint includes gosec) and `make test-ha` not run.

## 2026-12-10 — Config Policy resource (Phase 79.3)

- **Added:** Config Policies (ADR-089): named, versioned rules from a closed set, read strictly (YAML or JSON). API `/api/v1/managed/config-policies` and CLI `machinarchy policies`. Reading needs `inventory:read`; create, publish and delete need an owner's login session and are audited (`config_policy.*`). At most 20 per workspace.
- **Schema:** migration 000040 adds `config_policies` and `config_policy_revisions`, both dialects.
- **Docs:** `docs/user/commands.md`, regenerated `docs/api/`, ADR-089 status.
- **Not implemented yet:** nothing evaluates a Config Policy; plans show no violations (79.4).
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check smoke` pass; `go test -race -count=1 ./...` passes on SQLite and on PostgreSQL 15. PostgreSQL 16, `make vuln`, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — ADR-089 accepted (Phase 79.2)

- **Docs:** the owner accepted ADR-089 (detect-only Config Policies); status updated in the ADR and `docs/adr/README.md`.
- **Planned, not implemented:** evaluation, API and CLI follow in 79.3.
- **Checks:** (`GOWORK=off`) `go test ./docs/...` pass.

## 2026-12-10 — ADR-089: detect-only Config Policies (Phase 79.1)

- **Docs:** proposed `docs/adr/ADR-089-config-policies.md`: owner-managed, versioned rules from a closed set, evaluated when a plan is created and shown in it, changing no hash, approval or apply. Indexed in `docs/adr/README.md`.
- **Planned, not implemented:** no code or schema changed; the ADR awaits the owner's decision.
- **Checks:** (`GOWORK=off`) `go test ./docs/...` pass.

## 2026-12-10 — `trace` command for applied configuration (Phase 78.2)

- **Added:** `machinarchy trace run RUN-ID` and `machinarchy trace plan PLAN-ID`: the revision and who published it, who requested the plan, every apply with its runs, hosts and approval decisions, and (owner login session) the audit events. `-o json|yaml` prints the whole record.
- **Docs:** `docs/user/commands.md`.
- **Known limitations:** people are shown by user ID; usernames appear only on audit events.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` on SQLite passes; a temporary test confirmed the CLI type decodes every field of the server's response. PostgreSQL, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — Applies stay traceable after deletion (Phase 78.4)

- **Changed:** deleting a configuration assignment now keeps its applied plans and their apply Operation links, and deleting a Configuration keeps who published each revision, so both provenance endpoints still answer. Plans that were never applied are still removed. Everything else treats a deleted plan as gone, as before.
- **Schema:** migration 000039 adds `config_plan_history`, `config_apply_history` and `configuration_revision_history`, filled in the deleting transaction and read only by provenance. They hold no item content.
- **Fixed:** provenance no longer lists a `configuration.deleted` event as one of the revision's events.
- **Known limitations:** nothing deleted before this migration can be recovered. The history rows have no retention limit.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 passes. PostgreSQL 16, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — Provenance of applied configuration (Phase 78.1)

- **Added:** `GET /api/v1/managed/config-plans/{id}/provenance` and `GET /api/v1/managed/operations/{id}/provenance`: the revision and who published it, who requested the plan, every apply of the plan (older ones included; a rollout or workflow run counts as one) with its Operations, Hosts and approval decisions, and the audit events that name them.
- **Access:** readers and above; audit events only for an owner's login session.
- **Store:** reads every apply Operation of a plan; the audit listing can filter by plan ID. No schema change.
- **Docs:** `docs/user/commands.md`, OpenAPI spec.
- **Known limitations:** no CLI yet (78.2). Deleting an assignment deletes its plans, so its applies can then be traced only through the audit trail. An enforce apply is recorded under the assignment's last editor; the standing approval's event is not linked. Up to 200 Operations are listed.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint tidy-check vuln smoke` pass; `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 passes. PostgreSQL 16, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run.

## 2026-12-10 — Migration lock wait no longer hits statement_timeout

- **Fixed:** waiting for the PostgreSQL migration lock was cancelled after `statement_timeout`, so a replica starting during another's long migration failed, and `TestPostgresStatementTimeout` failed in CI when packages migrated in parallel. The wait is now bounded by the migration timeout only.
- **Tests:** regression test that holds the lock longer than the statement timeout.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint` pass. New test fails without the fix with the CI error. Full `go test -race -count=1 ./...` with PostgreSQL 16: all pass except `TestRestoreExercise` (local `pg_dump` 15 against a 16 server) and one NATS e2e readiness timeout; after a final small refactor, `internal/store` and `test/e2e` rerun on PostgreSQL 15 pass. `make test-ha` not run.

## 2026-12-10 — Explain API and CLI (Phase 77.2)

- **Added:** `machinarchy explain host NAME` and `machinarchy explain item ASSIGNMENT ITEM`, over `GET /api/v1/managed/hosts/{id}/explain` and `GET /api/v1/managed/config-assignments/{id}/items/{item}/explain`. The output puts the reasons first, then the last apply, the last plan, the desired items and, for owners with a session, audit events.
- **Access:** readers and above; changes and Host messages still need `runs:execute`. An unknown item is a 404.
- **Docs:** `docs/user/commands.md`, OpenAPI spec. No schema change.
- **Not implemented:** actors are shown as user IDs outside audit events. A rollout that has not reached a Host is not given as a reason.
- **Checks:** (`GOWORK=off`) `make fmt-check vet lint vuln smoke` pass; `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 passes. `make tidy-check` passed before the final lint fixes. PostgreSQL 16, standalone `make gosec` (lint includes gosec), `make shellcheck` and `make test-ha` not run. Not tried against a real Host.

## 2026-12-10 — Explain read model (Phase 77.1)

- **Added:** a service read model that explains one Host, or one item of a configuration assignment: desired items, the pinned revision, the last plan and last apply with who made them, and why anything was skipped, failed or is held back. Audit events of the assignment are included for workspace owners with a session only; callers without `runs:execute` see classes, not changes or Host messages.
- **Store:** new reads for an assignment's plans and a Host's latest apply; the audit listing can filter by target. No schema change.
- **Not implemented:** no API or CLI yet (77.2). A rollout that has not reached a Host is not given as a reason.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make test` and `make test-postgres` on PostgreSQL 15 pass. Race detector, PostgreSQL 16, `make test-ha` not run.

## 2026-12-10 — Workflow API, CLI and run status (Phase 85.3)

- **Added:** workflows are usable through `/api/v1/managed/workflows` and `/api/v1/managed/workflow-runs/{id}` (create, publish, read, start, pause, resume, abort, approve, reject) and `machinarchy workflows`. A run's status shows batches and, for each stage, step and Host, state, failure or skip reason, timing and Operation; each workflow has a run history, newest first.
- **Fixed:** the API server's service now gets the identity store that workflow runs require.
- **Docs:** `docs/user/commands.md`, `docs/operator/execution.md`, `docs/product/status.md`, ADR-088, OpenAPI spec. No schema change.
- **Not implemented:** deleting a workflow, scheduled workflow runs.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race -count=1 ./...` on SQLite and PostgreSQL 15 pass. PostgreSQL 16 not run; `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Declared compensation in workflow runs (Phase 85.2)

- **Added:** when a step with `onFailure: compensate` fails on a Host, the `compensate` steps of every step that succeeded there run, the last such step's first; then the Host stops (ADR-088 §7). `stop`, the default, sends nothing more. Each compensation Operation is audited (`workflow.run_compensation_started`).
- **Behaviour:** the failure threshold pauses the run after compensation. A failed, timed-out or refused compensation pauses it at once with reason `compensation_failed`. A paused or aborted run sends no compensation. A step refused by the execution policy is now stored as a failed result. No schema change.
- **Not implemented:** no API or CLI (85.3).
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, except `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15); it passes against PostgreSQL 15. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Parallel stages and step conditions in workflow runs (Phase 85.1)

- **Added:** workflow runs execute `parallel: true` stages and `when.hostMatches` conditions (ADR-088 §7). The steps of a parallel stage start together and the run goes on only when all of them ended. A false condition skips the step for that Host, recorded as `skipped` with reason `condition_false`; it is not a failure.
- **Safety:** all steps of a parallel stage are checked before anything is sent, and its approval steps are decided before any of its steps starts. A condition that cannot be evaluated refuses the run, or pauses it later. No schema change.
- **Not implemented:** compensation is still refused (85.2). No API or CLI (85.3).
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, with two exceptions: `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15) passes against PostgreSQL 15, and `TestPostgresStatementTimeout` timed out waiting for the migration lock in the full run and passed when rerun alone. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Apply and health check steps in workflow runs (Phase 76.5)

- **Added:** workflow runs execute `apply` and `health_check` steps (ADR-088 §2, §4). Whoever starts a run passes one reviewed plan, by ID and hash, for each assignment the steps name (owner decision; ADR-088 §4 amended). An apply step sends only the planned changes; a health check waits its delay, observes every item and fails any Host that is not compliant.
- **Safety:** each batch is checked against every plan before its first step. The approval policy for `config.apply` holds the whole run. While a run that applies an assignment is unfinished, that assignment takes no other apply, rollout or run; a changed or deleted assignment aborts the run. Secret references resolve for a run's health check under the same rules as a rollout gate.
- **Schema:** migration 000038 adds `workflow_run_plans` and `workflow_runs.check_at`.
- **Not implemented:** no API or CLI (85.3). Parallel stages, conditions and compensation are still refused (85.1, 85.2). A version with two apply steps of one assignment is refused.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, except `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15); it passes against PostgreSQL 15. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Workflow runs execute sequential steps (Phase 76.4)

- **Added:** a workflow run takes fixed Hosts through the steps of one version in batches, each step an ordinary Operation, started by a new workflow controller (ADR-088 §4–§8). A failed Host takes no later step; at the failure threshold (default 1) the run pauses and sends nothing further. A Host without a result 5 minutes after the step's timeout counts as failed and the Operation is cancelled. As for rollouts, a run with no Host left to run ends `completed`, with the failures recorded.
- **Safety:** the execution setting and allow list, the stored actor, the approvals and each Host's generation and Access Profile are checked again before each step; a Host under an `enforce` assignment without an active window or suppression is sent nothing. Approval is needed when the policy asks for it over all the run's Hosts, and at each `approval` step; never by whoever created or last resumed the run. A Host is in at most one unfinished run.
- **Schema:** migration 000037 adds `workflow_runs`, `workflow_run_hosts`, `workflow_run_results` and `workflow_run_claims`. New `workflow.run_*` audit events.
- **Not implemented:** no API or CLI (85.3), so nothing outside the service can start a run yet. A run refuses `apply` and `health_check` steps (76.5), and parallel stages, conditions and compensation (85.1, 85.2). Runs are not pruned by retention.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `make vuln`, `make smoke` and `go test -race ./...` on SQLite and PostgreSQL 16 pass, except `TestRestoreExercise` on PostgreSQL 16 (local `pg_dump` is version 15); it passes against PostgreSQL 15. `make test-ha` not run. No run against a real Host or agent.

## 2026-12-10 — Versioned workflow resource with validation (Phase 76.3)

- **Added:** workflows with numbered, immutable versions (ADR-088 §1): strict YAML or JSON parsing, the five step kinds, size and count bounds, and the execution policy applied to every command when a version is written. Domain, service and store only.
- **Security:** writing needs `runs:execute`, reading `operations:read`. Documents are sealed at rest and included in key rewrap; arguments, task input and the digest are hidden without `runs:execute`; audit events (`workflow.created`, `workflow.published`) record the name and version only.
- **Schema:** migration 000036 adds `workflows` and `workflow_versions`.
- **Not implemented:** no API, CLI, delete or execution. `parallel`, `when` and `compensate` are validated and stored, but nothing acts on them.
- **Checks:** (`GOWORK=off`) `make fmt`, `make vet lint`, `go test ./...` (SQLite), and on PostgreSQL 15 `go test ./internal/store/` and the workflow service test pass. `make test-postgres` (PostgreSQL 16) failed only in `TestRestoreExercise` because the local `pg_dump` is version 15. Race detector, `make vuln`, `make smoke` and `make test-ha` not run.

## 2026-12-10 — ADR-088 accepted (Phase 76.2)

- **Changed (docs only):** the owner accepted ADR-088 (multi-step workflows).
- **Not implemented:** there is no workflow resource or execution yet (76.3, 76.4, 85.1–85.3).
- **Checks:** `GOWORK=off go test ./docs/...` pass. No code changed, so no other checks run.

## 2026-12-10 — Workflow ADR proposed (Phase 76.1)

- **Docs:** ADR-088 proposes multi-step workflows (vision G4): versioned stages of `run`, `capability`, `apply`, `health_check` and `approval` steps, run over Hosts in batches through ordinary Operations; plans and approval fixed when a run is created; `hostMatches` conditions, per-step timeouts, `stop` or declared `compensate`. It scopes out a Host maintenance state, expressions and step outputs. Indexed in `docs/adr/README.md`.
- **Status:** proposed only; awaits owner acceptance (76.2). Nothing implemented.
- **Checks:** `go test ./docs/...` pass. No code changed, so no other checks run.

## 2026-12-10 — Data race in a dispatch test fixed

- **Fixed (test only):** the parallel subtests of `TestConfigSecretsOnAgentHosts` shared the parent's `err`, which could fail a run with the race detector.
- **Checks:** (`GOWORK=off`) `make fmt`, `go test -race -count=20 -run TestConfigSecretsOnAgentHosts ./internal/dispatch/` and `make coverage` (full suite with race detector) pass.

## 2026-12-10 — Rolling back an assignment, documented and tested (Phase 75.5)

- **Docs:** rollback is moving an assignment to an earlier revision, then a normal plan and apply (owner's choice over a rollback command). `docs/operator/execution.md` lists what that restores per item type and how to compensate for the rest; `docs/user/commands.md` links to it.
- **Tests:** a rollback sends nothing until applied, sends only what the earlier revision declares, and aborts an unfinished rollout; an explicit `absent` item removes what it leaves behind.
- **Limitations:** no new behavior. Nothing refuses a rollback of items that cannot be undone. The per-type host behavior is taken from the item documentation and was not tried on a real Host.
- **Checks:** (`GOWORK=off`) `make fmt`, `make fmt-check tidy-check vet lint`, `go test ./docs/...`, `make vuln`, `make smoke`, `make test-postgres` on PostgreSQL 15 and the rollback, rollout and apply service tests on PostgreSQL 16 pass. `make coverage` (race detector) failed once on an existing data race between parallel subtests in `internal/dispatch/config_secrets_test.go`, which this change does not touch; every other package passed, and `go test -race ./internal/dispatch/` passed on rerun. `TestRestoreExercise` failed on PostgreSQL 16 and passed on 15. `make test-ha` not run.

## 2026-12-10 — Batch size limit per assignment (Phase 75.4)

- **Behavior:** an assignment may set `maxBatchSize`, the most Hosts changed at once (owner's choice of blast-radius limit, vision G3). An apply without a rollout that would change more is refused; so is a rollout whose `batchSize` or `canarySize` is larger. The limit is checked again before each batch, which pauses the rollout. Detect mode only, since enforce applies are not batched (ADR-085 §6). Without it nothing changes.
- **API and CLI:** optional `maxBatchSize` on config assignments; `assignments create|update --max-batch-size N` (`0` removes it). An older client that updates an assignment drops the limit, because an update replaces the whole definition.
- **Schema:** migration 000035 adds `config_assignments.max_batch_size`; the assignment audit events record it.
- **Not implemented:** no limit on the total Hosts of a rollout beyond `maxTargets`, and no failure cap.
- **Checks:** (`GOWORK=off`) `make fmt`, `make api-docs`, `make fmt-check vet lint`, `go test ./...`, `make test-postgres` on PostgreSQL 15, and the service batch-limit, rollout, apply and assignment tests on PostgreSQL 16 pass. Race detector, `make vuln`, `make smoke`, `make test-ha` and real Hosts not run.

## 2026-12-10 — Second approval after a rollout's canary (Phase 75.3)

- **Behavior:** a rollout that needs approval and has a canary now needs two (ADR-087): the first covers the canary, the second is asked once the canary has succeeded and passed its health gate. Nothing is sent while it waits; rejection or expiry aborts. Other rollouts, and those created before the upgrade, keep one approval.
- **API and CLI:** `POST /config-rollouts/{id}/approve` and `/reject` take `{"stage": 1|2}` (no body means 1) and refuse a stage that is not waiting; `assignments rollout approve|reject --stage`. `GET /config-rollouts/{id}` adds `twoStages` and `secondApproval`.
- **Security:** neither approval may come from whoever started the rollout, nor the second from whoever last resumed it. The store refuses a release after the canary without a stored second approval. New audit event `config_assignment.rollout_approval_requested`; approval, rejection and request events name the stage.
- **Schema:** migration 000034 adds `config_rollouts.two_stages`, `created_by_user_id` and `second_approval`.
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 `make test-postgres` plus the rollout and apply service tests pass. No real Hosts; `make test-ha` not run.

## 2026-12-10 — ADR-087 accepted (Phase 75.2)

- **Changed (docs only):** the owner accepted ADR-087 (second approval after a canary). The Proposed status added to the ADR index for it is removed again.
- **Not implemented:** one approval still covers a whole rollout.
- **Checks:** `GOWORK=off go test ./docs/...` and `make fmt` pass.

## 2026-12-10 — ADR-087 proposed: second approval after a canary (Phase 75.1)

- **Added (docs only):** `docs/adr/ADR-087-canary-stage-approval.md`, status Proposed: a rollout that needs approval and has a canary asks for a second approval before the other Hosts. The ADR index gains the Proposed status again.
- **Not implemented:** one approval still covers a whole rollout.
- **Checks:** `GOWORK=off go test ./docs/...` and `make fmt` pass.

## 2026-12-10 — Health gates between rollout batches (Phase 74.4)

- **Added:** `rollout.healthGate.delaySeconds` (0–3600, default 60) on `POST /config-plans/{id}/apply`, and `assignments apply --health-gate [--health-gate-delay]` (ADR-086 §3–§6). `GET /config-rollouts/{id}` and `assignments rollout show` show each batch's gate and the Hosts that failed it.
- **Behavior:** after every batch but the last, `config.observe` checks every item on the Hosts that succeeded; the next batch is released only when all are compliant. Anything else, including no result in 20 minutes, pauses the rollout. Resume runs the gate again. Rollouts without a gate are unchanged.
- **Security:** the checks made before a release also run before a gate sends anything. Secrets of a gate's Operations resolve through the rollout's plan, only while that gate is checking and the rollout is running. Resume also confirms protected environments of the Hosts still to be checked. New audit events `config_assignment.rollout_gate_started`, `_gate_passed`, `_gate_failed`.
- **Schema:** migration 000033 adds `config_rollouts.health_gate_delay` (-1 = no gate) and `gates`.
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 `make test-postgres` plus the rollout and apply service tests pass. No real Hosts; `make test-ha` not run.

## 2026-12-10 — Rollouts can start with a canary batch (Phase 74.3)

- **Added:** `rollout.canarySize` on `POST /config-plans/{id}/apply` and `assignments apply --canary-size` (ADR-086 §2): the first batch has that size, from 1 to one less than the Hosts to change. `GET /config-rollouts/{id}` and `assignments rollout show` show it.
- **Behavior:** one failed canary Host aborts the rollout, whatever the failure threshold, also while paused. A canary Host refused at release means nothing is sent to any Host. Rollouts without a canary are unchanged.
- **Schema:** migration 000032 adds `config_rollouts.canary_size`, default 0.
- **Not implemented:** health gates (74.4).
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 `make test-postgres` plus the rollout and apply service tests pass. No real Hosts; `make test-ha` not run.

## 2026-12-10 — ADR-086 accepted (Phase 74.2)

- **Changed (docs only):** the owner accepted ADR-086 (canary batches and health gates). The Proposed status added to the ADR index for it is removed again.
- **Not implemented:** canary and health-gate code starts with 74.3.
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — ADR-086 proposed: canary batches and health gates (Phase 74.1)

- **Added (docs only):** `docs/adr/ADR-086-canary-health-gates.md`, status Proposed: a rollout may start with a canary batch that must fully succeed, and may observe each batch's items after a delay before releasing the next. The ADR index gains the Proposed status again.
- **Not implemented:** nothing in the code changes until the owner accepts the ADR (74.2).
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — Start, watch, resume and abort a rollout (Phase 73.5)

- **Added (API):** `POST /config-plans/{id}/apply` takes `rollout` (`batchSize`, `failureThreshold`); `GET /config-rollouts/{id}` returns state, reason and per-batch and per-Host results; `POST .../pause`, `/resume`, `/abort`, `/approve`, `/reject`. CLI: `assignments apply --batch-size --failure-threshold` and `assignments rollout show|pause|resume|abort|approve|reject`.
- **Security:** resume needs `runs:execute`, confirms the protected environments of the unreleased Hosts again, and is refused when the approval no longer holds, the assignment changed or the lifetime ended. Approve and reject need `runs:approve` and someone other than whoever started the rollout. New audit events `config_assignment.rollout_approved`, `rollout_rejected`, `rollout_resumed`.
- **Changed:** reading the apply of a rolled-out plan covers all released batches, has `rolloutId`, and stays `pending` until the rollout ends.
- **Beyond ADR-085 §4:** abort also withdraws a rollout that waits for approval.
- **Not implemented:** web UI; listing rollouts (the ID comes from the start request or from reading the plan's apply).
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make vuln`, `make smoke`, and on PostgreSQL 15 the store tests and the rollout and apply service tests pass. The 100-Host exit check is a service test with simulated Host results; no real Hosts. `make test-ha` not run.

## 2026-12-10 — Rollouts release one batch at a time and pause on failures (Phase 73.4)

- **Added:** a `config_rollout` controller (ADR-085 §2–§5). It records each released Host's result, releases the next batch only when the previous one's Operations have ended, and pauses when failures reach the threshold. A Host that no longer matches the rule, changed, or gained a conflicting item is sent nothing and counts as failed. State and Operations are written in one version-checked transaction, so a restart or second replica cannot release a batch twice.
- **Fails closed:** the rollout is aborted when its assignment changed, after 24 hours, or when nobody approved it in time; it pauses when its actor or approver lost the permission, the policy newly requires approval, a Host is in an unconfirmed protected environment, or the rule matches more than `maxTargets`.
- **Audit:** `config_assignment.rollout_batch_released`, `rollout_paused`, `rollout_aborted`, `rollout_completed`, by `rollout-controller`.
- **Not implemented:** there is no API or CLI, so nothing can start, approve, resume or abort a rollout yet (73.5); reading the apply of a rolled-out plan still shows only its latest batch.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `make coverage` (full suite with race detector, e2e included), `make test-postgres POSTGRES_IMAGE=postgres:15-alpine`, the rollout and apply service tests on PostgreSQL 15, `make vuln` and `make smoke` pass. `make test-ha` not run.


## 2026-12-10 — Rollout state is stored (Phase 73.3)

- **Added:** a rollout type with its validation (ADR-085): batch size, failure threshold (default 1), batches fixed at creation in plan order, per-Host planned items and fingerprints, per-batch status. Migration 000031 adds `config_rollouts` and `config_rollout_hosts` (both engines, additive). Creating a rollout is audited as `config_assignment.rollout_created`.
- **Rules:** an assignment has at most one unfinished rollout and takes no apply while it has one; assignments in `enforce` mode are refused. Applies without a rollout behave as before. Deleting an assignment removes its rollouts, as it removes its plans.
- **Not implemented:** nothing creates, releases or pauses a rollout yet (73.4), and there is no API or CLI (73.5).
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test -race ./internal/domain/... ./internal/store/...`, `make test-postgres POSTGRES_IMAGE=postgres:15-alpine`, and `go test` for `internal`, `internal/service`, `internal/bootstrap`, `internal/transport/...`, `internal/controlmanager` and `docs` pass. `make test-ha`, e2e and the full suite not run.

## 2026-12-10 — ADR-085 accepted (Phase 73.2)

- **Changed (docs only):** the owner accepted ADR-085 (batched rollouts). The Proposed status added to the ADR index for it is removed again.
- **Not implemented:** rollout code starts with 73.3.
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — ADR-085 proposed: batched rollouts (Phase 73.1)

- **Added (docs only):** `docs/adr/ADR-085-rollouts.md`, status Proposed: a config apply may be released in batches that pause at a failure threshold. The ADR index gains a Proposed status.
- **Not implemented:** nothing in the code changes until the owner accepts the ADR (73.2).
- **Checks (GOWORK=off):** `go test ./docs/...` passes.

## 2026-12-10 — Agent gateway store calls have a deadline (Phase 59.4)

- **Fixed:** the store calls of agent registration, lease renewal and signature-key lookup, and delivery provisioning, are bounded by the gateway's connect timeout (default 5s) and end when the request is cancelled; before, a hung database held them forever. Register and renew answer a retryable `unavailable`; a message whose key cannot be looked up is refused as before.
- **Known limitation:** the live-lease check for results and command streams still uses the caller's context only.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test -race` for `internal/agentgateway`, `internal/transport/grpc` and `internal/bootstrap`, `go test` for `internal`, `docs` and `test/e2e`, and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.

## 2026-12-10 — `__Host-` session cookie that expires with the session (Phase 59.3)

- **Changed (security):** in production the session cookie is `__Host-auth_token`, so a sibling subdomain cannot plant it; `auth_token` is ignored there. Development keeps `auth_token`.
- **Fixed:** the cookie's `Max-Age` and `Expires` follow `MACHINARCHY_SESSION_TTL` instead of a fixed 24h.
- **Upgrade note:** existing browser sessions end; log in again. Scripts that send the cookie must use the new name. Bearer tokens are not affected.
- **Checks (GOWORK=off):** `make fmt`, `make api-docs`, `make fmt-check vet lint`, `go test` for `internal/transport/...`, `internal/cli/...`, `internal/bootstrap`, `internal`, `docs` and `test/e2e`, `go test -race` for `internal/transport/http/...` and `internal/bootstrap`, and `make smoke` pass. Not tried with a real browser. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/operator/settings.md`, regenerated OpenAPI files.

## 2026-12-10 — Cookie-authenticated writes must be same-origin (Phase 59.2)

- **Added (security):** a `POST`, `PUT`, `PATCH` or `DELETE` under `/api/v1` authenticated by the session cookie needs `Sec-Fetch-Site: same-origin`, or an `Origin` that is the request host or in `MACHINARCHY_CORS_ALLOWED_ORIGINS`; otherwise 403, audited as `authz.denied` with target `cross_origin`. In production a plain-http origin of the same host is refused. Bearer requests are exempt.
- **Upgrade note:** a script that sends the session cookie must also send `Origin`. Behind a proxy that rewrites `Host`, the public origin must be configured.
- **Known limitation:** `POST /api/auth/logout` is outside the guard.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test` for `internal/transport/...`, `internal/cli/...`, `internal/bootstrap`, `internal`, `docs` and `test/e2e`, `go test -race` for `internal/transport/http/...` and `internal/bootstrap`, and `make smoke` pass. Not tried with a real browser. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/operator/settings.md`, `docs/operator/observability.md`.

## 2026-12-10 — One strict JSON body decoder for the API (Phase 59.1)

- **Changed (security):** every route with a body decodes it with `internal/transport/http/jsonbody`. A body that is not `application/json` (form, `text/plain`, none declared) gets 415 and is not read, so an HTML form can no longer post to the API. Unknown members and trailing values get 400. Replaces `c.Bind`, `bindStrict` and the runtime-config decoder.
- **Upgrade note:** clients that send extra fields or a non-JSON content type now fail.
- **Changed:** the runtime-config routes are bounded by the server body limit (default 1 MiB) instead of their own 2 MiB truncation.
- **Not done:** the CSRF guard for cookie sessions (59.2); routes without a body still accept any request.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test` for `internal/transport/...`, `internal/cli/...`, `internal/bootstrap`, `internal`, `docs` and `test/e2e`, `go test -race` for `internal/transport/http/...` and `internal/bootstrap`, and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/api/README.md`, regenerated OpenAPI files.

## 2026-12-09 — JSON logging before configuration loads (Phase 58.3)

- **Fixed:** `api`, `controlmanager` and `monolith` install the JSON logger at `info` before loading configuration, so a configuration error is a JSON line on stdout (before: plain text on stderr). The configured level applies once it is loaded.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go build ./...`, `go test ./cmd/... ./internal/ ./docs/...` and `make smoke` pass. Race detector, PostgreSQL, `make test-ha` and the full suite not run.

## 2026-12-09 — Log lines carry a `component` attribute (Phase 58.2)

- **Implemented:** `store.Config` takes a logger and bootstrap hands every part it builds the process logger with `component` set: `store-migrations`, `store-accounts`, `store-resources`, `store-agents`, `store-management`, `control-manager`, `host-prober`, `scheduler`, `drift-checker`, `dispatcher`, `operation-controller`, `facts-refresh`, `packages-refresh`, `facts-history`, `output-retention`, `audit-anchor`, `denial-audit`, `token-audit`, `agent-keys`, `agent-secrets`, `agent-delivery`. Broker, delivery, gateway and gRPC lines already had one.
- **Known limitation:** direct `slog` calls (for example in bootstrap, and the HTTP server's error log) still have no `component`.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go build ./...`, `go test -race` for `internal/store/...`, `internal/bootstrap`, `internal` and `docs`, and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.

## 2026-12-09 — `MACHINARCHY_LOG_LEVEL` overrides the stored log level (Phase 58.1)

- **Fixed:** the variable (or `--log-level`, or the bootstrap file) was replaced by the stored `logging.level` right after start. When set, it now pins the level of that process, also across later configuration publishes. Unset, the stored level applies and hot reload works as before. A `log level` line at start shows level and source.
- **Upgrade note:** a deployment that already sets the variable (the old `.env.example` set `info`) no longer follows `logging.level`; remove it to change the level at runtime. `.env.example` now leaves it commented out.
- **Checks (GOWORK=off):** `make fmt`, `make fmt-check vet lint`, `go test -race` for `internal/bootconfig`, `bootstrap` and `runtimeconfig`, `go test ./internal/ ./docs/...` and `make smoke` pass. PostgreSQL, `make test-ha` and the full suite not run.
- **Docs:** `docs/operator/settings.md`, `docs/developer/local-environment.md`.

## 2026-12-09 — Events trigger early drift checks (Phase 72.1)

- **Implemented:** a `detect` or `enforce` assignment is checked before its interval when it changed, or when a Host it matches had an event (agent enrolment, agent reconnect after an expired lease, changed facts). At most once per 5 minutes after its previous check; events in between collapse into one. Early checks share the 20-per-step budget. Log line `drift check handled` has a `trigger` field.
- **Schema:** migration `000030_config_host_events` (SQLite and PostgreSQL), one row per Host.
- **Known limitations:** the cooldown is fixed, not configurable; it is per assignment, so a Host matched by several assignments can get one early check from each. A Host that starts matching only through a label or group change triggers nothing. Not tried against a real agent.
- **Checks (GOWORK=off):** `make fmt`, `make vet`, `make lint`, `go test -race ./...` (SQLite), PostgreSQL 15 for `internal/store/...`, `service`, `agentgateway`, `controlmanager`, `bootstrap` and `transport/...`, `make smoke`, `make test-ha`, `make vuln` and `make tidy-check` pass. With the default PostgreSQL 16 image, `TestRestoreExercise` fails locally because the installed `pg_dump` is 15. Fuzz, `make images` and a run with a real agent not done.
- **Docs:** `docs/operator/observability.md`, `docs/developer/architecture.md`.

## 2026-12-09 — Local runs of agent catalogs are stored and shown (Phase 71.2c)

- **Implemented:** results of runs an agent made on its own are stored once by agent and `operation_id`, however often it repeats them after reconnecting (migration `000029_config_local_runs`, SQLite and PostgreSQL). A run is kept only if that agent holds the catalog at that revision or a later one; of its output only item IDs, statuses and error classes are kept; the newest 20 per assignment and Host stay. Local runs are not enforcement attempts.
- **Implemented:** the assignment drift view has a `local` list (and each Host drift entry a `local` object): delivery state, `notConvergingLocally`, catalog expiry, last local run with changed and failed items, dropped results, and `catalogSuspended`. `assignments drift` and `hosts drift` print it. Swagger regenerated.
- **Deviation:** `catalog_suspended` is shown in the drift views, not as a Host status condition, which the Host check overwrites.
- **Known limitation:** the controller signs a new revision at half the validity, and the agent starts it with fresh failure and flapping counters. While an agent is connected, its own suspension therefore lasts at most that long (30 minutes by default). The controller's enforcement suspension (70.1) still removes the catalog. No audit event or metric for local runs; not tried against a real agent.
- **Checks (GOWORK=off):** `make fmt-check`, `make vet`, `make lint`, `go test -race ./...` (SQLite), PostgreSQL 15 for `internal/store/...`, `service`, `agentgateway`, `controlmanager`, `bootstrap` and `transport/...`, `make smoke`, `make test-ha`, `make vuln` and `make tidy-check` pass. `tidy-check` first failed on two `go.sum` lines of protocol v0.1.12 left by 71.2a; they are removed. Fuzz, `make images` and a run with a real agent not done.
- **Docs:** `docs/user/commands.md`, `docs/operator/observability.md`.

## 2026-12-09 — Controller delivers and withdraws agent-local catalogs (Phase 71.2b)

- **Implemented:** a newly signed catalog is queued for the agent as `catalog.install`, in the same transaction, and sent again if that command expired undelivered. `catalog.remove` is queued, and repeated until answered or the catalog expires, when the Host may no longer hold it: a maintenance window or suppression, a suspended item (70.1; the Host's whole catalog goes), a lost standing approval or editor permission, a changed assignment (local convergence or enforce turned off), a Host that no longer matches, or a Host moved to another agent. Migration `000028_config_catalog_delivery` (SQLite and PostgreSQL): catalog commands share the `agent_result_acks` queue (new `type`, `input`); `config_catalogs` records the delivery state and the agent's result code.
- **Implemented:** a Host is stored as not converging locally when the agent answers `local_convergence_disabled`, or takes an install and never answers (`unanswered`: an agent too old to know the command discards it). The next signature tries again; pushed applies are unaffected.
- **Limitations:** the delivery state is stored and a refusal is logged, but no API or CLI shows it yet. Results of local runs are still acknowledged and dropped (71.2c). A deleted assignment sends no removal; its catalogs run until they expire, as on an offline Host. Not tried against a real agent.
- **Checks (GOWORK=off):** `go test -race ./...` (SQLite) pass; `make lint`; `internal/store/...`, `internal/service`, `internal/agentgateway`, `internal/controlmanager` on PostgreSQL 15 pass. Smoke, HA and `make security` not run.
- **Docs:** `docs/user/commands.md`.

## 2026-12-09 — Controller signs agent-local convergence catalogs (Phase 71.2a)

- **Implemented:** the controller pins `machinarchy-agent/protocol` v0.1.14, the release with catalogs that carry no fingerprints (ADR-0015 D9). An enforce assignment may set `localConvergence` (API, CLI `--local-convergence`, `--local-interval` default 15m, 5m to 24h, `--local-window` default 1h, at least twice the interval, at most 24h); other modes refuse it. Migration `000027_config_local_convergence` (SQLite and PostgreSQL) adds those columns and the table `config_catalogs`: the last signed catalog per assignment and Host, with its revision, validity and the excluded items.
- **Implemented:** `SyncConfigCatalogs`, run by the drift checker after each step, signs one `agentv1.Catalog` per matched Host that an agent serves, and signs it again at half its validity or when the assignment changes (the catalog revision grows each time). It issues only where an enforce apply would act: standing approval valid, last editor still able, no whole-assignment pause or Host suppression, protected-environment Hosts only if the approval names them, at most `maxTargets` Hosts. Items that use a secret, items that require one, and items another assignment also manages are left out and listed on the stored catalog.
- **Not implemented (71.2b, 71.2c):** delivery of `catalog.install`/`catalog.remove`, removal on pause or suspension, storing local results, not-converging-locally state, offline and reconnect tests. No audit event per issued catalog (the assignment's approval and changes are audited). The controller does not yet verify that the agent runs a version with catalog support.
- **Checks (GOWORK=off):** `go test -race ./...` (SQLite), `make lint`, and `internal/store`, `internal/service`, `internal/controlmanager` on PostgreSQL 15 pass; smoke and HA not run. `TestProtocolGoldenFixtures` now also verifies the three catalog fixtures of the protocol module.
- **Docs:** `docs/user/commands.md`; swagger regenerated.

## 2026-12-09 — Maintenance windows and suppression of enforcement (Phase 70.2)

- **Decision (owner, 2026-12-09, recommendation accepted):** windows live on the assignment; a window is a blackout (no enforcing inside it), not an allow-window; suppression covers enforcement only and never hides drift. Deviation from the recommendation: setting a pause needs what editing an assignment needs (`inventory:write` and `runs:execute`), not an owner, because an editor can already switch the assignment to `detect`; every pause is audited with its reason.
- **Added:** migration `000026_config_enforcement_pauses` (SQLite and PostgreSQL). A **window** (`startsAt`, `endsAt`, at most 7 days, starting within a year, whole assignment) and a **suppression** (starts now, at most 30 days, whole assignment or one Host) with a required reason (1 to 200 characters). While one holds, `EnforceConfigCheck` applies nothing and counts no attempt: the check is `held` with the reason (a suppressed Host alone is left out and the others are applied); the assignment shows `enforcement.state: paused`. At most 20 pauses that have not ended per assignment. API: `GET|POST /api/v1/managed/config-assignments/{id}/pauses`, `DELETE .../pauses/{pauseId}`; the drift view has a `pauses` list. CLI: `assignments pause NAME --until T --reason R [--from T | --host H]`, `assignments resume NAME PAUSE-ID`, pauses listed by `assignments drift`. Audit: `config_assignment.enforcement_paused` and `config_assignment.enforcement_resumed`. Swagger regenerated; docs in `docs/operator/observability.md` and `docs/user/commands.md`.
- **Limitations:** times are absolute UTC instants (no recurrence, no time zone); a pause covers an assignment or a Host, not one item; an assignment edit does not end a pause; no notification when one ends; not tried on a live controller. Suspension from 70.1 still has no manual resume other than editing the assignment.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make api-docs`, and with PostgreSQL 15 (`POSTGRES_IMAGE=postgres:15-alpine`): `./internal/store/...`, `./internal/service`, `./internal/controlmanager`, `./internal/bootstrap`, `./internal/transport/...` (passed). **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`.

## 2026-12-09 — Suspend enforcement of items that keep drifting (Phase 70.1)

- **Added:** an item on a Host that is still drifted after its last allowed enforce apply (3 per assignment version) is now suspended once, with a reason and time, instead of being held silently. Migration `000025_config_enforcement_suspension` (SQLite and PostgreSQL) adds `suspended_at` and `suspended_reason` to `config_enforcement_attempts`. The check's enforcement record says how many items were suspended. `GET /api/v1/managed/config-assignments/{id}/drift` has a new `suspended` list (host, item, attempts, since, reason; current assignment version only) and `machinarchy assignments drift` prints it. A suspension ends with the row: an assignment edit or a calm period of compliance.
- **Limitations:** a failed apply and drift that returns after a successful apply are not told apart (one reason); no suspension audit event or metric, no manual resume (edit the assignment); maintenance windows and suppression are 70.2; not tried on a live controller.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make api-docs`, and with PostgreSQL 15 (`POSTGRES_IMAGE=postgres:15-alpine`): `./internal/store/...`, `./internal/service`, `./internal/controlmanager`, `./internal/bootstrap`, `./internal/transport/...` (passed). **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`.

## 2026-12-09 — Standing approval of enforce assignments (Phase 69.2)

- **Added:** ADR-078 §3 standing approval. An `enforce` assignment is now saved where `config.apply` needs approval under the run approval policy (counted at `maxTargets`) or a matched Host is in a protected environment, but acts as `detect` until an owner other than its last editor approves it: `POST /api/v1/managed/config-assignments/{id}/approval` (body `expectedResourceVersion`; owner login session only; 403 for the last editor, 409 for a stale version, 400 in detect mode, where no approval is needed, or for a revision with secret references) and `machinarchy assignments approve NAME`. The approval (`ConfigStandingApproval`, table `config_standing_approvals`, migration `000024`, SQLite and PostgreSQL, audited as `config_assignment.enforcement_approved`) is bound to the assignment `resourceVersion`, the revision's document SHA-256 and `maxTargets`; any edit ends it, as does an approver who left or lost `runs:approve`. While it holds, the apply Operations are not held again (`prepareApply` takes `standing`); every re-apply is still audited. In protected environments it also names the exact Hosts matched at approval time; a Host that newly matches there is observed only (no attempts counted) until an owner approves again, and the assignment's stored `confirmEnvironment` must cover the environment. `GET` of one assignment (API and `assignments show`) now has a computed `enforcement` state: `active`, `awaiting_approval`, `approval_outdated`, `held`.
- **Changed:** `ErrEnforceNeedsApproval` and the save-time refusal of `enforce` under an approval policy are removed (the 69.1 behavior of refusing at save). Enforcement of a revision with secret references is still held (ADR-079 acceptance is separate; not built).
- **Limitations:** approval is per assignment, not per Host in unprotected environments (a Host matching later is within `maxTargets`, as ADR-078 accepts); an approval stays stored while the policy lets the apply run unapproved, and counts again if the policy later holds it again at the same version, revision and `maxTargets`; no API or CLI view of attempts yet; secret-bearing enforcement, flapping suspension and maintenance windows are later phases.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make api-docs`, and with PostgreSQL 15 (`POSTGRES_IMAGE=postgres:15-alpine`; the default 16 image fails the existing `pg_dump` restore test): `./internal/store/...`, `./internal/service`, `./internal/controlmanager`, `./internal/bootstrap`, `./internal/transport/...` (passed). **Not run:** `make smoke`, `make test-ha`, a live controller with a real approval policy and protected environment.

## 2026-12-09 — Enforce mode: bounded re-apply on drift (Phase 69.1)

- **Added:** assignments accept `mode: enforce` (`assignments create|update --mode enforce`). The drift checker now also checks `enforce` assignments; when a check's plan is complete the Control Manager (`EnforceConfigCheck`) applies the drifted items through the existing apply path (fingerprints, allow lists, host scope, `maxTargets`, audit), as the assignment's last editor rebuilt from storage (`storedPrincipal`, shared with schedules). `ApplyConfigPlan` was split so `prepareApply` builds the Operations without storing them. Bounds: at most 3 applies per item and Host per assignment version, backoff of one then two check intervals, attempts forgotten after 8 calm intervals, only a check no older than one interval is enforced, each check once, 20 per step. Migration `000023_config_enforcement` (SQLite and PostgreSQL): `config_enforcements` (one row per handled check, with outcome and reason) and `config_enforcement_attempts`. Audit source `drift-enforce`; metric `machinarchy_drift_enforcements_total{outcome}`. Swagger regenerated; docs in `docs/operator/observability.md`, `docs/operator/threat-model.md`, `docs/user/commands.md`.
- **Fails closed (owner 2026-12-09: split standing approval into 69.2):** `enforce` is refused at save time where `config.apply` needs approval under the current policy; a later policy change, a revision with secret references, or a Host in a protected environment records the check as `held` and the assignment acts as `detect`. Nothing here implements the standing approval of ADR-078 §3.
- **Limitations:** no API or CLI view of attempts or why an item stopped (log line `drift enforcement handled` and the tables only); a check counts attempts before the apply is stored, so an apply refused because the previous one still runs uses an attempt; flapping detection, suspension and maintenance windows are F3; not tried on a live controller or real hosts.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make test-postgres` and `./internal/service ./internal/controlmanager ./internal/bootstrap ./internal/transport/...` on PostgreSQL 15 (passed), `make api-docs`. **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`, enforcement on a live controller.

## 2026-12-09 — Drift classification, API and CLI (Phase 68.3)

- **Added:** the latest periodic drift check is classified as `compliant`, `drift`, `error` (could not observe; transient), `acknowledged` (assignment edited after the check), `checking` or `unknown`, per assignment and per host. API: `GET /api/v1/managed/config-assignments/{id}/drift` (class, per-host class, drifted item IDs, error classes, recent history) and `GET /api/v1/managed/hosts/{id}/drift` (needs `inventory:read` and `operations:read`; no changes or messages). CLI: `assignments drift NAME` and `hosts drift NAME` (exit 0 whatever the state; `-o json|yaml`). Service: `GetConfigAssignmentDrift`, `GetHostDrift`; `ErrNoDriftChecks` now maps to 400. Swagger regenerated; docs in `docs/operator/observability.md` and `docs/user/commands.md`.
- **Interpretation:** "acknowledged change" is implemented as a check made against an older assignment version than the current one (the owner has since edited the rule); the roadmap did not define it. No new exit code was added for drift.
- **Limitations:** nothing stores the class, it is computed on read from the latest check's plan; a host view reads at most 200 assignments and each assignment's latest plan; `hosts show` and `assignments show` do not print the drift (use the `drift` commands); no alerting, enforce (F2), windows (F3) or event triggers (F5); "drift within the interval" is not tested on a live controller.
- **Checks run** (`GOWORK=off`): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed after adding the two routes to the authorization matrix in `internal/bootstrap/authz_matrix_test.go`), `make test-postgres` and `./internal/service ./internal/bootstrap ./internal/transport/...` on PostgreSQL with `POSTGRES_IMAGE=postgres:15-alpine` (passed), `make api-docs`. **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`.

## 2026-12-09 — Periodic drift checks of detect assignments, with history (Phase 68.2)

- **Added:** a `drift-check` controller observes every config assignment in `detect` mode once per `MACHINARCHY_DRIFT_CHECK_INTERVAL` (default `15m` after owner decision D6 of 2026-12-09 — about 500 hosts; minimum `1m`; `0` turns it off). A check is an ordinary `config.observe` plan with no creator and audit source `drift-check`; it changes no host. `ManagedResourceService.CheckConfigAssignment` makes and records it (the plan builder was split out of `PlanConfigAssignment` as `planAssignment`, behaviour unchanged). Migration `000022_config_reconciliations` (SQLite and PostgreSQL) stores the reconciliation history; `ConfigReconciliationRepository` finds due assignments and lists the history. At most 20 checks per step per workspace; an assignment with a running plan is skipped; a rule that cannot be planned is recorded as `refused` and retried only after the interval. Metrics `machinarchy_drift_checks_total` and `machinarchy_drift_check_failures_total`. Docs: `docs/operator/observability.md`, `docs/developer/architecture.md`.
- **Limitations:** nothing shows the history or classifies drift yet (68.3); the history row is written after the plan, not in the same transaction; checks follow the interval only, not assignment or revision changes (F5); no enforcement (F2). Checks start by default on upgrade for installations that have `detect` assignments.
- **Checks run** (all with `GOWORK=off`, because the parent `go.work` shadows the pinned agent module): `make fmt`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (all passed), `make test-postgres` with `POSTGRES_IMAGE=postgres:15-alpine` plus `./internal/service ./internal/controlmanager ./internal/bootconfig ./internal/bootstrap` on PostgreSQL (all passed; with the default image 16 only `TestRestoreExercise` fails, on the local `pg_dump` 15 mismatch). **Not run:** `make smoke`, `make test-ha`, e2e on real hosts, `make security`, a long-running check that drift is found within the interval on a live controller.

## 2026-12-09 — `pre-push` hook refuses unsigned commits

- **Added:** `.githooks/pre-push` blocks pushing commits that no remote has and that carry no signature; `scripts/dev/setup-local.sh` requires it with the other hooks; `CONTRIBUTING.md` says so. (Branch written 2026-12-05, merged 2026-12-09.)
- **Limits:** it checks that a signature exists, not that GitHub shows it as Verified, and runs only where `core.hooksPath` is `.githooks`.
- **Checks run:** manual push test in a scratch repository (unsigned refused, signed accepted, branch deletion accepted); `shellcheck .githooks/pre-push`. No Go tests (no Go change).

## 2026-12-09 — CLI schema goldens for `hosts packages`, `hosts import`, `config show` (Phase 57.1)

- **Added:** `-o json|yaml` schema goldens (names and types, N-01/N-02) for `hosts packages`, `hosts import` and `config show` in `internal/cli/commands/testdata/schema/`, run by `TestOutputSchemas`. `config show` is shape-only because it prints file paths.
- **Limitations:** other `-o` commands still lack goldens (`hosts agent`, `audit prune`, `run` approve/cancel/exec results, `switch` server list, schedule and host-group writes); not planned further. The parent `go.work` shadows the pinned agent module, so checks ran with `GOWORK=off`.
- **Checks run:** `go test ./internal/cli/...` and `golangci-lint run ./internal/cli/...` (both with `GOWORK=off`), `go vet`, `make fmt`. **Not run:** full suite, PostgreSQL, e2e.

## 2026-12-09 — `ci-gate` job as the only required check

- **Changed:** `ci.yml` has a `ci-gate` job that needs `changes`, `docs`, `verify`, `security` and `images` and fails when one failed or was cancelled (skipped passes); `WORKFLOWS.md` says to require only it.
- **Why:** the rulesets `protect-main` and `protect-release-branches` require push-only jobs (`ha`, release, publish, scan, sign) that never report on a pull request, so pull requests wait forever. Same fix as in machinarchy-agent.
- **Not done:** the live rulesets still list the old checks. After this merges and `ci-gate` has reported once, the owner replaces the required checks with `ci-gate` alone (a security setting, not changed here).
- **Checks run:** YAML parse of `ci.yml`. **Not run:** actionlint, and no run on GitHub yet.

## 2026-12-09 — Item dependencies: `requires`, ordering and skipped results (Phase 56.4)

- **Added:** a configuration item may hold `requires`. The protocol's document check (ADR-084 §2) refuses unknown ids, self-references, duplicates, over-limit lists and cycles on write; tests cover each refusal and that the canonical form keeps the edge. Plan and apply inputs carry `requires` only between the items they include (a conflicting item at plan time, a compliant one at apply time). The plan lists each item's `requires`; the apply shows `skipped` items with class `dependency_failed` and `blockedBy`; the CLI prints "(after …)" in plans and "(blocked by …)" plus a `skipped` count in applies. API: `requires` on plan items and `blockedBy` on apply items; swagger regenerated.
- **Changed:** pins agent protocol v0.1.12 and executor v0.12.0 (checksums are the release's `checksums.txt` digests). The controller accepts `skipped` only from `config.apply`, only with class `dependency_failed` and one to 16 `blockedBy` ids it sent as that item's `requires`; anything else is an invalid result. A target with a skipped item and no failed one ends `items_skipped`; with a failure it stays `items_failed`.
- **Limitations:** edges exist inside one revision only; a dependency compliant at plan time is not observed again at apply. The stage E exit checks and a real-host run of ordering are owner steps (56.5). The end-to-end test was not extended for `requires`.
- **Checks run:** with `GOWORK=off` (the parent `go.work` points at an agent checkout still at v0.11.0): `go test` for `internal/domain/...`, `internal/service`, `internal/cli/...`, `internal/transport/...` (before the new tests, then the new ones focused), `make api-docs`, `make fmt`.

## 2026-12-09 — Accept ADR-084 and amend ADR-076, ADR-077 and the provider contract (Phase 56.2)

- **Changed:** ADR-084 is Accepted (owner, with the proposed answers to its two open points: `blockedBy` lists direct dependencies; compliant dependencies are not observed again at apply). ADR-077 §1 now allows `requires`; ADR-076 §5 says a dependency is not a conflict; the provider contract gets the ordering rule, the `skipped` status, the `dependency_failed` class and a test line.
- **Planned, not implemented:** the agent protocol field and executor (56.3), and the controller side (56.4).
- **Checks run:** none applicable (docs only).

## 2026-12-09 — Propose ADR-084 for item dependencies (Phase 56.1)

- **Added:** `docs/adr/ADR-084-item-dependencies.md`, status Proposed: `requires` between items of one revision, topological order with document-order ties, cycles refused on write, a `skipped` result with `blockedBy` and class `dependency_failed`, `items_skipped` in reports. Indexed in `docs/adr/README.md`.
- **Planned, not implemented:** all of it; it amends ADR-077 and the provider contract only when the owner accepts it (step 56.2). Two open points are listed for the owner.
- **Checks run:** none applicable (docs only). **Not run:** a link check (the repository has none).

## 2026-12-09 — `user` and `group` items (Phase 55.2)

- **Added:** configurations accept `user` and `group` items for local accounts (the rules are the agent's ADR-0013); two users or two groups with one name conflict, and a user and a group may share a name. Parser tests cover the refusals. The root-executor end-to-end test creates a group and a user over SSH and agent, requires identical results, an unchanged second apply and a refusal outside the scope.
- **Changed:** pins agent protocol v0.1.11 and executor v0.11.0; the checksums are the release asset digests GitHub reports. The default 60 s limit still applies to account items.
- **Security:** account changes run as root, limited by `config.observe|apply user|group NAME` allow-list lines, one exact name each, plus `config.apply group G` for each group a user would join, leave or have as primary; the executor refuses protected accounts and groups whatever the scope says. Membership of a privileged group such as `sudo` gives root once the account can log in.
- **Limitations:** a Host needs a root executor service of 0.11.0 or later. Passwords, SSH keys, sudo rules and home directories are not managed. Items are not ordered, so a user whose group is new takes a second apply. A started `useradd`/`usermod`/`userdel` outlasts a cancel or deadline. End-to-end covers creating a group and a user on Debian 12; modification, removal and protected accounts are left to the agent repository's harness.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln smoke` pass; `make test-race` passes (SQLite only; no PostgreSQL or RabbitMQ run); a 20 s fuzz run of the `FuzzParseConfiguration*` target passes. the root-executor end-to-end test passes locally on SQLite (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, v0.11.0 binary, Debian 12 containers; not run by CI) after the test items were given fixed `uid` and `gid`: without them the two hosts picked different IDs and the account items' fingerprints differed between SSH and agent. **Not run:** the PostgreSQL race run, HA, image builds.

## 2026-12-09 — Block releases on a cancelled check

- **Changed:** the release job does not run when a job it needs ends as `cancelled`.
- **Why:** `!failure()` alone lets a single cancelled check through.
- **Files:** `.github/workflows/ci.yml`, `ChangeLogAI.md`.
- **Checks run:** YAML parse of `ci.yml`. **Not run:** actionlint, and no cancelled or release run on GitHub.

## 2026-12-09 — Skip CI checks on release merges

- **Changed:** Release Please pull requests now run `verify`, `security` and `images`; the push that merges one skips them and goes straight to the release and images. The image build, scan and sign jobs state their own status conditions so the skipped checks do not skip them.
- **Why:** do not repeat checks after the release pull request is approved; same flow as `machinarchy-agent`.
- **Files:** `.github/workflows/{ci,release,template-docker}.yml`, `.github/WORKFLOWS.md`, `ChangeLogAI.md`.
- **Checks run:** YAML parse of the workflows. **Not run:** actionlint, Go tests, and no run on GitHub.
- **Limitations:** safe only with required, up-to-date status checks; the `main` ruleset listed none on 2026-12-09.

## 2026-12-09 — `service` items (Phase 54.2)

- **Added:** configurations accept `service` items for systemd units: running or stopped, enabled or disabled (the rules are the agent's ADR-0012); two items with one unit name conflict. Parser and time-limit tests cover them. The root-executor end-to-end test starts and enables a unit over SSH and agent and requires identical results.
- **Changed:** pins agent protocol v0.1.10 and executor v0.10.0; the checksums are the release asset digests GitHub reports. A `config.apply` with a `service` item has a 300 s time limit instead of 60 s (900 s with a `package` item).
- **Security:** root control of units, limited by `config.observe|apply service NAME` allow-list lines, one exact name each; the executor never stops or disables its protected units.
- **Limitations:** a Host needs a root executor service of 0.10.0 or later. A plan keeps the 60 s limit. A started systemd job outlasts a cancel or deadline. Many slow units in one apply can exceed 300 s. End-to-end covers starting and enabling on Debian 12; stopping, disabling and protected units are left to the agent repository's tests.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln` pass; `make smoke` failed once at "tag host" with a host-changed conflict and passed on three reruns; `make test-race` with PostgreSQL 16 and RabbitMQ and the agent source at v0.10.0 passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15), which passes against PostgreSQL 15; the root-executor end-to-end test passes locally on SQLite (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, not run by CI); a one-off test against the v0.9.0 agent source confirms that its providers fail a `service` item with `unsupported_item`; a 30 s fuzz of the configuration parser passes. Not run: the root-executor test on PostgreSQL, HA, image builds.

## 2026-12-08 — `package` items (Phase 53.2)

- **Added:** configurations accept `package` items for apt and dnf (the rules are the agent's ADR-0011); two items with one package name conflict. Parser tests cover the refusals. The root-executor end-to-end test installs a package from a local repository over SSH and agent and requires identical results.
- **Changed:** pins agent protocol v0.1.9 and executor v0.9.0; the checksums are the release asset digests GitHub reports. A `config.apply` with a `package` item has a 900 s time limit instead of 60 s.
- **Security:** installing runs package scripts as root, limited by `config.observe|apply package NAME` allow-list lines, one exact name each.
- **Limitations:** a Host needs a root executor service of 0.9.0 or later. A plan keeps the 60 s limit, which a slow dnf metadata refresh could exceed. A started package change outlasts a cancel or deadline. End-to-end covers apt on Debian 12 and installing only; dnf and removal are tested by the agent repository's harness.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln smoke` pass; `make test-race` with PostgreSQL 16 and RabbitMQ and the agent source at v0.9.0 passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15), which passes against PostgreSQL 15; the root-executor end-to-end test passes locally on SQLite (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, not run by CI); a one-off test against the v0.8.0 agent source confirms that its providers fail a `package` item with `unsupported_item`; a 30 s fuzz of the configuration parser passes. Not run: the root-executor test on PostgreSQL, HA, image builds.

## 2026-12-08 — `directory` items (Phase 52.3)

- **Added:** configurations accept `directory` items, which share the path namespace of `file` items (ADR-076 §5; the rules are the agent's ADR-0010). Parser tests cover the refusals and path conflicts; the root-executor end-to-end test applies a directory over SSH and agent.
- **Changed:** pins agent protocol v0.1.8 and executor v0.8.0; the checksums are the release asset digests GitHub reports.
- **Limitations:** a Host needs a root executor service of 0.8.0 or later and `directory` allow-list lines; items are not ordered, so a `file` inside a new directory takes a second apply. The distribution harness runs in the agent repository, not here.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln smoke` pass; `make test-race` with PostgreSQL 16 and RabbitMQ passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15), which passes against PostgreSQL 15; the root-executor end-to-end test passes locally (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`, not run by CI), building the agent from a local checkout one dependency commit behind its `main`; a 30 s fuzz of the configuration parser passes.

## 2026-12-08 — First supported distributions (Phase 52.1)

- **Decided (owner):** stage E item types target Debian 12 and 13, Ubuntu 24.04 and 26.04 LTS, and Rocky Linux 9, on amd64 and arm64; recorded in ADR-067, which no longer lists this as an open question.
- **Limitations:** documentation only. The test harness is not built and no item type has been verified on these distributions; vendor support dates were not checked.
- **Checks run:** `go test ./docs/`.

## 2026-12-08 — Apply results, API and CLI (Phase 51.2)

- **Added:** `POST /api/v1/managed/config-plans/{id}/apply` applies the plan named by its hash, `GET` on the same path returns the latest apply per Host and item, and `machinarchy assignments apply PLAN-ID` (`--status`, `--wait-timeout`, `--dry-run`, `-o json|yaml`) does both. Applying the same plan again reports `unchanged`.
- **Changed:** a `config.observe` or `config.apply` target with a `failed`, `not_run` or `unknown` item is now `Failed` with `items_failed` and keeps its results (item provider contract §6); before it was `Succeeded`. Plans show the same per-item results as before. An answer that does not match the items sent is `invalid_result` and its output is not stored.
- **Security:** applying needs `runs:execute` and protected-environment confirmation; changes and messages are hidden from callers without it. Host answers are checked against the signed input on both transports.
- **Limitations:** a held apply is still approved one Operation at a time; an apply is cancelled through its Operations, and a task cancelled after it was sent has no item results; a queued apply is not cancelled when its assignment changes; only the latest apply of a plan is readable; there is no list of plans or applies.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln api-docs` pass; `make test-race` with PostgreSQL 16 and RabbitMQ passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store/...` and `internal/service` pass with `-race` on PostgreSQL 15; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1` on SQLite and on PostgreSQL 16, applying a plan over SSH and agent twice (`changed`, then `unchanged`) and finding the Hosts compliant afterwards; `make test-ha` passes on database, NATS and RabbitMQ delivery (it runs no configuration task). After a last CLI exit-code fix, `make fmt fmt-check vet lint` and `go test -race ./internal/cli/... ./docs/` pass. The CLI was tested against a fake server, not a real one. The SSH system-facts e2e test skipped (needs Linux); images, fuzz and smoke targets were not run.

## 2026-12-08 — Apply a plan with per-item fingerprints (Phase 51.1)

- **Added:** the service can create `config.apply` Operations from a complete plan the caller names by its hash (ADR-078 §2). Each Host gets only the items found drifted on it, with the planned fingerprints and the plan's key, so a Host that changed since refuses the item with `stale_plan` and writes nothing. Hosts with identical changes share an Operation. Migration 000021 (`config_apply_operations`); audit action `config_assignment.applied`.
- **Security:** needs `inventory:read`, `operations:read` and `runs:execute`; protected environments are confirmed by the caller. The whole apply is refused if the plan is not complete, the assignment, a Host, its Access Profile, the rule's match or a conflict changed since, or an apply of the assignment is unfinished. The approval policy counts every Host of the apply, so splitting avoids no approval; approval is refused once the assignment changed. Secret values are resolved for apply Operations under the same owner acceptance as for plans.
- **Limitations:** no API or CLI submits an apply yet (Phase 51.2). An apply held for approval is approved one Operation at a time, and Hosts in different states each have their own. A queued apply is not cancelled when its assignment changes afterwards. A target with a failed item (including `stale_plan`) is still reported `Succeeded`; the item results say what failed (Phase 51.2).
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet build lint vuln api-docs` and `go test ./docs/` pass; `make test-race` with PostgreSQL 16 and RabbitMQ passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store/...` and `internal/service` pass with `-race` on PostgreSQL 15; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, including a `stale_plan` apply over SSH and agent that writes nothing. The SSH system-facts e2e test skipped; images, HA, fuzz and smoke targets were not run.

## 2026-12-08 — Plan secret references on agent Hosts (Phase 50.7)

- **Added:** an assignment with secret references is now planned on agent Hosts too, with the same results as on SSH Hosts. The gateway serves `Secrets`; the signed command binds each value when it is sent, and command rows and broker messages keep references only. Metric `machinarchy_agent_gateway_secret_requests_total{outcome}`.
- **Security:** values are given only for that agent's signed, fresh request over its live lease and client certificate (required here even with `CLIENT_CERT=optional`), for its unexpired command with a running target and current binding, while the owner's acceptance holds. Agent results are masked as SSH results are, by the stored task and not the agent's claim; no free text is kept when a value cannot be read again, and output that is not a task result is dropped (`invalid_result`). Agents older than 0.7.0 are not sent such tasks.
- **Changed:** secret binding moved to `internal/dispatch/core`, shared by SSH and agent dispatch; the store reads a request command by ID (no schema change). Corrected the outdated statement that released agents send no client certificate.
- **Limitations:** apply is not implemented; an agent target audits `secret.resolved` at each send, request and result; a command that expired before the agent started it gets no value; a refusal found only at send time leaves the command to expire (`agent_command_undelivered`); values are not encrypted to the agent key beyond TLS.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint build vuln api-docs` pass; `make test-race` with PostgreSQL 16 and RabbitMQ and `make test-postgres` pass except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store` passes with `-race` on PostgreSQL 15; the new gateway tests pass with database (SQLite, PostgreSQL), NATS and RabbitMQ delivery; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, planning a secret-backed file over SSH and agent over TLS, and that test also passes with `MACHINARCHY_E2E_BROKER_ENGINE=nats`. The SSH system-facts e2e test skipped (needs Linux); images, HA, fuzz and smoke targets were not run.

## 2026-12-08 — Plan secret references on SSH Hosts (Phase 50.3)

- **Added:** an assignment whose revision has secret references can be planned on SSH Hosts (ADR-079 §2–§4). Values are resolved per Host at dispatch, bound to the signed task with a fresh salt and sent on the session's standard input; they and the salts are not stored.
- **Security:** only accepted Hosts with an unchanged binding are planned; others are `failed` with `acceptance_required`. A new authorizer re-checks assignment, plan, Operation, Host and acceptance for every resolution (`secret_access_denied`). Each value sent is audited first as `secret.resolved`; nothing is sent if that fails. Results of such tasks are masked, and secret-backed items keep no message or content values.
- **Limitations:** a plan reaching an accepted agent Host is refused (Phase 50.7); apply is not implemented; the root executor service must be 0.7.0 or later; a Host that holds a value can still return it in an encoding the masker does not know; finding the plan of an Operation has no index of its own.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint vuln build` pass; `make test-race` with PostgreSQL 16 passes except `TestRestoreExercise/postgres` (local `pg_dump` is 15); `internal/store/...` and `internal/service` pass with `-race` on PostgreSQL 15; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, including a secret-backed plan over SSH. The RabbitMQ and SSH system-facts e2e tests skipped; images, HA, fuzz and smoke targets were not run.

## 2026-12-08 — Pin the agent release that delivers secret values (Phase 50.6)

- **Changed:** protocol module v0.1.6 → v0.1.7 and the pinned executor v0.6.0 → v0.7.0; the checksums are the release asset digests GitHub reports for v0.7.0. The contract test now verifies the `secrets_request` and `secrets_response` fixtures.
- **Limitations:** the controller resolves and sends no secret value yet and does not serve the gateway `Secrets` method; configurations with secret references are still refused.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint build vuln test-race` pass; the e2e suite passes with `MACHINARCHY_E2E_ROOT_EXECUTOR=1`, building the agent from the sibling checkout. The RabbitMQ and SSH system-facts e2e tests skipped. The published v0.7.0 binaries were not downloaded or run; images, PostgreSQL, HA, fuzz and smoke targets were not run.

## 2026-12-08 — CLI for config plans (Phase 50.5)

- **Added:** `machinarchy assignments plan NAME` requests a plan, waits and shows per-Host, per-item results, changes and conflicts; `--id PLAN-ID` reads one again; `--wait-timeout`, `-o json|yaml`, `-q`. Server and Host strings are sanitized in the text output.
- **Exit codes:** 0 observed (drift included), 7 conflicts, 8 some Hosts failed, 9 all failed, 10 waits for approval, 5 wait timeout, 1 expired. Unknown states and statuses never count as success.
- **Limitations:** apply is not implemented; revisions with secret references still cannot be planned; there is no list of plans.
- **Checks run:** with `GOWORK=off`: `make fmt fmt-check tidy-check vet lint build test` pass; `go test -race` on `internal/cli/...`, `docs/` and `internal/` passes. The command was tested against a fake server, with a contract test of the plan types; it was not run against a real server, and the e2e, PostgreSQL, HA and smoke targets were not run.

## 2026-12-08 — Plan a config assignment (Phase 50.1)

- **Added:** `POST /api/v1/managed/config-assignments/{id}/plans` observes the matched Hosts with `config.observe`, and `GET /api/v1/managed/config-plans/{id}` returns per-Host, per-item results with a hash over them (ADR-076 §5, ADR-078 §3). Items another assignment also manages on a Host are reported as `conflict` and not sent. Reading changes, messages and the hash needs `runs:execute`.
- **Database:** migration 000020 (`config_plans`, `config_plan_operations`) for SQLite and PostgreSQL. New audit action `config_assignment.planned`.
- **Security:** the plan's fingerprint key is removed from every Operation response; Host results that do not answer exactly what was asked are `invalid_result`.
- **Limitations:** no CLI command; apply is not implemented; revisions with secret references are refused until Phase 50.3; plans are kept until their assignment is deleted; no plan runs on an interval.
- **Checks run:** with `GOWORK=off`: `make fmt-check tidy-check vet lint vuln` pass; `go test -race ./...` with PostgreSQL 16 passes after adding the two routes to the authorization matrix (that package rerun), except `TestRestoreExercise/postgres`, which cannot run here because the local `pg_dump` is 15; `make test-postgres` (store packages, restore exercise included) passes on PostgreSQL 15; the e2e suite passes, including the plan over SSH and agent hosts in systemd containers (`MACHINARCHY_E2E_ROOT_EXECUTOR=1`). The RabbitMQ and SSH system-facts e2e tests skipped; `make test-ha`, fuzz, images and smoke were not run. `gosec` on `internal/service` and `internal/store` reports nothing.

## 2026-12-08 — Clearer package names (Phase 64.2)

- **Changed:** pure renames under `internal/`: `config` → `bootconfig`, `cli/config` → `cli/profile`, `store/sqlx` → `store/sqldialect`, `transport/grpcserver` → `transport/grpc`. Imports, code map, architecture test, `make fuzz` targets and current docs updated. No behaviour change.
- **Unchanged:** history documents and ADR texts keep the old paths.
- **Checks run:** `make build test` and `make lint` (0 issues) pass; `go vet` with `-tags systemd` for Linux reports nothing in the renamed packages. `make fuzz` and the real-agent compatibility test were not run.

## 2026-12-08 — Settings page: two settings with no effect

- **Fixed:** `docs/operator/settings.md` now says `operations.workers` and `operations.timeoutSeconds` have no effect, and that `controlManager.workers` sets how many Operations a process runs at once.
- **Known limitation:** both settings are still accepted and reported as restart-required. Removing or wiring them in is not planned.
- **Checks run:** `go test ./docs/` passes. The finding comes from reading the code, not from a running instance.

## 2026-12-08 — One name for the dispatcher (Phase 64.1)

- **Changed:** "Operation worker" is now "dispatcher" in identifiers (`bootstrap.NewDispatcher`, `secrets.WorkloadDispatcher`), comments, error messages and current docs. No behaviour change.
- **Release note:** the start log message `operation worker started` is now `dispatcher started`; update log searches and alerts.
- **Kept:** the secret workload value `operation-worker` and the `machinarchy_operationworker_*` metric names. ADRs, `docs/history/`, older entries here and the R4 row of `product-vision.md` keep the old name as records.
- **Checks run:** with `GOWORK=off`: `make fmt`, `go build ./...`, `go vet ./...`, `go vet -tags systemd ./test/systemd/` (also `GOOS=linux`), `make test`, `make lint`, `go test ./docs/`, and `go test -race` on dispatch, bootstrap, secrets, hostaccess and controlmanager pass. `make test-ha` (which searches the renamed log message) and the systemd test were not run.

## 2026-12-08 — Documentation link check (Phase 66.5)

- **Added:** `docs/links_test.go` fails on a broken relative link or anchor in tracked Markdown (not `docs/history/`), and on a page under `docs/` that cannot be reached by links from `docs/README.md`. `go test ./...` runs it; a new CI job, `docs`, runs it on documentation-only pull requests, which skip `verify`.
- **Fixed:** the CLI specification summary now links its other pages; one link to a moved page in an older entry below was retargeted.
- **Limitations:** external URLs are not fetched; anchors in non-Markdown files (such as `#L10`) are not checked; the Markdown parsing is a small approximation of GitHub's, not a full parser. The `docs` job is not a required check unless added to branch protection.
- **Checks run:** with `GOWORK=off`: `make fmt`, `go build ./...`, `make test`, `go test -race ./...`, `make lint`, `govulncheck ./...` and `go test ./docs/` with an empty module cache and no proxy pass; `ci.yml` parses as YAML. The new CI job has not run. PostgreSQL, broker and e2e suites were not required to run (they skip without their services); HA, fuzz and images were not run.

## 2026-12-08 — Documentation matched to the code (Phase 66.4)

- **Fixed:** the ADR index no longer says PostgreSQL `LISTEN/NOTIFY` is missing (ADR-007; it wakes agent command delivery) or that nothing of ADR-075–079 is implemented. `pkg/readme.md` no longer claims the packages are independent of `internal`.
- **Changed:** the ADR index defines one set of status words, and superseded ADRs link their replacements. `product-vision.md` §2 drops its dated status table in favour of `status.md`; the "last synced" date is gone from `status.md`.
- **Added:** a note in `docs/embed.go` on why it lives in `docs/`; `pkg/` and `internal/transport/http/v1/` readmes list their folders.
- **Limitations:** status lines inside ADR files were not rewritten, and other index rows were not re-audited against the code.
- **Checks run:** `make fmt`, `go build ./...`, `go test` for `./internal/`, `./internal/transport/...` and `./pkg/...` passed; relative link paths in tracked Markdown (not `docs/history/`) resolve, apart from three regex patterns in code spans that the script misreads. Anchors, the full suite, race and security checks not run.

## 2026-12-08 — Operator guide split into pages (Phase 66.3)

- **Changed:** `docs/operator/operations.md` is now `deploy.md`, `settings.md`, `agents.md`, `execution.md`, `observability.md` and `maintenance.md`, indexed by `docs/operator/README.md`. Sections moved whole; agent headings are one level higher; cross-page references became links. References elsewhere (docs, `.env.example`, Compose files, Go comments) were updated.
- **Changed:** the CI documentation-only list names the new pages; `runbook.md` still runs the full jobs because a test reads it.
- **Fixed:** the custom fact key pattern, which 66.2 had rewritten as if it were a link.
- **Limitations:** links from outside the repository to `operations.md` break; older change log entries keep the old name. Content was not otherwise reviewed. No automated link check yet (66.5).
- **Checks run:** a script confirmed every old section lands in one page (largest 314 lines) and checked relative links and anchors in 149 Markdown files (`docs/history/` excluded); the one miss is in an older change log entry. `make fmt`, `go build ./...` and `go test ./...` with `GOWORK=off` pass. The changed CI workflow was parsed as YAML but not run.

## 2026-12-08 — Documentation grouped by reader (Phase 66.2)

- **Changed:** pages moved into `docs/user/`, `docs/operator/`, `docs/developer/`, `docs/reference/cli-spec/` and `docs/product/`; `docs/SECURITY.md` is now `operator/threat-model.md`, `docs/ROADMAP.md` is `product/status.md`, and the use cases are `user/api-walkthrough.md`. `docs/adr/`, `docs/api/` and `docs/history/` keep their paths. Links, code comments, test paths and the CI documentation-only list follow. Entries below name the old paths.
- **Changed:** `cli/example-cli.md` is now the "Examples" section of the CLI guide. `examples/example.md` is merged into getting started; its parts about removed CLI commands, per-account workspaces and a required NATS broker were outdated and dropped.
- **Changed:** because tests now read `docs/user/*.md`, a change to the API walkthrough runs the full CI jobs; changes to the glossary or walkthroughs alone now skip them.
- **Fixed:** a broken anchor in the CI page; the threat model links the disclosure policy.
- **Limitations:** links from outside the repository to old paths break. `operations.md` is not split yet (66.3); page contents were not otherwise reviewed. No automated link check yet (66.5).
- **Checks run:** a script over 141 Markdown files (417 links, `docs/history/` excluded) found only 3 matches that are regular expressions in text, not links; `make fmt`, `go build ./...` and `go test ./...` with `GOWORK=off` pass; the merged CLI examples were also run through the docs parser test, where only `--help` is reported. `ci.yml` parses as YAML; CI itself, PostgreSQL, broker and e2e suites were not run.

## 2026-12-08 — Documentation index (Phase 66.1)

- **Added:** `docs/README.md` lists the documentation under user, operator, developer and product headings, with a reading order for newcomers; `README.md` has a "Start here" section that links to it.
- **Limitations:** no page was moved, split or rewritten (planned: 66.2–66.4). No automated link check yet (planned: 66.5).
- **Checks run:** a script confirmed that relative links and anchors in `docs/README.md` and `README.md` resolve. No code changed; Go tests not run.

## 2026-12-08 — Stable `make api-docs` output

- **Fixed:** `TargetLost` is now declared in the `TargetState` const block (`operation.go`), not in `detached.go`. Swag collects enum values file by file in an unfixed order, so a type split across files could reorder between runs. `docs/api/swagger.{json,yaml}` now list `Lost` last. No behavior change.
- **Limitations:** another enum type split across files would be unstable the same way; no check prevents it.
- **Checks run:** with `GOWORK=off` (swag v1.16.4): `make api-docs` once, then 20 more runs with byte-identical output; `go build ./...`, `go vet ./internal/domain/...`, `go test ./internal/...`, `gofmt -l internal` — all pass. PostgreSQL, broker and e2e suites were not run.

## 2026-12-08 — History documents moved to `docs/history/` (Phase 63.6)

- **Changed:** `docs/archive/` is now `docs/history/archive/` and `docs/architecture-review-cm.md` is in `docs/history/`, so current docs are not mixed with old records. `docs/history/README.md` says the folder is frozen. Links, one code comment and the CI documentation-only list follow.
- **Changed:** `docs/architecture.md` no longer sends readers to `AUDIT/`, which is not in the repository.
- **Added:** one line in `CONTRIBUTING.md` on `CHANGELOG.md` and `ChangeLogAI.md`.
- **Not done:** `AUDIT/` was planned to move too; it is untracked and excluded locally, and the owner chose to keep it out of the repository. `AUDIT` ids in comments and docs are unchanged.
- **Note for release notes:** external links to the old paths no longer work.
- **Limitations:** links in `docs/history/archive/` that were already broken (`decisions/…`, one absolute local path) are left as they were.
- **Checks run:** a one-off link check of tracked Markdown (no link broken by this change); `rg` finds no old path outside the history folder and this log. As the last step of the phase, with `GOWORK=off`: `make tidy-check fmt-check vet build lint smoke vuln` and `go test -race -count=1 ./...` passed. Not run: `make test-ha`, `make fuzz`, `make images`, and the CI workflow itself.

## 2026-12-08 — Comment rule and five package comments (Phase 63.5)

- **Added:** a "Comments" section in `CONTRIBUTING.md`: plain words first, ADR and AUDIT ids only as "see".
- **Changed:** the package comments of `dispatch`, `controlmanager`, `hostaccess`, `agentgateway` and `service` follow it. The `agentgateway` one was out of date (it described a shared token, JetStream only and no Operation integration), and the `service` one named only API tokens. Comments only; no behaviour change.
- **Limitations:** other comments in the code were not rewritten; the rule's wording is not checked automatically.
- **Checks run:** with `GOWORK=off`: `make fmt lint`, `go build ./...`, `go test ./internal/`, `go vet` of the five packages. `make api-docs` was run repeatedly and left `docs/api` unchanged or only reordered `resource.TargetState` (6 of 8 runs); that is not part of this change and nothing in `docs/api` was committed. The full suite was not run.

## 2026-12-08 — A comment on every `internal/` package (Phase 63.4)

- **Added:** plain-words package comments for `internal`, `auditanchor/job`, `domain/resource`, `store/postgres` and the `runtime-config` and `secrets` HTTP packages; a test in `internal/architecture_test.go` fails for a package without one. `domain/resource` was missing from the plan's list; `fakeexecutor`, which was on it, already had a comment.
- **Note:** the `domain/resource` comment sits in `access_profile.go`. The reason first given here (that a new `doc.go` reordered an enum in the generated API docs) was wrong: `make api-docs` reorders `resource.TargetState` at random between runs (found in 63.5). No behaviour or API docs change.
- **Checks run:** with `GOWORK=off`: `make fmt lint api-docs` (no change to `docs/api`), `go build ./...`, `go vet ./internal/...`, `go test` of `./internal/`, `domain`, `auditanchor`, `store/postgres` and `transport` packages; the new test was seen to fail with a comment removed. The full suite was not run.

## 2026-12-08 — Walkthroughs of a command run and an agent capability run (Phase 63.3)

- **Added:** `docs/flows/`: an index and two step-by-step walkthroughs, each step naming a file and function with what happens and what can fail, and a diagram per flow; linked from `README.md` and `internal/README.md`. `CONTRIBUTING.md` says that changing a named step includes updating its page.
- **Limitations:** written from reading the code, not from tracing a live run; nothing checks the pages automatically. Configuration plan and apply are not covered (not built yet).
- **Checks run:** a one-off script confirmed that relative links resolve and that each function named as a step exists in the linked file. No code change, so no Go tests were run.

## 2026-12-08 — Glossary (Phase 63.2)

- **Added:** `docs/glossary.md`: one plain sentence per term, what each is not to be confused with, and a link to the code; linked from `internal/README.md`.
- **Limitations:** nothing checks that the definitions stay true; the link check is not yet automated (66.5).
- **Checks run:** a one-off script confirmed that relative links and anchors in `docs/glossary.md` and `internal/README.md` resolve; all 21 listed terms have an entry; `go test ./internal/ ./docs/`.

## 2026-12-08 — Code map for `internal/` (Phase 63.1)

- **Added:** `internal/README.md`: one row per top-level folder (what it is, what to go there for) and the tested dependency rules; linked from `README.md` and `CONTRIBUTING.md`. A new test in `internal/architecture_test.go` fails when a folder has no row.
- **Limitations:** the test checks that a row exists, not that its text is still true, and does not report rows for removed folders.
- **Checks run:** with `GOWORK=off`: `make fmt lint`, `go vet ./internal/`, `go test ./internal/ ./internal/agentgateway/ ./internal/cli/`; the new test was seen to fail with a row removed; relative links in the three Markdown files resolve. The full suite was not run.

## 2026-12-08 — Configuration tasks run over SSH and the agent (Phase 49.1, ADR-076, ADR-078, ADR-081)

- **Changed:** pinned executor is agent v0.6.0 and the protocol module `v0.1.6`. The checksums are the release asset digests GitHub reports.
- **Added:** `config.observe` and `config.apply` in the task table: privileged, SSH and agent, input checked as `configv1.TaskInput` (at most 64 KiB encoded). Only the controller may create them; submissions and schedules are refused. The SSH dispatcher sends their input; an agent older than 0.6.0 fails the target with the existing too-old class; their results update the `RootExecutor` condition on both transports.
- **Limitations:** nothing in the controller creates these tasks yet (50.1). `hosts prepare` cannot write the scope lines they need. SSH hosts prepared with an older root executor must be prepared again. An agent whose output limit is set below 64 KiB can fail a result that succeeds over SSH.
- **Checks run:** with `GOWORK=off`: `make fmt-check tidy-check vet build lint vuln smoke test-race`; `make test-postgres` (`POSTGRES_IMAGE=postgres:15-alpine`); `make test-ha` (database, NATS, RabbitMQ); `test/e2e` with `MACHINARCHY_E2E_ROOT_EXECUTOR=1` against agent v0.6.0 source, and the Linux-only SSH/agent facts test in a Linux container — all pass; the RabbitMQ agent e2e test was skipped. An earlier `test-race` run failed once in `TestDetachedPollHostKeyFailureQueuesAHostRecheck`; it then passed 20 times alone and in the full rerun, so it is treated as flaky and left unchanged. `gosec` reports five findings, all in files this change does not touch.

## 2026-12-07 — Provider contract: nothing to change is `unchanged` (Phase 48.1)

- **Changed (owner decision):** `docs/architecture-provider-contract.md` §2: `stale_plan` applies only when something would be written; an empty diff returns `unchanged` whatever the planned fingerprint. Rule 4 as written failed a second apply of the same plan, against rule 5 and vision D5's exit check.
- **Elsewhere:** the agent repository implements this (its ADR-0008, branch `ai/p48-file-provider`, not released). The controller has no provider code.
- **Checks run:** `git diff --check`. No code change, so no tests run.

## 2026-12-07 — CLI for configurations and assignments (Phase 47.5, ADR-076, ADR-078, ADR-079)

- **Added:** `machinarchy configs` (list, show, revisions, create, publish, delete) and `machinarchy assignments` (list, show, create, update, delete), documented in `docs/cli/commands.md`; `secret create --purpose configuration-item`.
- **Behavior:** assignment writes preview the hosts, confirm protected envs and bind the rule to the preview. A write involving a secret reference sends the owner's login session; the server enforces it.
- **Changed:** the run preview omits an empty `Limits` line.
- **Limitations:** nothing observes or changes a host yet. `assignments create` always needs `--max-targets`, also for named hosts. The CLI tests use a fake API; the CLI is not tested against a real server.
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln smoke` pass with `GOWORK=off` (`tidy-check` and `build` ran before a last test-only edit); on PostgreSQL 15, `internal/store/...`, `internal/service` and `internal/bootstrap` pass. `gosec` on `internal/cli` reports four G304 findings in files this step did not change. `test-ha` and `test/e2e` not run.

## 2026-12-07 — Configurations and assignments are managed over the API (Phase 47.4, ADR-076, ADR-078, ADR-079)

- **Added:** `/api/v1/managed/configurations` (with immutable revisions) and `/api/v1/managed/config-assignments`, `detect` mode only, with the access rules listed in `docs/SECURITY.md`; secret purpose `configuration-item`; accepted Hosts and `acceptanceRequired` for secret-bearing assignments.
- **Changed:** the unreleased migration `000019_configurations` also stores the last editor's API token (`updated_by_token`). A development database that already applied the earlier `000019` must be recreated.
- **Limitations:** no observation, plan, apply or secret resolution; accepted Hosts are not enforced anywhere yet. No CLI (47.5), including for creating `configuration-item` secrets. Retiring a secret version does not check revisions that refer to it.
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln smoke` pass with `GOWORK=off`; on PostgreSQL 15, the store and service packages and the route authorization matrix pass, with negative tests per role, token and foreign workspace. `test-ha` and `test/e2e` against real agents not run.

## 2026-12-07 — Configurations and assignments are stored (Phase 47.3, ADR-076)

- **Added:** migration `000019_configurations` for both dialects (`configurations`, `configuration_revisions`, `config_assignments`) and a workspace-scoped repository. Database triggers refuse updates to a revision; a Configuration with an assignment cannot be deleted. Every write is audited with names, numbers and the document digest, never content.
- **Limitations:** nothing exposes this yet (47.4, 47.5); authorization is not checked in the store. Documents, including inline content, are stored unencrypted. The number of Configurations, revisions and assignments is not bounded.
- **Checks run:** new contract tests and the extended upgrade-from-baseline test on SQLite and PostgreSQL 15 (`make test-postgres`); `make fmt-check tidy-check vet build lint test-race vuln` pass with `GOWORK=off`. `test-ha`, `smoke` and `gosec` not run.

## 2026-12-07 — Configuration documents are parsed and canonicalized (Phase 47.2, ADR-076, ADR-077)

- **Added:** domain types for Configurations, revisions and assignments; strict YAML/JSON parsing with the ADR-077 bounds (no anchors, aliases, merge keys, tags, duplicate keys or second document), RFC 8785 canonical form with SHA-256, refusal of two items with one target key, and the list of secret references. Errors name items, fields and codes, never values. The assignment mode is `detect` only.
- **Changed:** the agent protocol module is `v0.1.5` (`config/v1` types); the parser is tested against its fixtures and added to `make fuzz`.
- **Limitations:** nothing stores or exposes these yet (47.3–47.5). Conflicts between assignments belong to planning (Phase 50).
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln` pass with `GOWORK=off`; the new fuzz target ran 90 s without failure. `test-postgres` (no store change), `test-ha`, `smoke` and `gosec` not run.

## 2026-12-07 — Release Please commits through a GitHub App

- **Changed:** `release.yml` runs Release Please with a short-lived GitHub App token (`actions/create-github-app-token`, pinned by SHA) instead of `MY_GITHUB_TOKEN`, so GitHub can sign the release commit. The release-notes edit and asset upload use a second App token limited to contents; `MY_GITHUB_TOKEN` is no longer used.
- **Required before merging:** the App and the `RELEASE_APP_CLIENT_ID` and `RELEASE_APP_PRIVATE_KEY` secrets (`.github/WORKFLOWS.md`).
- **Known limitations:** not verified until a release run on `main` produces a commit that GitHub shows as verified.
- **Checks run:** both workflow files parse as YAML. `actionlint` (not installed), the workflows themselves and Go tests (no Go change) not run.

## 2026-12-07 — Install the root executor service over SSH (Phase 46.3, ADR-075 §4.4)

- **Added:** the owner-only `executor.prepare` task and `machinarchy hosts prepare` install, update or remove the root executor service on SSH hosts with a separate access entry that has `sudo`. It always waits for a second owner, cannot be scheduled or retried, and writes an `executor.prepare` audit event before changing a host.
- **Security change:** the credential authorizer now releases a profile that is not the Host's own, only for an approved `executor.prepare` that names it (ADR-054 amended). The store accepts such a target only while it waits for approval.
- **Differences from the plan:** the CLI flag is `--access`, not `--profile` (CLI wording rules); the root steps are one fixed script under `sudo -n sh -c`.
- **Known limitations:** needs systemd and two owners; the unit files are copies of agent 0.4.0's; the access entry with `sudo` is not restricted to this task; after a signing key rotation the task must be run again.
- **Checks run:** new unit, service, store, authorizer and dispatch negative tests; `make fmt-check vet lint tidy-check test-race vuln`; store, service and dispatch tests on PostgreSQL 15; `test/e2e` including the opt-in systemd containers (real `sudo` install, change and removal, and a login without `sudo`; the agent built from the sibling checkout, not the pinned release; Docker Desktop only). `make gosec` has 5 findings, none in the new files. `test-ha`, `shellcheck`, image builds and a host without systemd (unit test only) not run.

## 2026-12-07 — Replicas starting together seed the runtime configuration once

- **Fixed:** API replicas starting together on an empty database could all create runtime configuration revision 1; the losers exited with a duplicate-key error. They now take the stored revision, and `runtime_config.seeded` is audited once. This made `make test-ha` fail before it reached a scenario.
- **Checks run:** new concurrent-seed test on PostgreSQL 15 (failed before the fix, passes after); `fmt-check`, `vet`, `lint`, `test-race`; `test-postgres` (PostgreSQL 15); `test-ha` (all scenarios on all three engines). Run on `HEAD` plus this change only, with `GOWORK=off`. E2E and security scans not run.

## 2026-12-07 — arm64 images contain arm64 binaries

- **Fixed:** `Dockerfile` gave `TARGETOS` and `TARGETARCH` defaults, which overrode the platform being built, so the `linux/arm64` server and CLI images held an amd64 binary. The defaults are gone.
- **Known limitations:** images already published are not repaired; a new release is needed. No CI check inspects the architecture of a built image. Publishing now compiles once per platform, so it takes longer.
- **Checks run:** local `docker buildx build` of `server` and `cli` for `linux/amd64` and `linux/arm64`, and without `--platform`; `file` shows the matching architecture, and the arm64 server binary starts under emulation. Published images not inspected; multi-platform push not run.

## 2026-12-07 — Faster CI from pull request to release

- **Changed:** `images` runs beside `verify` instead of after it (release still needs `verify`, `security` and `images`). HA scenarios run as one job per delivery engine; `make test-ha` takes `HA_ENGINES` and still runs all three by default.
- **Changed:** Go module and build caches move from `setup-go` to `actions/cache` (pinned by SHA): restored with fallback keys, saved only by pushes. Measured before: any `go.sum` change started cold, and the repository held 13 GB of caches against a 10 GB quota.
- **Removed:** QEMU setup in `template-docker.yml`; no build step runs under emulation. `.github/WORKFLOWS.md` updated.
- **Known limitations:** time savings are estimates from past runs until the workflows run on GitHub. Published `arm64` images contain an amd64 binary (`Dockerfile` sets `ARG TARGETARCH=amd64`); found here, fixed in the entry above.
- **Checks run:** both workflow files parse as YAML; `make test-ha GO=echo` selects the same three commands as before and rejects an unknown engine. `actionlint` (not installed), the workflows themselves, `make test-ha` and Go tests (no Go change) not run.

## 2026-12-07 — Privileged tasks reach the root executor service (Phase 46.2, ADR-075 §4)

- **Added:** the `executor.probe` task, marked privileged in the task table, runs only in a host's root executor service over both transports. SSH sends a privileged signed request; the gateway signs privileged agent commands with the host ID. Agents older than 0.4.0 get nothing (`agent_version_unsupported`). `executor.` is now a reserved task prefix.
- **Added:** typed target failures (`privileged_executor_missing`, `privileged_executor_denied`, `task_not_allowed_on_host`), the `RootExecutor` Host condition, and migration `000018_host_root_executors` for both dialects (upgraded in place from 000017).
- **Changed:** the agent protocol is `v0.1.4` and the pinned executor `v0.4.0`.
- **Docs:** trust model in `docs/SECURITY.md`; install and allow-list guidance in `docs/operations.md`; runbook errors and reasons; ADR-075 notes.
- **Limitations:** `hosts prepare` (46.3), `executor.upgrade` and privileged `exec.run` are not offered. The condition changes only when a privileged task runs.
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln smoke` pass (race run included `test/e2e`); `make test-postgres` passes on PostgreSQL 15 (on 16 the restore exercise fails because the local `pg_dump` is 15). `MACHINARCHY_E2E_ROOT_EXECUTOR=1` systemd container test passes on Docker Desktop (amd64): probe over SSH and agent, and the missing, denied, not-allowed, bad-signature and wrong-target refusals. Replayed and expired requests are covered here only as result mapping, not against the real service. `make gosec` (5 findings) and `make shellcheck` (SC1128) fail as before. **`make test-ha` fails as committed:** two API replicas race to seed the runtime configuration (`runtime_config_revisions_pkey`), also at d18e777 before this change. It passes for all three delivery engines on a scratch copy with a temporary retry of that seeding, which is not committed.

## 2026-12-05 — Schema changes are numbered migrations again (ADR-055)

- **Changed (owner decision):** baseline 000017 is frozen; later schema changes add `000018_*.up.sql` and up for both dialects instead of editing the baseline. Databases at 17 or later upgrade in place; earlier ones are still refused.
- Updated the ADR, `docs/architecture.md`, `docs/operations.md`, `docs/SECURITY.md`, the migrator's refusal message, and the idempotency test, which now expects every shipped migration.
- **Checks run:** `go test ./internal/store/...` (SQLite), `make test-postgres` (PostgreSQL 15), `make fmt-check vet lint`. The full suite, race detector, security checks and HA were not run. Upgrade from 000017 to a later migration is not tested yet, as none exists.

## 2026-12-05 — One audit trail (Phase 45.2, ADR-083)

- **Changed (breaking):** runtime-configuration and Secret Store changes are written to the hash-chained `audit_events` (default workspace) in the transaction of the change, so `audit verify`, export, prune and anchors cover them. `management_audit_events` is removed.
- **Added:** `runtime_config.seeded` event, `restored_from` on rollbacks, `purpose` on `secret.created`; detail keys are `schema_version`, `old_key_id`, `new_key_id`. `management.New` takes the audit appender; `runtimeconfig.Repository.Publish` takes the restored revision. `docs/SECURITY.md`, `docs/architecture.md` and the ADR updated.
- **Release note:** the schema baseline is now 000017; existing databases are refused and must be recreated. Copy out `management_audit_events` first if you need it.
- **Tests:** contract tests for the events, their contents, tamper detection and rollback on a refused event.
- **Checks run:** `make fmt-check tidy-check vet build lint test-race vuln smoke` pass; the race run included store contract tests on PostgreSQL 15 and `test/e2e`. `make gosec` reports 5 findings and `make shellcheck` 1 (SC1128), all in lines this change does not touch. HA scenarios (`make test-ha`) not run.

## 2026-12-05 — ADR-083 accepted: one audit trail (Phase 45.1)

- **Added (docs only, not implemented):** `docs/adr/ADR-083-one-audit-trail.md` proposes writing runtime-configuration and Secret Store events to the chained `audit_events` and removing `management_audit_events`; ADR index updated. Accepted by the owner on 2026-12-05 as revised.
- **Revised after review against the code:** adds a `runtime_config.seeded` event, `restored_from` on rollbacks and `purpose` on `secret.created`; states that anchors need no change, that the upgrade recreates the whole database, and which contract tests prove it.
- **Checks run:** relative links in the changed docs. No Go tests (no code change).

## 2026-12-05 — SSH tasks run through the executor; `runner.sh` is gone (Phase 44.3, ADR-075)

- **Changed (breaking):** command runs, detached runs and `system.facts` on SSH hosts use `machinarchy-agent exec --stdio` with a signed request on stdin. `internal/hostaccess/runner` and `internal/hostaccess/collector` (with their tests) and `domain.QuoteArgv` are removed. A failed install or checksum mismatch now fails the target.
- **Release note:**
  - argv no longer goes through the login shell: shell builtins and syntax need an explicit shell;
  - attached output is up to 128 KiB per stream, first 15 KiB plus the tail (was the first 512 KiB); the stored result stays 64 KiB;
  - programs run with umask `077`, in `HOME`, with the system directories added to `PATH`;
  - the profile's supervisor `systemd`/`setsid` is ignored; `attached` still refuses detached runs;
  - SSH runs and facts need Linux amd64/arm64 hosts and `MACHINARCHY_EXECUTOR_DIR`, also for source builds;
  - new error classes (`executor_*`, `facts_collection_failed`); `runner_*` is gone;
  - runs started by the old runner are not followed (the database must be recreated anyway; deviates from agent ADR-0006 §6);
  - the poller uses one SSH session per target;
  - processes without the agent gateway now load or create the controller signing key;
  - a detached executor upload is not cut off by a worker stop (bounded, up to 5 minutes).
- **Owner decision:** SSH `system.facts` uploads the executor, so it now writes to the host; it still works with execution disabled (ADR-057 amendment).
- **Tests:** client negative tests, a protocol-verifying fake executor for dispatch and end-to-end tests, `TestSystemFactsAreTheSameOverSSHAndAgent` (Linux), `test/systemd` rewritten for the real build.
- **Docs:** `docs/operations.md`, `docs/runbook.md`, `docs/SECURITY.md`, `docs/architecture.md`, ADR-057, ADR-075, `.env.example`.
- **Checks run:** with `GOWORK=off`: `make fmt-check tidy-check vet lint build vuln`; `make test-race` with PostgreSQL 15, RabbitMQ and e2e required; `make test-postgres` with `POSTGRES_IMAGE=postgres:15-alpine`; `make smoke`; `make test-ha` (database full run, NATS and RabbitMQ subsets): all pass. `test/systemd/run.sh` with the pinned v0.3.0 build, and the `internal/dispatch` and `internal/hostaccess` tests plus the SSH/agent facts e2e test in a Linux container: pass (run before the last test-timeout and comment edits). `shellcheck test/systemd/run.sh`: pass.
- **Seen while checking:** two `internal/hostaccess` tests exceeded their 8 s wait under the full race run (wait raised to 1 minute, stand-in build stripped; no assertion changed). One later full run hit the 30 s readiness wait in `TestControllerSigningKeyRotation`; it passed alone, three times in a row and in the next full run, unchanged.
- **Checks not run:** `test/systemd` is opt-in and not in CI; server image build. `make shellcheck` fails only on the untouched `scripts/dev/setup-local.sh`.

## 2026-12-04 — The SSH dispatcher installs a verified executor on SSH hosts (Phase 44.2, ADR-075 §2)

- **Added:** the server image carries the agent v0.3.0 linux amd64/arm64 builds, pinned by `internal/hostaccess/executor/checksums.txt`; the build and the process (`MACHINARCHY_EXECUTOR_DIR`) refuse a mismatch. Before a command run, the host's platform and checksum are checked and the build uploaded when needed (temporary name, on-host SHA-256, atomic rename, two versions kept).
- **Added:** `managed_host_executors` and the Host `Executor` condition saying what was installed or why it cannot be.
- **Changed (breaking):** baseline schema version 16; existing databases must be recreated.
- **Changed:** protocol module `v0.1.3` (no `NATSUserJWT`, ADR-082 §5); SSH client and test server pass standard input.
- **Owner decision:** upload before a host's first run, not at the Host check.
- **Not yet:** runs do not use the executor (44.3), so install failures and a checksum mismatch are logged and recorded but fail no target; `system.facts` triggers no upload. A detached relaunch by the poller does not check again.
- **Docs:** `docs/operations.md`, `docs/runbook.md`, `docs/SECURITY.md`, `.env.example`.
- **Checks run:** with `GOWORK=off`: `make fmt-check tidy-check vet lint build vuln`; `make test-race` with PostgreSQL 15, RabbitMQ and e2e required; `make test-postgres` (PostgreSQL 15 image); `make smoke`; server image build, whose two executor builds matched the pinned checksums: all pass.
- **Checks not run:** the installer against a real Linux host or container with the real agent binary (tests use a stand-in build and a faked `uname` on macOS; a container check was blocked by a tool safety check); running the built image; `make test-ha`; `make shellcheck`.

## 2026-12-04 — Agent targets are claimed together with their command (Phase 43.3)

- **Fixed:** the controller committed an agent target as `Running` and wrote its command afterwards, so a Control Manager killed in between left it `dispatch_lost` with nothing sent. `DispatchCapabilityTarget` now does both in one transaction, only from `Pending`; a failed write leaves the target `Pending` and it is retried. This closes the HA `capability burst` limitation recorded below. SSH targets are unchanged.
- **Design change (owner):** amends ADR-074 §3 for agent targets; `resource.Dispatcher` gains `Enqueue`.
- **Tests:** `TestCapabilityTargetIsClaimedWithItsCommand` (failed before the change).
- **Docs:** ADR-074, ADR-082 implementation notes, `docs/operations.md`.
- **Checks run:** `make fmt-check tidy-check vet lint build vuln`, `make test-race` (PostgreSQL 15, RabbitMQ, e2e required), `make test-postgres` (PostgreSQL 15 image), `make smoke` and `make test-ha` (database full run; NATS and RabbitMQ subsets): all pass. `make shellcheck` not rerun (no script changed since).

## 2026-12-04 — Agent commands are delivered from the database by default (Phase 43.3, ADR-082)

- **Changed (breaking):** the gateway delivers command rows through `internal/delivery`: the `database` engine by default (head claim, `LISTEN/NOTIFY` on PostgreSQL, 2 s poll), or `nats`/`rabbitmq` as an optional relay of row IDs. At most 5 sends, then `undeliverable`. Result acknowledgements are rows too (`agent_result_acks`). Delivery metrics `machinarchy_agent_delivery_*`; replicas with different engines refuse to run together.
- **Configuration:** `MACHINARCHY_AGENT_GATEWAY_ENABLED=true` now turns the gateway on. The `memory` engine and the per-agent NATS credential settings are removed and refused. Production NATS needs the controller's own credential. `deployments/nats/generate` writes only that credential.
- **Removed:** the NATS user JWT issuer, the register/renew broker handlers, agent-facing subjects and the broker result path.
- **Schema:** baseline version 15; existing databases must be recreated.
- **Beyond the ADR text:** brokers carry row IDs, not signed commands; NATS `MaxAckPending: 1` and RabbitMQ single active consumer keep one command in flight per agent across replicas (the new contract suite showed it was not kept).
- **Fixed during verification:** dropping the agent credentials had also removed "allow responses" from the controller's NATS user (generator and test server), so every acknowledgement was refused and each agent got only its first command. Restored, covered by new tests, and the NATS adapter now waits for the server to confirm an ack, so a refusal is logged.
- **Behaviour:** an unacknowledged request that was never sent fails `agent_command_undelivered`; one that was sent waits for its result and ends `Lost`.
- **Not done:** the `NATSUserJWT` protocol field stays until an agent-repository release; the controller no longer sets it. PgBouncer transaction pooling costs delivery latency (documented, not tested). Alert thresholds are documented; no alert rules ship.
- **Tests:** delivery contract and negative tests on SQLite, PostgreSQL, NATS and RabbitMQ; store queue and replica tests; relay retry and panic tests (moved from the dispatcher); agent e2e on all three engines; HA full run on the database engine and a subset through each broker.
- **Docs:** `docs/operations.md`, `docs/runbook.md`, `docs/architecture.md`, `docs/SECURITY.md`, `docs/ROADMAP.md`, `README.md`, `CONTRIBUTING.md`, `.env.example`, ADR-082 and index.
- **Checks run:** `make fmt-check tidy-check vet lint build vuln`: pass. `make test-race` with PostgreSQL 15, RabbitMQ and e2e required: pass. `make test-postgres` with `POSTGRES_IMAGE=postgres:15-alpine`: pass (on the default 16 image the restore exercise cannot run with the local `pg_dump` 15). `make smoke`: pass. `make shellcheck`: fails only on the untouched `scripts/dev/setup-local.sh`.
- **HA:** database engine, full run: pass (an earlier run failed `capability burst`). NATS and RabbitMQ subsets: baseline, shared gateways, SSH kills and broker partition pass; `capability burst` **fails** on both.
- **Known limitation:** `capability burst` kills a Control Manager right after submitting. A kill between committing a target as `Running` and writing its command row ends the target `dispatch_lost` (ADR-074 allows this; the test expects success). The same failure reproduces on `main`, so it predates this change. Test and dispatch are unchanged; this needs an owner decision.

## 2026-12-04 — ADR-082 accepted (Phase 43.2)

- **Changed:** the owner accepted ADR-082 as revised, answering yes to its three questions; its status and index row say so. Documentation only; nothing is implemented (43.3).
- **Checks run:** none applicable.

## 2026-12-04 — ADR-082 proposed: Agent delivery port (Phase 43.1)

- **Added:** `docs/adr/ADR-082-agent-delivery-port.md` and its index row. It proposes an `AgentDelivery` port with a `database` engine by default and NATS/RabbitMQ as an optional engine, removal of the per-agent NATS credential and agent-facing subjects, and removal of the `memory` engine.
- **Revised after review:** the gateway records sends and acknowledgements with both engines, so expiry outcomes match; at most 5 sends, then `undeliverable`, so a stuck command no longer blocks the queue; binding check at delivery with both engines; one engine across replicas enforced at startup; result acknowledgements in their own `agent_result_acks` table; delivery metrics and alerts.
- **Status:** proposed, awaiting the owner (43.2), with three questions at the end of the ADR. Documentation only; nothing is implemented (43.3).
- **Checks run:** `make fmt`; relative links in the changed ADR files resolve. Go tests not run (no code changed).

## 2026-12-04 — Target lease and SSH keepalive settings (Phase 42.4)

- **Added:** `operations.targetLeaseSeconds` (default 120, 30–900), used by both the Operation controller and the dispatcher, and `ssh.keepaliveSeconds` (default 0, off; 10–300) for the session of an attached run. Both are restart-required; other values are refused at publish. Stored revisions without them use the defaults and keep their checksum.
- **Behaviour:** defaults change nothing. A keepalive that cannot be sent, or stays unanswered for three intervals, closes the session; the target fails as a lost connection (`remote_execution_failed`), and the command may still run on the host. No lease value re-dispatches a target; detached relaunch stays gated by launch age and the runner's lock.
- **Limitations:** a short lease marks healthy runs `dispatch_lost` during a database stall of that length. Host and detached-poll leases stay fixed at 2 minutes. Host checks, detached sessions, facts and agent connections send no keepalive.
- **Tests:** setting bounds and stored-document compatibility; a command outliving its lease runs once; keepalive on a live and on a silently dead connection; error class of a session without exit status.
- **Docs:** `docs/operations.md`, `docs/runbook.md`.
- **Checks run:** `make fmt-check tidy-check vet lint build vuln`; `make test-race` with PostgreSQL 15, RabbitMQ and `test/e2e` required; `make test-postgres` on PostgreSQL 15; `make test-ha`; `make smoke`: pass. `make test-postgres` with its default PostgreSQL 16 fails only the restore exercise (local `pg_dump` is 15). Fuzzing, benchmarks and `make shellcheck` not run.

## 2026-12-04 — Ready SSH Hosts are checked weekly (Phase 42.3)

- **Changed:** a `Ready` SSH Host is re-checked every `reconciliation.sshHostCheckSeconds` (new, default 604800, range 300–2592000, restart required) plus up to a tenth per Host, instead of every `controlManager.resyncSeconds`, to stop needless SSH connections. `ProbeOverdue` for such a Host counts from the due time.
- **Unchanged:** new or changed Hosts, Access Profile changes and host-key failures on a run are checked at once; Hosts that are not `Ready` retry every `managedHostResyncSeconds`; agent Hosts as before.
- **API/CLI:** `status.lastObservedAt` (already served) is now read by the CLI and shown as a `CHECKED` column in `hosts` (and after `hosts add`) and as `Last check` in `hosts show`. Stored runtime-config revisions without the setting use the default and keep their checksum.
- **Limitations:** `Ready` can be up to about 7.7 days old; a rotated secret does not trigger a check; a crash between a recheck event and its result leaves the Host to its interval.
- **Docs:** `docs/operations.md` (also corrected the `managedHostResyncSeconds` description), `docs/runbook.md`, ADR-074 §4 note.
- **Checks run:** `make fmt-check tidy-check vet lint`, `make test-race`, store tests on PostgreSQL 15, `make test-ha`, `test/e2e` (RabbitMQ test skipped: no server), `make smoke`, `make vuln`: pass; after the later CLI-only table change, `make fmt-check vet lint`, `go test -race ./internal/cli/...` and `make smoke` again: pass. Not passing: `make shellcheck` fails on the untouched `scripts/dev/setup-local.sh` (SC1128); on PostgreSQL 16 the restore exercise fails because the local `pg_dump` is 15.

## 2026-12-04 — Smoke test no longer fails on a passing check

- **Fixed:** `scripts/smoke.sh` piped CLI output into `grep -q` under `pipefail`; when `grep` exited at the first match the CLI got SIGPIPE and the check failed (exit 141). The six checks now capture the output first and still require the command to succeed and the pattern to match. This closes the flake noted under Phase 42.2.
- **Checks run:** `make smoke` build then `scripts/smoke.sh` 15 times in a row, all pass; `shellcheck scripts/smoke.sh`, clean; the new helper checked against a non-match, a failing command and long output. Go tests not run (no Go code changed).

## 2026-12-04 — Dispatchers per work class; Host checks are probes (Phase 42.2, ADR-074)

- **Changed:** `internal/operationworker` is replaced by `internal/dispatch` (slots, routing) with `dispatch/ssh` (attached, detached and its poller, SSH facts), `dispatch/agent` (commands, relay, results) and `dispatch/probe`. The Host controller does no remote I/O: it asks for a probe, and the result comes back to it and wakes it. Execution metric names (`machinarchy_operationworker_*`) are unchanged.
- **Behaviour:** after a spec or trust change `Ready`/`Reachable` are `Unknown` (`ProbePending`) until a check of that generation reports; with no result for twice `controlManager.resyncSeconds` they are `Unknown` (`ProbeOverdue`). Both reasons are new. One probe per Host is queued or running, new and changed Hosts first; an old generation's result is dropped. `hosts add` waits for `observedGeneration`, and the CLI's host `-o json|yaml` status now includes it.
- **Slots and settings:** classes `probe` (`MACHINARCHY_HOST_PROBE_SLOTS`, new, default 16, 1–128), `plan` (4; no such tasks yet) and `run` (`controlManager.workers`, as before), with metrics `machinarchy_dispatch_slots_in_use`, `_slot_wait_seconds`, `_refused_total` (label `class`).
- **Tests:** added probe queue, old-generation, `ProbeOverdue`, class starvation, controller import rule and stale-`Ready` CLI tests. Moved the worker tests with the code. Changed: host fixtures carry `observedGeneration`; the scheduler wiring test now expects the prober as the one background worker; two test setups start a prober.
- **Docs:** architecture, operations (classes and alerts), runbook (reasons), ADR index, README, `.env.example`. The `operation worker started` log message is unchanged.
- **Checks run:** `go test -race ./...` with PostgreSQL and RabbitMQ required (includes `test/e2e`), pass; `make test-ha`, pass; `make tidy-check fmt-check vet build lint vuln`, pass. A first HA run failed: two kill scenarios because the startup log message had been renamed (restored), and the capability burst with 2 of 15 targets `dispatch_lost`, which did not recur (the crash fell between committing a target and storing its command; that path is unchanged). Fuzzing and benchmarks not run.
- **Known:** `make smoke` failed 1 of 3 runs, and once before that: `scripts/smoke.sh` pipes into `grep -q` under `pipefail`, so the CLI can exit 141 (not changed here).

## 2026-12-04 — Operations are dispatched by a controller, at most once (Phase 42.1, ADR-074)

- **Breaking, storage:** the baseline is now `000014_baseline.up.sql` (`operation_targets` gains `dispatch_attempt`, `dispatch_owner`, `dispatch_lease_ns`); existing databases must be recreated.
- **Changed:** a new `operation` controller on the engine owns the lifecycle (start, approval expiry, deadline, cancel, finish). It commits each target `Running` before the operation worker, now a dispatcher only, sends anything. The worker's own recovery, scheduling and Operation queue are gone.
- **Behaviour:** a `Running` target is never dispatched again, SSH `system.facts` included (owner decision; ADR-057 amended). A lost dispatcher's targets end `Interrupted` (`dispatch_lost`) once their 2-minute lease expires; a stop ends them `worker_stopped`. A panic in a dispatch fails that target (`worker_panic`) instead of interrupting the Operation. A detached launch handle is recorded before the command is sent. A result of a superseded attempt is refused.
- **Tests:** added crash-point, two-replica, stale-attempt, external-target, cancel, deadline, policy and approval-expiry tests. Rewritten for the new behaviour: the worker panic test, the SSH facts restart test (no re-collection), the end-to-end crash simulation (no re-execution) and the HA attached-run kill. Detached tests now wait for a confirmed launch handle.
- **Known cost:** each active Operation is stepped about once a second, which takes and releases a lease on PostgreSQL.
- **Docs:** operations, runbook and architecture describe the new recovery behaviour.
- **Not included:** configurable lease and SSH keepalive, and less frequent SSH status checks, are planned only.
- **Checks run:** `make fmt`, `go build ./...`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...` with PostgreSQL 15 and RabbitMQ 4.1 required and the agent end-to-end test required, and `make vuln` passed. `make test-ha`: every scenario passed except the attached-run kill, whose new assertion looked up the wrong key; after that one-line fix the Control Manager kill scenarios were rerun and passed (the other scenarios were not rerun). Not run: smoke script, benchmarks, standalone `gosec`.

## 2026-12-04 — Operations carry tasks (Phase 41.3, ADR-081)

- **Breaking, API:** submit and schedule bodies and `spec` use `task {name, input, timeoutSeconds}`, `concurrency` and `retry`; `run`, `capability` and `kind` are removed (list entries carry `task`). Programs are the task `exec.run` with input `{argv, detach}`. These endpoints now refuse unknown members (400) and non-JSON content types (415). CLI commands and flags are unchanged; `-o json|yaml` follows the API.
- **Breaking, storage:** the baseline is now `000013_baseline.up.sql` (`task_name` replaces `kind` and `capability`); existing databases must be recreated.
- **Policy:** one task table holds connectors, execution allow list, approval, timeouts, scheduling options and redaction. New: listing `exec.run` in the approval programs holds every run; unknown task names under `exec.` and `config.` are refused; `exec.run` input is strictly decoded and re-encoded before it is checked.
- **Correction:** ADR-081 had named a `--capability` flag that does not exist; the flag stays `--do`.
- **Tests:** existing tests converted to the new shapes; added task table, reserved name, strict input, approval and old-shape refusal tests.
- **Checks run:** `make fmt`, `go build ./...`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...` with PostgreSQL 15 and RabbitMQ 4.1 required and the agent end-to-end test required, the HA scenarios (`MACHINARCHY_HA=1 go test ./test/ha/`) and `govulncheck ./...`, all passed. `gosec` on the touched `internal/` trees reports 5 findings, all on lines older than this change. Not run: smoke script, benchmarks.

## 2026-12-04 — ADR-081 accepted (Phase 41.2)

- **Changed:** the owner accepted ADR-081 as proposed; its status and index row say so. Documentation only.
- **Checks run:** none applicable.

## 2026-12-04 — ADR-081 proposed: Operations carry tasks (Phase 41.1)

- **Added:** `docs/adr/ADR-081-operations-carry-tasks.md` and its index row. It proposes one `task {name, input, timeoutSeconds}` per Operation and one task table for allow list and approval, with the old `run`/`capability` shapes removed.
- **Status:** proposed, awaiting the owner (41.2). Documentation only; nothing is implemented (41.3).
- **Checks run:** relative links in the changed ADR files resolve. No code changed; Go tests not run.

## 2026-12-04 — Schedules and refreshes run as engine controllers (Phase 40.3)

- **Changed:** the schedule sweep and the fact and package refresh loops are controllers of the one engine (ADR-074 §5): `schedule` (one key per enabled schedule, requeued for its next firing, at most 5 minutes ahead), `facts-refresh` and `packages-refresh` (one key per workspace with Hosts, stepped once a minute). Their own goroutines and leases (`schedule-firing`, `*-refresh`) are gone; the engine's per-key and resync leases replace them. They now appear in the per-controller metrics.
- **Events:** creating, changing, enabling or disabling a schedule writes `machinarchy.schedule.changed` to the outbox in the same transaction, which wakes its controller.
- **Resync:** a controller can set its own resync interval (`ControllerConfig.ResyncInterval`): 30 s for schedules, 1 minute for refreshes, so recovery stays close to the old sweeps.
- **Metrics:** names unchanged; `*_failures_total` now counts failed steps (one schedule or one workspace), not failed sweeps.
- **Deviation:** the refreshes requeue every minute, not once per refresh interval as ADR-074 §5 words it; the longer requeue would leave Hosts beyond the 200 per run waiting a whole interval.
- **Upgrade note:** during a rolling upgrade, old replicas quarantine the new event and keep sweeping.
- **Tests:** tests of the removed loops and sweep leases are rewritten as controller tests (owner approved); `ListDueSchedules` is replaced by `ListScheduleKeys`.
- **Checks run:** `go build ./...`, `go vet ./...`, `gofmt -l`, `golangci-lint run` (0 issues), `go test -race -count=1 ./...` with PostgreSQL 15 required, and the HA scenarios (`MACHINARCHY_HA=1 go test ./test/ha/`), all passed. Not run: RabbitMQ tests (no `MACHINARCHY_TEST_AMQP_URL`), `govulncheck`, standalone `gosec`, smoke script.

## 2026-12-04 — Per-controller queues, wait metrics and `OperationFinished` (Phase 40.2)

- **Changed:** each controller registered with the engine has its own bounded queue, workers, rate limit, step timeout and retry delays (`ControllerConfig`, range-checked at registration; at most 512 workers in total). Zero fields take the engine's settings, so the Host controller behaves as before. Startup resyncs run concurrently.
- **Metrics:** `queue_depth` gains a `controller` label (sum over it for the old value); new `queue_wait_seconds` and `queue_dropped_total`. `reconcile_duration_seconds` now starts after the rate-limit wait. Alert and tuning guidance in `docs/operations.md`.
- **Operations:** internal owner reference (`owner_kind`, `owner_id`); `machinarchy.operation.finished` is written to the outbox in the transaction that makes an Operation final and wakes the owner's controller. Nothing sets an owner yet (40.3 and later).
- **Breaking:** schema baseline is now `000012_baseline.up.sql`; existing databases must be recreated.
- **Settings:** none added; the Host controller keeps `controlManager.workers`, `workQueue.*` and `reconciliation.timeoutSeconds`.
- **Checks run:** `make fmt`; `go vet ./...`; `golangci-lint run ./...`; `go test -race -count=1 ./...`; `go test -race -count=3 ./internal/controlmanager`; `go test -race ./internal/store/...` on PostgreSQL 15, and on 16 (only `TestRestoreExercise/postgres` fails there: local `pg_dump` 15); `MACHINARCHY_HA=1 go test ./test/ha/`; `govulncheck ./...`; `gosec` on the touched packages (one low-confidence G101 in unchanged `internal/domain/audit.go`). The RabbitMQ agent e2e test was skipped; CI not run.

## 2026-12-04 — Migrations folded into one baseline (owner decision)

- **Changed:** migrations 000001–000010 are one file per dialect, `000011_baseline.up.sql`. Schema changes go into the baseline while in development, raising its version number (ADR-055 amendment).
- **Breaking:** databases from release 0.2.7 or earlier are refused and must be recreated; there is no in-place upgrade.
- **Why number 11:** the migrator tracks version numbers only, so an older database recorded as version 1 would otherwise be accepted with tables missing.
- **Tests:** the baseline-upgrade test is removed with the upgrade path; the refusal test now covers a database at version 1.
- **Docs:** `docs/operations.md` (upgrades), `docs/architecture.md`, `docs/SECURITY.md`, ADR-055.
- **Checks run:** old and new schema compared (SQLite objects and normalized SQL: no differences; PostgreSQL 16 `pg_dump`: identical); `make fmt`; `go vet ./...`; `golangci-lint run ./...`; `go test -race -count=1 ./...`; `go test -race ./internal/store/...` on PostgreSQL 15. HA scenarios, CI, `gosec`, `govulncheck` not run.

## 2026-12-04 — Per-kind lister and resync lease in the engine (Phase 40.1)

- **Changed:** `controlmanager.Controller` gains `List`, the resync lister; the engine scans each registered kind through it, on its own timer, under its own resync lease. `HostController` lists Hosts; `Dependencies.Hosts` is removed. The lease row uses `domain.DefaultWorkspaceID` instead of a literal `1` (a lease must name an existing workspace); the scan itself covers every workspace.
- **Upgrade note:** the Host resync lease ID changes from `managed-hosts` to `host`, so during a rolling upgrade old and new replicas may each scan once per interval. Per-Host leases still serialize reconciles.
- **Unchanged:** one shared queue, workers and rate limit (40.2); the schedule and facts-refresh loops (40.3).
- **Tests added:** a second kind resyncs across pages and workspaces without engine edits; a lease held elsewhere stops only its kind; a failing lister aborts startup and releases leases.
- **Checks run:** `make fmt`; `go vet ./...`; `golangci-lint run ./...`; `go test -race -count=3 ./internal/controlmanager`; `go test -race -count=1 ./...`; `MACHINARCHY_HA=1 go test ./test/ha/` (PostgreSQL leases, all scenarios pass). CI, `gosec`, `govulncheck` not run; `make test-postgres` not run (no store change).

## 2026-12-04 — Agent types moved into the domain (Phase 39.1)

- **Changed (no behavior change):** `Agent`, host-binding error, enrolment (token) types, signing key types and their store ports moved from `internal/agentgateway` to `internal/domain/resource`; `Store` is now `AgentStore` and `TokenStore` is `EnrollmentTokenStore`. Lease state stays on `Agent`; lease timing config stays in the gateway.
- **Why:** `hostaccess`, `store/agents` and the HTTP handler imported the gateway only for these types.
- **Added:** `internal/architecture_test.go` forbids adapter → adapter imports (one exception: `transport/grpcserver` → `agentgateway`); `docs/architecture.md` states the rule.
- **Checks run:** `make fmt`; `go build ./...`; `go vet ./...`; `golangci-lint run ./...`; `go test -race -count=1 ./...` (includes `test/e2e`, `test/ha`); `go test -race ./internal/store/...` against PostgreSQL 16 (only `TestRestoreExercise/postgres` fails: `pg_dump` exit 1, the known local `pg_dump` 15 mismatch). CI, `gosec`, `govulncheck` not run.

## 2026-12-03 — Fix non-idempotent time masking in grouped output

- **Fixed:** `Normalise` (`internal/cli/group`) masked `00:00:00,0X0000` differently on a second pass; found by the `FuzzNormalise` run on `main`. ISO offsets and syslog fractions had the same flaw.
- **Behavior change:** a time whose fraction or offset runs into a word is now masked up to its seconds (`14:02:11.250ms` becomes `<time>.250ms`); before, it was left unmasked.
- **Checks run:** `make fmt`; `go test ./internal/cli/...`; `go vet ./internal/cli/group`; `FuzzNormalise` for 180s; `make fuzz FUZZTIME=15s`; `make lint`. CI not run.

## 2026-12-03 — Outside review of the `file` example arranged (Phase 37.4)

- **Reported by the owner:** an outside review of `docs/examples/config-file-item.md` is arranged. No review results are recorded yet.
- **Checks run:** `make fmt`. Changelog only; no tests run.

## 2026-12-03 — ADR-076 to 080 and the provider contract accepted (Phase 37.4)

- **Decided:** the owner accepted ADR-076 (naming), 077 (format), 078 (enforcement modes), 079 (secrets), 080 (offline agent) and the [provider contract](docs/developer/architecture-provider-contract.md).
- **Changed (docs only):** status lines, ADR index rows, `file` example header.
- **Still open:** the C2 exit check also needs the `file` example to be reviewable by someone outside the project; that review is not arranged.
- **Not implemented:** stage D carries the work.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files). No code tests or CI run.

## 2026-12-03 — Review of proposed ADR-076 to 080 and the provider contract (Phase 37)

- **Checked:** claims against the code, the agent and earlier ADRs. Agent tasks keep running when the connection drops and their results are redelivered; late results write only to `Running` targets; protocol and output limits match.
- **Fixed (docs only, still proposed):**
  - Plans no longer reveal file content: fingerprints are HMACs with a key per plan, and content is reported only as different (contract §2, `file` example).
  - Host scope: the root service's allow list also names item type and path prefix for configuration tasks (ADR-078 §2, amends ADR-075 §4.1).
  - Secret values are bound to the signed task by salted digests, so the agent or login account cannot swap them (ADR-079 §3).
  - ADR-078: access table; recorded principal for every assignment; standing confirmation of protected environments; exact Hosts in protected environments; departure from ADR-073 §6 stated.
  - ADR-076: conflicts compared across types in shared key namespaces; publish permission; `maxTargets` range.
  - ADR-077: RFC 8785 canonical JSON; the 16 KiB capability input limit does not apply.
  - Contract: `config.apply` input holds only the items to change.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files); relative links in changed documents resolve. No code tests or CI run.

## 2026-12-03 — Provider contract and `file` example, proposed (Phase 37.3)

- **Added (docs only), proposed:** `docs/architecture-provider-contract.md` (`validate`, `observe`, `diff`, `apply`; item statuses, error classes, task refusals, bounds) and a one-page `docs/examples/config-file-item.md` for outside review.
- **Changed:** the proposed ADR-077 document bounds drop to 100 items, 48 KiB canonical and 32 KiB inline content. The earlier numbers did not fit the 64 KiB task input of the agent protocol.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files); relative links in the new and changed documents resolve. No code tests or CI run.

## 2026-12-03 — Propose ADR-079, 080: secrets in configuration and offline agents (Phase 37.2)

- **Added (docs only), both proposed:** ADR-079 (D9: pinned secret references of a new purpose, owner-only use, exact accepted Hosts, values resolved at dispatch and never stored or sent through a broker) and ADR-080 (D10: expired work never starts, no local desired state until vision F4, limits F4 must keep). ADR index updated.
- **Known limitation:** ADR-079 needs agent client certificates, which no released agent presents yet.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files); relative links in the new ADRs and the index resolve. No code tests or CI run.

## 2026-12-03 — Propose ADR-076, 077, 078: configuration naming, format and modes (Phase 37.1)

- **Added (docs only), all proposed, nothing implemented:** ADR-076 (D3: Configuration, items, Config Assignment; pinned revisions), ADR-077 (D4: strict YAML/JSON with a versioned schema, no templating) and ADR-078 (D5: `detect` by default, `enforce` through plans and Operations with a standing approval). ADR index updated.
- **For the owner to weigh:** the standing approval in ADR-078 relaxes ADR-066's approval per change; ADR-076 notes that `runtime-config` already uses the word "configuration".
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files); relative links in the new ADRs and the index resolve. No code tests or CI run.

## 2026-12-03 — CI: wider documentation list for the pull request skip

- **Changed:** the `changes` job in `.github/workflows/ci.yml` also treats `CONTRIBUTING.md`, `AGENTS.md`, `.github` Markdown and issue templates, `docs/archive/`, `docs/development/`, `docs/examples/`, `docs/operations.md`, `docs/product-vision.md`, `docs/ROADMAP.md` and `docs/SECURITY.md` as documentation. `mk/`, `scripts/`, workflow files and release settings still run CI. `.github/WORKFLOWS.md` lists the paths.
- **Checks run:** detection script over every tracked file; YAML parse; `go test ./...` passed with the listed files removed (PostgreSQL, RabbitMQ and e2e requirements not set locally); `make fmt`. Not yet run on GitHub Actions.

## 2026-12-03 — CI: skip heavy jobs on documentation-only pull requests

- **Changed:** `.github/workflows/ci.yml` gains a `changes` job. A pull request touching only `docs/adr/**/*.md`, `docs/architecture*.md` or `ChangeLogAI.md` skips `verify`, `security` and `images`; a failed detection runs them. Pushes to `main`, `beta` and `alpha` are unchanged. `.github/WORKFLOWS.md` describes the rule.
- **Why:** an ADR-only pull request ran race tests, e2e, fuzzing and image builds. The list is narrow because tests and the build read other documents.
- **Checks run:** detection script against sample commits; YAML parse; `go test ./...` passed with the listed documents removed (PostgreSQL, RabbitMQ and e2e requirements not set locally); `make fmt`. Not yet run on GitHub Actions; `actionlint` not available.

## 2026-12-03 — ADR-074 and ADR-075 accepted (Phase 36.3)

- **Decided:** the owner accepted [ADR-074](docs/adr/ADR-074-one-reconcile-engine-and-dispatchers.md) (D1: the controller reconciles; one engine, Operation controller, dispatchers) and [ADR-075](docs/adr/ADR-075-one-host-executor-resident-and-ephemeral.md) (D2: one host executor; root through a shared root executor service) as amended. This meets the vision C1 exit check.
- **Changed (docs only):** status lines, ADR index rows, review §8 note.
- **Not implemented:** stage R and Phase 46 carry the work.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files). No code tests or CI run.

## 2026-12-03 — ADR-075: decide privileged execution (Phase 36)

- **Changed (docs only), ADR-075 still proposed:** §4 replaces the "separate ADR later" gate with a decision. Root goes through one root-owned executor started by a systemd socket unit; the agent (`machagent`, keeps `NoNewPrivileges=true`) and the SSH login user reach it through group `machinarchy-exec`. The service verifies tasks with its own trusted-keys file, replay ledger and host allow list, so the agent or login account cannot forge tasks and the host can veto any task. Install via `install.sh --privileged`, operator tooling, or an optional owner-only, always-approved `hosts prepare` over a separate `sudo` profile (the agentless path); upgrades by a signed `executor.upgrade` task.
- **Also:** upload and image-size consequences now give numbers (about 2.5 GB per executor version for 500 hosts; about 10 MB compressed added to the controller image) and the release order (agent first, then controller). New alternatives recorded (sudoers rule, agent as root, operator-install only). Review §8 note updated.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files). No code tests or CI run.

## 2026-12-03 — ADR-074: concrete fixes for four review risks (Phase 36)

- **Changed (docs only), ADR-074 still proposed:**
  - §3 dispatch at most once now reuses today's rule (commit `Running` with an attempt number before any remote call; `Interrupted`/`dispatch_lost` only after the dispatcher's target lease expires; detached targets re-adopted, not re-run) and names three crash tests.
  - §4 adds probe rules so `Ready`/`Reachable` stay honest when checks become asynchronous: per-generation coalesced probes, reserved probe slots, `ProbePending` and `ProbeOverdue` reasons (add-only per ADR-064), CLI waits on `observedGeneration`.
  - §5 says how the schedule sweep and facts refresh become controllers.
  - §2 requires defaults, ranges, per-controller and per-class wait metrics and alerts before settings are exposed.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files). No code tests or CI run.

## 2026-12-03 — Amend proposed ADR-074 and ADR-075 after review (Phase 36)

- **ADR-074:** a target is marked `dispatching` in a fenced write before any remote call and is never dispatched again without an opt-in retry; R4 must test a crash on both sides of the call. Names where the schedule sweep and facts refresh (controllers), fact-history prune (stays a sweeper) and detached polling (SSH dispatcher) go. Wait-time metrics per controller and work class are required.
- **ADR-075:** fixed an error: SSH tasks are addressed by host, Operation, target and attempt, since binding epochs exist only for agent bindings. Executor builds are verified through the signed controller image. Adds ADR-030 to the amended list. New gate: no root-needing item until a separate ADR decides privileged execution on both transports.
- **Status:** both still proposed, awaiting owner acceptance (roadmap 36.3). Docs only.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files). No code tests or CI run.

## 2026-12-03 — Proposed ADR-075: one host executor (Phase 36.2)

- **Added (docs only):** [ADR-075](docs/adr/ADR-075-one-host-executor-resident-and-ephemeral.md), proposed answer to product-vision D2: the agent binary runs resident or once over SSH, with verified upload, signed host-addressed tasks and Linux amd64/arm64. Amends ADR-028 and 031.
- **Owner attention:** unlike review §9, the controller never uploads a privileged executor; `sudo` needs an operator-installed root-owned binary and key file. Privileged execution by the resident agent is left undecided.
- **Changed:** ADR index row; review §8 note.
- **Status:** awaits owner acceptance (roadmap 36.3). Nothing is implemented.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files). No code tests, security checks or CI run.

## 2026-12-03 — Proposed ADR-074: who reconciles (Phase 36.1)

- **Added (docs only):** [ADR-074](docs/adr/ADR-074-one-reconcile-engine-and-dispatchers.md), proposed answer to product-vision D1: the controller owns desired state and authorization; one reconcile engine with a queue per controller, an Operation controller and dispatchers. Amends ADR-006, 013, 014 and 030.
- **Changed:** ADR index row; a note in `docs/architecture-review-cm.md` §8 that its proposed ADR numbers are taken.
- **Status:** awaits owner acceptance (roadmap 36.3). Nothing is implemented.
- **Checks run:** `make fmt`; `go test ./docs/...` (no test files). No code tests, security checks or CI run.

## 2026-12-03 — `make bench-real-hosts` (Phase 33.2 follow-up)

- **Added:** one target (`mk/containers.mk`) that builds, starts the SSH fixtures, waits until they are healthy and runs `scripts/dev/bench-real-hosts.sh`, at the owner's request. It still needs the `machinarchy-agent` checkout and leaves the fixtures running.
- **Docs:** `deployments/testing/README.md`, `docs/operations.md` and the script header name the target. Published results unchanged.
- **Checks run:** `make fmt`; `make help`; `shellcheck scripts/dev/bench-real-hosts.sh`; `make bench-real-hosts BENCH_TIME=1x` passed with the fixtures already running (parallel scenario: 20 of 240 targets failed, the `MaxStartups` limit already recorded). Not run: a first start of the fixtures, Go tests (no Go change), CI.

## 2026-12-03 — Backup and restore times at 500 hosts (Phase 33.3)

- **Added:** `TestRestoreExercise` takes `MACHINARCHY_RESTORE_HOSTS` to seed a large dataset and logs backup, restore, open and audit-verify times; it now also compares row counts after the restore.
- **Changed (test only):** the PostgreSQL half follows the documented procedure (`pg_dump --format=custom`, `pg_restore` into an empty database). It needs `pg_restore` instead of `psql`, and a user that may create a database. SQLite restores by copying the backup file.
- **Results:** `docs/operations.md`, "Measured backup and restore times". At 500 hosts: SQLite (1.8 GiB) backup 28 s, restore 3.4 s; PostgreSQL 16 (2.2 GiB) backup 77 s, restore 39 s.
- **Limits:** 500 hosts is the unconfirmed D6 proposal and the history is assumed; one laptop, one run each; PITR and backup transfer not measured.
- **No production code changed.**
- **Checks run:** `make fmt vet lint`; the 500-host run on SQLite and PostgreSQL 16; `go test -race ./internal/store/...` with PostgreSQL 16 required; `go test ./...` (SQLite). The first `go test ./...` run failed once in `internal/bootstrap` `TestCredentialDenialPaths` (not touched here; cause not found); it passed alone, in five package runs and in a second full run. Not run: CI, RabbitMQ, `make test-ha`, fuzzing.

## 2026-12-03 — Benchmarks against containers over SSH and an agent (Phase 33.2)

- **Added:** `BenchmarkRealHosts` (`test/bench/real_test.go`, skipped without its variables) measures a running control plane through its API; `scripts/dev/bench-real-hosts.sh` runs it against the SSH fixtures and one agent container (`deployments/testing/agent.docker-compose.yml`).
- **Results:** `docs/operations.md`, "SSH and agent baseline on local containers". Containers on one laptop, not real hosts; the owner accepted them for this step.
- **Finding:** 8 Operations at once over 3 servers registered 10 times each failed 14–18% of targets; `sshd` dropped connections under its default `MaxStartups`. One record per server: no failures.
- **Decision:** no fleet-wide SSH admission added (`ssh.maxConcurrent` bounds a process; the limit hit is per server). **Known limit:** no per-host limit across Operations.
- **No production code changed.**
- **Checks run:** `make fmt vet lint`; `shellcheck scripts/dev/bench-real-hosts.sh`; `go test ./...` (SQLite, no PostgreSQL or RabbitMQ settings); the benchmark script on SQLite (30 and 3 records) and PostgreSQL 16 (30 records). `make shellcheck` fails on the unrelated `scripts/dev/setup-local.sh` (SC1128). Not run: CI, race detector, `make test-ha`, fuzzing.

## 2026-12-03 — `machinarchy schedules` in the CLI (Phase 32.5)

- **Added (ADR-073 §8):** `schedules` list, show, create, update, enable, disable and delete, with the target and run flags of `run`, the same preview, `--max-targets` for rules, environment confirmation (stored as the standing one) and the active env scope. Show reports the next run, suspension reason and last outcome; server text is sanitised; an older server (404) is named.
- **Choices not fixed by the ADR:** host names and patterns are kept as `hostIds`; tags, groups and `all` stay a rule (`--pin` keeps today's hosts). A new program on `update` drops retry. The schedule runs with the saved credential, so an API token's expiry suspends it (the CLI says so).
- **Docs:** `docs/cli/commands.md`, `docs/operations.md`, ADR-073 status; removed the stale "Nothing fires yet" API description (OpenAPI files regenerated). Output schema goldens for `schedules` and `schedules show`.
- **Smoke:** `scripts/smoke.sh` now creates, shows, updates, disables, enables and deletes schedules against a real monolith, with a larger rate-limit burst for the extra requests.
- **Checks run:** `make fmt tidy-check vet build lint vuln smoke`; `shellcheck scripts/smoke.sh`; `go test -race ./...` with PostgreSQL 16 and RabbitMQ 4 (all but `TestRestoreExercise`: local `pg_dump` is 15); `go test -race ./internal/store/...` with PostgreSQL 15. `make test-ha`. No CI run.

## 2026-12-03 — The Control Manager fires schedules (Phase 32.4)

- **Added (ADR-073 §3–§8):** a 30 s sweep under a lease creates one Operation per scheduled time; the principal is rebuilt at each firing and lost access suspends the schedule; submission checks and run approval apply; missed, skipped and refused times are recorded in `status.lastFiring` and audited; the Operation and the schedule advance in one transaction conditional on revision and next firing. Operations show `scheduleId` and `scheduledFor`. Metrics `machinarchy_schedule_firings_total` and `machinarchy_schedule_failures_total`.
- **Fixed on the way:** submitting a run no longer reports a storage failure while reading an Access Profile as "not found" or "invalid"; a schedule update that keeps the timetable no longer overwrites the next firing with the value it read.
- **Migration:** 000010 (unreleased) gained `schedules.last_firing`; a development database migrated by an earlier build of this branch must be recreated.
- **Docs:** `docs/operations.md`, `docs/SECURITY.md`, `docs/api/README.md`, ADR-073 status, regenerated OpenAPI files. Split deployments must give the Control Manager the run approval settings.
- **Not yet:** CLI (32.5).
- **Checks run (macOS):** `make fmt tidy-check vet build lint vuln smoke api-docs` and `make test-ha` pass (the HA scenarios have no scheduled-run case); `go test -race ./internal/... ./docs/...` with PostgreSQL 16 required, one failure: `TestRestoreExercise/postgres` (local `pg_dump` is 15); `./internal/store/...` passes with `-race` against PostgreSQL 15; the remaining packages pass `go test -race` (including `test/e2e`, without opt-in settings). Not run: CI, RabbitMQ, benchmarks, fuzzing.

## 2026-12-03 — Schedule resource and API; nothing fires yet (Phase 32.3)

- **Added (ADR-073):** `/api/v1/managed/schedules` (create, read, list, replace, enable, disable, delete); own five-field cron parser with time zones and a 5-minute floor; sealed definitions, covered by key rewrap; `schedule.*` audit events; migration 000010 (schedules table, `operations.schedule_id` and `scheduled_for`, unused until firing).
- **Choices not fixed by the ADR (noted in its status):** enable re-checks the definition and replaces the stored environment confirmation; the audit checksum excludes arguments and capability input; the built-in time zone data is only Go's fallback.
- **Docs:** regenerated OpenAPI files, `docs/api/README.md`, `docs/SECURITY.md`, `docs/operations.md`; the new fuzz target is in `FUZZ_TARGETS`.
- **Not yet:** firing, suspension and approval per firing (32.4); CLI (32.5).
- **Checks run (macOS):** `make fmt tidy-check vet build lint vuln smoke api-docs` pass; `go test -race -count=1 ./...` with PostgreSQL 16 required, one failure: `TestRestoreExercise/postgres` (local `pg_dump` is 15); `./internal/store/...` passes with `-race` against PostgreSQL 15; 20 s fuzz of `FuzzParseTimetable`. One capability schedule test was added after the full run and run on its own. Not run: CI, `make test-ha`, e2e, RabbitMQ, benchmarks.

## 2026-12-03 — Accept ADR-073 (Phase 32.2)

- The owner accepted the scheduled runs design as proposed, including the standing confirmation for protected environments; status updated in the ADR and its index. No code or behavior changes: implementation is planned in 32.3–32.5.
- **Checks run:** `go test ./docs/...` (the packages have no test files). Not run: code tests, lint, security checks, benchmarks.

## 2026-12-03 — Propose scheduled runs design (Phase 32.1)

- Added ADR-073 (proposed, for owner decision in 32.2) and its index row: cron timetable with time zone, missed and overlap policy, rule or fixed targets, per-firing authorization and approval, standing protected environment confirmation, one firing per scheduled time. No code or behavior changes.
- **Checks run:** `go test ./docs/...` (the packages have no test files) and `make fmt` (no changes). Not run: code tests, lint, security checks, benchmarks.

## 2026-12-03 — Opt-in bounded retry for attached runs (Phase 31.5)

- **Added (ADR-072 §3):** `run.retry` (`maxAttempts` 2..5, `backoffSeconds` 1..300, doubling, capped at 300 s), refused with `detach`. Retried: refused or failed connection, connector capacity, timeout, non-zero exit. Cancellation, Host snapshot, Access Profile (pinned and current), execution policy and the Operation deadline stop further attempts. Targets record `attempts` (migration 000009). CLI `run --retry N [--retry-backoff DURATION]`, a warning when the server does not echo `retry`, and the approver sees it. Unmarked runs still execute once.
- **Choices not fixed by the ADR:** `--retry N` counts all attempts; default backoff 5 s; `--retry-failed` drops `retry`; a refusal before a further attempt keeps the last attempt's result.
- **Docs:** OpenAPI files, `docs/api/README.md`, `docs/cli/`, `docs/operations.md` (upgrade every replica; slots stay busy while waiting), `docs/SECURITY.md`, ADR-072.
- **Not included:** retry for detached and capability runs; per-attempt output.
- **Checks run (macOS):** `make fmt tidy-check vet build lint vuln smoke` and `make test-ha` pass; `go test -race -count=1 ./...` with PostgreSQL 16 required, one failure: `TestRestoreExercise` (local `pg_dump` is 15); `./internal/store/...` passes with `-race` against PostgreSQL 15. Not run: CI, e2e, fuzz, benchmarks, a retry against a real SSH host (the smoke script does not use `--retry`).

## 2026-12-03 — Mask the target's credential in run output (Phase 31.4)

- **Added (ADR-072 §2, AUDIT S-04):** the target's SSH password or private key (exact, base64 and key lines) is replaced with `*` before storage, in attached results, detached progress and results, and the SSH fact reply. Detached polls re-read and hold back the length of the longest form; bytes next to a capture cap or a skipped part are dropped; an unresolved credential stores nothing.
- **Behavior changes:** live detached output lags by those bytes; a lost or unreachable target never gets them. An attached run that fails mid-stream returns no partial output from the connector (none was stored before either).
- **Added limit (not in the ADR as accepted):** a form longer than 12 KiB means no output of that target is stored.
- **Docs:** `docs/SECURITY.md` (what is and is not masked), `docs/api/README.md`, ADR-072 status.
- **Not yet:** retry (31.5). Output stored before the upgrade is not rewritten.
- **Checks run (macOS):** `make lint fmt-check vet build tidy-check` pass; `go test -race -count=1 ./internal/... ./pkg/... ./docs/...` with PostgreSQL 16 required, one failure: `TestRestoreExercise/postgres` (local `pg_dump` 15 cannot dump a 16 server; not re-run on 15; store code unchanged). Not run: CI, `make vuln smoke`, e2e, HA, RabbitMQ, fuzz, benchmarks.

## 2026-12-03 — Idempotency key on submissions (Phase 31.3)

- **Added (ADR-072 §1):** `Idempotency-Key` header on operation submit; a repeat returns the first Operation, a different request is 409 `idempotency_key_reused`. Keys are scoped to workspace and user; the request is stored sealed (covered by key rewrap). Migration 000008. CLI `run --idempotency-key`, which warns when the server does not echo the key.
- **Docs:** regenerated OpenAPI files, `docs/api/README.md`, `docs/cli/`, `docs/SECURITY.md`, `docs/operations.md` (upgrade every replica first), ADR-072 status.
- **Not yet:** masking and retry (31.4, 31.5). `--retry-failed` sends no key.
- **Checks run (macOS):** `make fmt-check tidy-check vet build lint api-docs` pass; `go test -race -count=1 ./internal/... ./pkg/... ./docs/...` with PostgreSQL 16 required, one failure: `TestRestoreExercise/postgres` (local `pg_dump` is 15; `go test -race ./internal/store/...` passes against PostgreSQL 15). Not run: CI, `make vuln smoke`, e2e, HA, RabbitMQ, fuzz, benchmarks.

## 2026-12-03 — Accept ADR-072 (Phase 31.2)

- The owner accepted the run safety design as proposed; status updated in the ADR and its index. No code or behavior changes: implementation is planned in 31.3–31.5.
- **Checks run:** `go test ./docs/...` (the packages have no test files). Not run: code tests, lint, security checks, benchmarks.

## 2026-12-03 — Proposed run safety design (Phase 31.1)

- **Added:** `docs/adr/ADR-072-run-idempotency-masking-and-retry.md` (Proposed) and its index row: idempotency keys on submit, masking of the target's own credential in output, and opt-in bounded retry for attached runs.
- **Planned only:** no code or behavior changes; the owner accepts or amends the design first (31.2).
- **Checks run:** `go test ./docs/...` (the packages have no test files). Not run: code tests, lint, security checks, benchmarks.

## 2026-12-03 — CLI host groups and `run --group` (Phase 30.5)

- **Added (ADR-071 §3, §4):** `hosts groups` (list, show, create, update, delete; `--tagged`, `--include`), `hosts --group`, `run --group` (repeatable, optionally narrowed by tags in `--on`), completion of group names. The CLI refuses a preview that does not echo the groups or has no `targetsHash`, reads a group before filtering the Host list, and refuses empty values and `--group` with Host names or `all`. The active env stays in the rule's selector.
- **Tests:** CLI, target rule, output schema goldens, fake older server; `scripts/smoke.sh` now creates, nests, lists, previews, runs and deletes groups against a real monolith.
- **Docs:** `docs/cli/` (commands, user guide, spec 02), `docs/operations.md` (upgrade every replica first), `docs/product-vision.md`, ADR-071 status.
- **ADR-071 Consequences checked:** OR by including several groups: covered (API and `--include`). Migration 000007, API and optional rule field: covered; a client that skips the §3 checks can still run too widely against an older server: stated in `docs/api/README.md`. Resolution cost: bounded at 20 selectors and measured (`docs/operations.md`); facts and package selectors in groups not benchmarked (limit). Operations record Host IDs, not groups: limit stated in `docs/operations.md`. Scheduled runs: not covered (B9).
- **Known limit:** with mixed replicas, a group-filtered Host list answered by an older replica shows every Host (read-only).
- **Checks run (passed):** `make fmt tidy-check vet build lint vuln smoke`; `go test -race -count=1 ./...` with PostgreSQL 16, RabbitMQ 4.1 and e2e required, except `TestRestoreExercise/postgres` (local `pg_dump` 15 cannot dump a 16 server), covered by `go test -race ./internal/store/` on PostgreSQL 15; `make test-ha`; `shellcheck scripts/smoke.sh`.
- **Not run or not clean:** fuzz targets, benchmarks. `make shellcheck` (not part of CI) fails on `scripts/dev/setup-local.sh` (SC1128, unchanged here).

## 2026-12-03 — Resolve host groups in preview, run and Host list (Phase 30.4)

- **Added (ADR-071 §2, §3, §7):** `targets.groups` on preview and submit (union of member selectors, narrowed by `selector`, plus `include`, minus `exclude`), the `groups` echo in the preview, and a `group` filter on the Host list. Unknown group, `groups` with `all`, a stored cycle, an exceeded bound, or a facts/package selector the server cannot evaluate are errors.
- **Changed:** one package read now accepts the names of every reached selector (420, was 20).
- **Docs:** regenerated OpenAPI files, `docs/api/README.md` (what clients sending `groups` must do), `docs/SECURITY.md` (residual risks), `docs/operations.md` (cost with 20 selectors), ADR-071 status.
- **Not yet:** no CLI, so its older-server checks do not exist (30.5). Operations record Host IDs only. Facts and package selectors inside groups are not benchmarked.
- **Checks run (macOS):** `make fmt vet lint tidy-check api-docs` pass; `go test -race -count=1 ./internal/... ./docs/...` with PostgreSQL 16 required, one failure: `TestRestoreExercise` (local `pg_dump` is 15; `internal/store/...` passes against PostgreSQL 15). `BenchmarkGroupSelectors` on SQLite and PostgreSQL 16. Not run: CI, `make vuln smoke`, e2e, HA, RabbitMQ, fuzz.

## 2026-12-03 — Host Groups API (Phase 30.3)

- **Added (ADR-071 §1, §5–§7):** Host Groups with `/api/v1/managed/groups` (create, list, get by ID or name, replace and delete with a revision), `inventory:read`/`inventory:write`, audit events `host_group.*` in the same transaction, name, selector, include, count, depth and reach bounds, and cycle refusal with writes serialized per workspace.
- **Migration 000007** (`host_groups`, `host_group_includes`): older builds refuse an upgraded database.
- **Docs:** regenerated OpenAPI files, `docs/SECURITY.md`, `docs/architecture.md`, ADR-071 status.
- **Not yet:** rules and the Host list do not resolve groups (30.4); no CLI (30.5); no outbox events (none planned).
- **Checks run (macOS):** `make fmt vet lint tidy-check vuln api-docs` pass; `go test -race -count=1 ./...` with PostgreSQL 16 required. Its two failures were five missing authorization-matrix entries (added; `internal/bootstrap` rerun passes) and `TestRestoreExercise` (local `pg_dump` is 15; `internal/store/...` passes against PostgreSQL 15). Cycle race test 20 times on SQLite and PostgreSQL 16. Not run: CI, e2e or HA targets beyond `go test ./...` defaults, RabbitMQ, fuzz.

## 2026-12-03 — Accept ADR-071 (Phase 30.2)

- **Decision:** the owner accepted the named host groups design as proposed; status updated in the ADR and its index. Nothing is implemented yet.
- **Checks:** `go test ./docs/...` (no test files) and `make fmt`. Docs only.

## 2026-12-03 — Propose named host groups design (Phase 30.1)

- **Proposed, not implemented:** `docs/adr/ADR-071-named-host-groups.md` and its index row: saved selectors with included groups, union membership, a `groups` field on target rules, `run --group`, cycle, delete and size rules, and a guard against older servers ignoring `groups`.
- **Checks:** `go test ./docs/...` (no test files) and `make fmt`. Docs only; no other tests, security checks or CI.

## 2026-12-03 — Merge `origin/main` into `ai/p29-more-facts` (Phase 29.7, local part)

- **Merged:** `origin/main` 65b7c7f (#47–#50, release 0.2.2). It brings the SSH cancellation fix, the client-certificate stream test fix and the release files; the branch already had the rest of #47.
- **Conflicts:** caused by the #47 squash; resolved with the Phase 27 tip (5e334cc) as the merge base. Only this file needed a manual resolution.
- **Checks run (macOS, Go 1.27.4):** `make fmt tidy-check vet build lint vuln smoke test-ha` pass; `go test -race ./...` with PostgreSQL 16, RabbitMQ and e2e required (only `TestRestoreExercise` failed: local `pg_dump` is 15; it passes against PostgreSQL 15). Not run: CI, fuzz, container images.
- **Not done:** push, PR and merge to `main`.

## 2026-12-03 — Report SSH cancellation as cancellation

- **Fixed (`pkg/sshclient`):** cancelling a call closes the connection from another goroutine. If that happened before the handshake deadline was set or cleared, or before the session was opened, the caller got "use of closed network connection" or EOF instead of the context error. This failed `main` CI after the 0.2.1 release (`cancellation interrupts a handshake in progress`).
- **Tests:** `cancel_test.go` forces each of the three interleavings for `TestConnection` and `ExecuteRemoteCommandDetailed`; all six cases failed before the fix.
- **Checks run (macOS, Go 1.27.4):** `go vet` and `golangci-lint` on the package; `go test -race -count=50 -cpu=1,2 ./pkg/sshclient`; the cancellation tests at `-count=1000 -cpu=1,2`; `go test -race -count=1 ./...`. All pass. An earlier `-count=100 -cpu=1,2,4` run hit its own 9-minute timeout. Not run: Linux, PostgreSQL, RabbitMQ, e2e, HA, `make vuln`, CI.

## 2026-12-03 — Fix flaky agent client-certificate stream test

- **Fixed (test only):** `TestClientCertificate` failed the same CI run (`Commands = DeadlineExceeded, want OK`). Its helper bounded the stream with a context deadline, which gRPC also sends to the server. The server could end the stream before the client's `ctx.Err()` was set, so an open stream looked failed. The helper now cancels locally. Assertions and server behaviour are unchanged.
- **Evidence:** a temporary probe whose local deadline timer never fires got `DeadlineExceeded` from the server with `ctx.Err() == nil` in 3 of 3 runs. The CI failure itself was not reproduced with the real test.
- **Checks run (macOS, Go 1.27.4):** `go vet` and `golangci-lint` on `internal/transport/...`; the package at `-race -count=20 -cpu=1,2`; `TestClientCertificate` at `-race -count=100 -cpu=1,2`; `go test -race -count=1 ./...`. All pass. An earlier `-count=200 -cpu=1,2,4` run hit the 10-minute default timeout. Not run: Linux, PostgreSQL, RabbitMQ, e2e, HA, `make vuln`, CI.

## 2026-12-03 — Package selectors (Phase 29.6)

- **Behavior added (ADR-070 §3):** `facts.package.<name>`, `=`/`in`, `!=`/`notin` and `!` select agent hosts in list, preview and run. Negations need a complete inventory; a missing or truncated one never matches them. Only the named packages are read.
- **Previously:** these keys were refused as unknown facts. No migration, API shape or dependency change.
- **Limitations:** no version ordering; SSH hosts have no inventory; a misspelled name is not an error.
- **Docs:** operations (with selector cost), CLI, security, product-vision status, ADR-070 status.
- **Checks:** `make fmt tidy-check vet lint vuln`; `go test -race ./...` with PostgreSQL 16 required (only `TestRestoreExercise` failed: local `pg_dump` is 15); store packages on PostgreSQL 15 (pass); `BenchmarkPackageSelectors` on SQLite and PostgreSQL 16; `test/e2e` as required with the sibling agent checkout (RabbitMQ scenario skipped); `make test-ha` (pass). All with `GOWORK=off`, on macOS. Not run: RabbitMQ, other benchmarks, fuzz, CI.

## 2026-12-02 — Agent host package inventory (Phase 29.5)

- **Behavior added (ADR-070):** a successful `system.packages` result is validated and stored as the host's latest inventory (replaced whole, no history, removed with the host). New `GET /api/v1/managed/hosts/{id}/packages` (host-read permission) and `hosts packages NAME`. `system.packages` is exempt from the run approval target count.
- **Refresh:** new `MACHINARCHY_PACKAGES_REFRESH_INTERVAL` (min `6h`; unset = off), agent hosts that offer the capability only, audit source `packages-refresh`.
- **Release note needed:** migration 000006 (two tables and `operations.capability`); older builds refuse an upgraded database.
- **Limits found:** run output keeps only the first 64 KiB of a larger inventory (the stored inventory is whole). The agent's default output limit is 64 KiB, so hosts with more than about 750 packages report a truncated list unless it is raised.
- **Not implemented:** package selectors (29.6); SSH hosts. `rpm` was not tried, nor the agent's systemd sandbox.
- **Docs:** operations, CLI, security, architecture, product-vision status, OpenAPI, `.env.example`, ADR-069 and ADR-070 notes.
- **Checks run:** `go vet ./...`, `go test -race ./...` (SQLite; existing expectations (migration count, route and command lists, OpenAPI) failed first, were updated, and passed on rerun), PostgreSQL 16 for bootstrap, transport, operationworker, service, controlmanager, hostaccess and store packages (`TestRestoreExercise` fails there: local `pg_dump` is 15), store packages on PostgreSQL 15 (pass), `test/e2e` as required on macOS (inventory collection fails there, nothing stored) and in a Linux container with 4205 packages and the agent limit at 200 KiB (2412 stored, truncated), with the sibling agent checkout; `make lint`, `make vuln`, `make fmt`, `make tidy-check`. All with `GOWORK=off`. Not run: `test/ha`, RabbitMQ end-to-end, benchmarks, CI.

## 2026-12-02 — Custom facts (Phase 29.4)

- **Behavior added (ADR-070):** custom facts from `/etc/machinarchy/facts.d` are validated, stored, shown (API, `hosts show`) and selectable as `facts.custom.<key>`, from agent hosts (protocol `v0.1.2`) and SSH hosts. `customTruncated` reports input that was left out. The controller rejects a whole facts report that breaks a bound.
- **Selectors:** values now accept `+` and `~`, which were parse errors before.
- **SSH collector:** reads the files as data with the trust and size rules; its reply cap is 16 KiB (was 8). Invalid UTF-8 outside a fact line no longer rejects the reply.
- **Dependency:** `machinarchy-agent/protocol` v0.1.1 → v0.1.2. No migration.
- **Limitations:** no package inventory yet (29.5, 29.6). A misspelled custom key is not an error. SSH hosts have two bounds agents do not (400-byte lines, about 12 KB of fact lines).
- **Docs:** operations, CLI, security, architecture, product-vision status, OpenAPI, ADR-070 status.
- **Checks run:** `go vet ./...`, `go test -race ./...` (SQLite), `test/e2e` as required with agent `ai/p29-more-facts`, PostgreSQL 16 for bootstrap, transport, operationworker, service and store packages (`TestRestoreExercise` could not run: local `pg_dump` is 15), store packages on PostgreSQL 15 (pass), the collector script in Debian and Alpine containers, `make lint`, `make vuln`, `make fmt`, `make tidy-check`, `shellcheck` on the collector. All with `GOWORK=off`. `make shellcheck` fails on `scripts/dev/setup-local.sh`, which this change does not touch. Not run: `test/ha`, benchmarks, CI, a real agent reporting custom facts.

## 2026-12-02 — Document signed commits

- **Docs only:** `CONTRIBUTING.md` says every commit must be signed, how to set that up, and how to re-sign a Release Please pull request. No workflow change; release commits are still created unsigned.
- **Checks run:** none apply.

## 2026-12-02 — Accept ADR-070 (Phase 29.3, acceptance only)

- **Docs only:** the owner accepted ADR-070 as proposed.
- **Still open:** the agent-repository changes and the `protocol/v0.1.2` tag; nothing is implemented.
- **Checks run:** none apply to this status change.

## 2026-12-02 — Design for custom facts and package inventory (Phase 29.1)

- **Docs only:** ADR-070 (proposed) and its index row: root-owned static fact files, a separate `system.packages` capability, selector rules and the protocol changes the agent repository needs.
- **Not implemented:** no code, protocol or agent change. Waits for owner acceptance (29.3).
- **Checks run:** `go test ./docs/...` (no test files, so it checks nothing), `make fmt`. No other tests apply to a docs-only change.

## 2026-12-02 — Host fact history (Phase 29.2)

- **Behavior added:** each host keeps the changes of its reported facts (collection time, available bytes and list order ignored), at most 100 entries, written in the same transaction as the latest facts. Read with `GET /api/v1/managed/hosts/{id}/facts/history` (host-read permission).
- **Retention:** new `MACHINARCHY_FACTS_HISTORY_RETENTION` (min `24h`; unset = off) prunes older entries hourly and keeps each host's newest.
- **Release note needed:** migration 000005; older builds refuse an upgraded database.
- **Limitations:** no CLI command. History starts empty on upgrade. Churning interfaces or mounts use up entries. Done before 29.1 (package and custom facts) at the owner's request.
- **Docs:** operations, architecture, product-vision status, OpenAPI, `.env.example`.
- **Checks run:** `go build ./...`, `go vet ./...`, `go test -race ./...` (SQLite), store, bootstrap, transport and operationworker tests on PostgreSQL 15, `make lint`, `make vuln` pass. Not run: PostgreSQL 16, `test/e2e` as required, `test/ha`, benchmarks, CI.

## 2026-12-02 — One-command agent install (Phase 28.1)

- **Changed:** `hosts add --agent` and `hosts enroll` print one command that downloads the agent release's `install.sh` and enrols the host; new `--agent-url` sets the gateway address in the install blob (default: the CLI's server URL, which is wrong when the gRPC gateway listens elsewhere).
- **Fixed:** the blob set `MACHINARCHY_AGENT_NAME`, which the agent refuses to start with. The test that required it now forbids it.
- **Docs:** operations (supported hosts: systemd Linux amd64/arm64, no distribution tested), CLI commands.
- **Agent repository (branch `ai/p28-install-sh`, not pushed):** `install.sh` landed; it drops the name from older blobs, and a deleted enrolment token file no longer stops the agent from starting.
- **Limitations:** no agent release publishes `install.sh` yet, so the printed command fails until one does; release this change after that. The command runs the script as root trusting HTTPS and the agent repository.
- **Checks run:** `go build ./...`, `go vet ./...`, `go test ./...` (SQLite), `go test -race ./internal/cli/...`, `make lint`, `test/e2e` against the agent branch; container run of the printed command through to a `ready` host (Ubuntu 24.04; `systemctl`, `sudo` and download stubbed; plaintext gateway). Not run: PostgreSQL, full race suite, `test/ha`, `make vuln`, a real systemd host, CI.

## 2026-12-02 — Host binding epochs for agent commands (Phase 27.5)

- **Behavior changed (security, ADR-069 section 2):** each capability command records the host binding it was issued under. A result after a rebind, same-key re-enrolment or revocation is acknowledged but refused: target `Interrupted`/`stale_assignment`, no output or facts. The check, the facts and the target are written in one transaction. An unpublished request for a superseded binding is not sent (`assignment_superseded`).
- **Release note needed:** migration 000004; older builds refuse an upgraded database.
- **Limitations:** an already published command can still run on a replaced machine until it expires. Commands written before the upgrade are not checked. A publish that succeeded but was never recorded can be reported `assignment_superseded` if the host is rebound before the retry. No protocol or agent change.
- **Tests:** stale-result, superseded-request and restart cases in `internal/operationworker`; binding check and rebind race in the store contract.
- **Docs:** operations, SECURITY, ADR-050/057/069, ADR index.
- **Checks run:** `go build ./...`, `go vet ./...`, `go test -race ./...`, `golangci-lint run ./...` (includes gosec), `make vuln`, store tests on PostgreSQL 15, `test/e2e` with `MACHINARCHY_E2E_REQUIRED=1` and `make test-ha` (sibling agent d6cbab3) pass. The first full race run failed `TestSupersededRequestIsNotPublished` (a race in the test, fixed; `internal/operationworker` then passed again). On PostgreSQL 16 `TestRestoreExercise` fails because local `pg_dump` is 15. No benchmarks; no CI.

## 2026-12-02 — Verify a certificate-presenting agent (Phase 27.4)

- **Tests:** `TestRealAgentBinaryAgainstGateway` now also runs over TLS with client certificates `optional` and `required`.
- **Checks run:** agent built from branch `ai/p27-agent-client-cert` (unreleased, unmerged): plaintext, `optional`, `required` pass, and `test/e2e` passes. Agent built from its `main` (add38ad): plaintext and `optional` pass; `required` fails to enrol, as expected. `go test -race ./internal/...`, `go vet` and `golangci-lint` on the changed package pass. PostgreSQL not rerun (test-only change).
- **Unchanged limitation:** no released agent presents a certificate, so keep the default `optional`.

## 2026-12-02 — Agent client certificates on the gRPC listener (Phase 27.4, controller side)

- **Behavior added (security, ADR-069 section 1):** the listener requests a TLS client certificate. A presented certificate must hold the key of the agent the signed message names, on `Register`, `Renew`, `SendResult` and `Commands`. New `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` = `optional` (default) or `required`; `required` needs the listener's TLS certificate. TLS now terminates in the gRPC server.
- **Visibility:** `clientCertificate` in `GET /api/v1/agents`; metric `machinarchy_agent_gateway_client_certificates_total`. Migration 000003 (older builds refuse an upgraded database).
- **Not enforced by default; not implemented:** no released agent presents a certificate yet (agent repository, 27.2), so `required` would lock agents out. The setting does not cover the NATS agent subjects the controller still serves. Binding epochs: 27.5. The CLI has no agent list, so no CLI field was added.
- **Docs:** operations, SECURITY (also the stale "capability runs are not held" from 27.3), ADR-050/059/069, `.env.example`, swagger.
- **Checks run:** `go build ./...`, `go vet ./internal/... ./test/...`, `go test -race ./internal/... ./docs/...`, `golangci-lint run ./internal/...`, store tests on PostgreSQL 15, `test/e2e` and `TestRealAgentBinaryAgainstGateway` with the sibling agent at add38ad (no client certificate, optional mode): all pass. A real agent under `required` was **not** tested: no agent presents a certificate yet. PostgreSQL 16 and HA not run.

## 2026-12-02 — Hold capability runs for approval (Phase 27.3)

- **Behavior changed (security, ADR-069 section 3):** user-submitted capability runs now follow the approval policy. `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS` covers every capability except `runtime.info`, `system.facts` and `service.status`; an exact name in `MACHINARCHY_RUN_APPROVAL_PROGRAMS` holds any capability. Permissions, self-approval, expiry and audit are unchanged. The fact refresh is never held; with the policy unset nothing changes.
- **Release note needed:** installs that already set `MIN_TARGETS` start holding large `service.control` runs; automation gets `PendingApproval` (CLI exit 10).
- **CLI:** the approval prompt now shows a capability's input, so the approver sees what would be done.
- **Docs:** `docs/operations.md`, `docs/cli/commands.md`, ADR-066 and ADR-069 status.
- **Not implemented:** mutual TLS and binding epochs (27.4, 27.5).
- **Checks run:** `go build ./...`, `go vet ./internal/...`, `go test -race ./internal/...`, `golangci-lint run ./internal/...`, and `scripts/db/test-postgres.sh` on PostgreSQL 15: all pass. On the default PostgreSQL 16 image the only failure seen was `TestRestoreExercise`: local `pg_dump` 15.1 cannot dump a 16 server. e2e and HA not run.

## 2026-12-02 — Accept ADR-069 (Phase 27.2)

- **Decision (owner):** ADR-069 accepted as proposed; status updated in the ADR and `docs/adr/README.md`. This closes the design question left open in the 27.1 entry.
- **Not implemented:** controller work (27.3 to 27.5) and the agent's client certificate (agent repository).
- **Open:** whether `required` later becomes the production default.
- **Checks run:** `go test ./docs/... ./internal/cli/...`.

## 2026-12-02 — Propose agent hardening design (Phase 27.1)

- **Design only, nothing implemented:** new `docs/adr/ADR-069-*.md` (status Proposed) and its row in `docs/adr/README.md`.
- **Proposed:** mutual TLS using the agent's existing identity key (no CA, no protocol change); refuse results from a superseded host binding; hold non-read-only capability runs under the ADR-066 policy.
- **Open for the owner:** the design departs from the "short-lived identities" wording of ADR-050/039; the CA alternative is described in the ADR.
- **Checks run:** `go test ./docs/... ./internal/cli/...`. No other checks: documentation only.

## 2026-12-02 — Fix stale security, roadmap and operations docs (Phase 21.3)

- **Docs only.** Each changed claim was checked against code or the agent repository (read only).
- **`docs/SECURITY.md`:** invitations, member removal, audit trail/export and the outbox exist; runs execute in the Control Manager or monolith (the API still dials SSH for host checks); output is encrypted at rest with opt-in retention; approval is opt-in; PostgreSQL contract tests run in CI; legacy job and metrics wording removed.
- **`docs/ROADMAP.md`:** SSH capacity limit scope, PostgreSQL and denial-path status, benchmark status, host-key and Operation wording, sync date.
- **`docs/operations.md`:** agents use only the gRPC service (the agent removed NATS, agent 4fdbc7e); gateway on-switch and rejected legacy variable names corrected; deployment profiles updated.
- **Known limitation (code, unchanged):** the controller still serves the NATS agent subjects, can issue per-agent NATS JWTs and requires the NATS account settings in production, although released agents do not use NATS.
- **Not reviewed:** other documents, and the `docs/operations.md` sections these items did not touch.

## 2026-12-02 — Collect facts from SSH hosts (Phase 26.2)

- **Behavior added:** `system.facts` runs now target SSH hosts too. The Operation worker sends a fixed read-only POSIX sh script and stores OS, name, version, kernel, architecture (named as agents name it) and CPU count, so `facts.` selectors match SSH and agent hosts together. Other capabilities still need an agent host.
- **Security (owner decisions):** works with command execution disabled; the script takes no input (a non-empty input is refused); host-key, credential-authorizer, network-policy and snapshot checks are those of `run`; the reply is bounded, strictly parsed, validated and never logged. ADR-057 amended; spec in the local plan.
- **Refresh:** new `MACHINARCHY_FACTS_REFRESH_SSH` (default `false`) adds SSH hosts to the fact refresh, with or without the agent gateway. Without it nothing changes for existing installs.
- **Limits:** no memory, disks or interfaces from SSH hosts; hosts need a POSIX shell; collection keeps the target `Pending` until done; not benchmarked, and no fleet-wide SSH admission limit (16 hosts at once per run).
- **Compatibility:** no schema, API shape or protocol change. A mixed-version deployment fails SSH `system.facts` targets on old workers as `not_an_agent_host`.
- **Affected:** `internal/hostaccess` (new `collector`), `internal/operationworker`, `internal/controlmanager`, `internal/service`, `internal/store`, `internal/config`, `internal/bootstrap`, `.env.example`, `docs`.
- **Checks run:** `make fmt`, `tidy-check`, `fmt-check`, `vet`, `build`, `lint`, `vuln`, `coverage`, `smoke`, `fuzz FUZZTIME=15s` and `test-ha`; `go test -race ./...`; store tests on PostgreSQL 15; `test/e2e` with the sibling agent checkout: pass. `TestRestoreExercise` failed on the PostgreSQL 16 image only because the local `pg_dump` is 15. Not run: store tests on PostgreSQL 16, CI, benchmarks, real SSH hosts.

## 2026-12-02 — Run fewer duplicate CI jobs

- **CI changed:** the `ha` job now runs only on pushes (`main`, `beta`, `alpha`). It took about 10 minutes on every pull request.
- **Release runs:** `verify`, `security` and `images` (which needs `verify`) now skip Release Please pull requests from this repository, and `ha` also skips the release commit. Full checks still run on the merge and gate publishing.
- **Trade-off:** a failover regression is now found after merge, and `ha` does not gate releases. Run `make test-ha` before merging risky changes.
- **Affected:** `.github/workflows/ci.yml`, `.github/WORKFLOWS.md`, `CONTRIBUTING.md`.
- **Checks run:** the workflow parses as YAML and no job `needs` `ha`: pass. Not run: `actionlint` (not installed), CI.

## 2026-12-02 — Fix a flaky gRPC stream-limit test

- **Fixed (test only):** `TestLimits/concurrent streams are bounded...` failed in CI with `second agent's stream = timeout`. Opening a stream does not wait for the server to admit it, so by the code the second agent could take the only slot first. The test now has the first stream receive and acknowledge a command before opening the second. No product code changed.
- **Affected:** `internal/transport/grpcserver/server_test.go`.
- **Checks run:** `go test -race -count=1000 -run TestLimits/concurrent` and `go test -race -count=5` on the package: pass. The failure did not reproduce locally in 1000 runs before the change either, so the cause is inferred from the code.

## 2026-12-02 — Fix a flaky HA detached-run scenario

- **Fixed (test only):** `TestHighAvailability/kill a Control Manager mid-Operation/detached SSH run` timed out in CI waiting to see a `detached-host` lease. A poller holds that lease only while one status session runs, and the test sampled every 250ms. It now samples every 5ms. No product code changed.
- **Affected:** `test/ha`.
- **Checks run:** `gofmt -l test`, `go vet ./test/ha/`: pass. The detached scenario passed 3 consecutive local runs; a 4th was cut off by the 9m test timeout. Not finished when committed: full `make test-ha`. Not run: other suites, lint.

## 2026-12-02 — Target hosts by facts (Phase 26.1)

- **Behavior added:** host list, target preview and run selectors accept `facts.os`, `facts.os_name`, `facts.os_version`, `facts.kernel`, `facts.arch` and `facts.cpus` (case-insensitive). A host without the value matches neither equality nor `!=`/`notin`; only `!facts.<name>` selects it. Unknown `facts.` keys are rejected.
- **Compatibility:** new label keys starting with `facts.` are refused. Existing ones are kept and stay writable, but selectors now read such a key as a fact, so they can no longer be selected by that label. No schema or API shape change.
- **Limits:** agent hosts only (SSH collector is step 26.2); disks, interfaces and memory are not selectable; no maximum fact age; facts are host-reported (see `docs/SECURITY.md`); not benchmarked.
- **Affected:** `internal/domain`, `internal/service`, `internal/store`, HTTP handler tests, `docs`.
- **Checks run:** `make fmt`, `fmt-check`, `vet`, `lint`, `build`, `smoke`, `test-race`, `coverage` (65.0%; both test runs include `./test/e2e`), `FuzzParseSelector` for 20s, `scripts/db/test-postgres.sh` with `postgres:15-alpine`: pass. Not run: PostgreSQL 16, `make test-ha`, `govulncheck` (no dependency change), benchmarks, CI.

## 2026-12-02 — Store and show disks and network interfaces (Phase 25.6)

- **Dependency:** agent protocol module `v0.1.0` → `v0.1.1` (adds `disks` and `interfaces` to `SystemFacts`; `ProtocolVersion` unchanged).
- **Behavior changed:** facts of agent hosts now include mounted local disks and network interfaces, in `GET /api/v1/managed/hosts/{id}` and `hosts show` (`not reported` when absent). Output with more than 16 disks, 16 interfaces or 8 addresses per interface, an unnamed entry, control characters or an impossible capacity is rejected as a whole, like other bad facts.
- **Compatibility:** no migration (facts are stored as JSON). Older agents report neither list; an older controller ignores both.
- **Docs:** API spec regenerated (the generator also reordered the `resource.TargetState` enum), CLI, operations, architecture, product-vision status row, and the stale PostgreSQL statements in `docs/ROADMAP.md`.
- **Affected:** `go.mod`, `internal/domain/resource`, `internal/operationworker`, `internal/cli`, `internal/store` (contract test), `docs`.
- **Checks run:** `make fmt`, `fmt-check`, `vet`, `lint`, `build`, `smoke`, `test-race` (includes `./test/e2e`), `govulncheck ./...`, `scripts/db/test-postgres.sh` with `postgres:15-alpine`: pass. With `postgres:16-alpine` only `TestRestoreExercise/postgres` failed (local `pg_dump` is 15.1). Compatibility: disk and interface output of the agent's Linux collectors (source matching `protocol/v0.1.1`, run in a container with the container check bypassed) passed controller ingest validation. Not run: `make test-ha`, CI, a registered real agent end to end for `system.facts`.

## 2026-12-02 — Fix a flaky Control Manager fan-out test

- **Fixed (test only):** `TestEngineFansOutAccessProfileNotificationToHosts` read the acknowledgement count as soon as the Host reconciled, but the dispatcher acknowledges after it queues, so it could see `0` and fail CI. The test now waits up to 2s for the acknowledgement. No product code changed.
- **Affected:** `internal/controlmanager/engine_test.go`.
- **Checks run:** `go test -race -count=500 -run TestEngineFansOutAccessProfileNotificationToHosts ./internal/controlmanager/`, `go test -race -count=20 ./internal/controlmanager/`, `go vet` and `gofmt -l` on the package: pass. Not run: `make coverage`, lint, other packages, CI.

## 2026-12-02 — Refresh agent-host facts automatically (Phase 25.4)

- **Behavior added:** with `MACHINARCHY_FACTS_REFRESH_INTERVAL` set (minimum `1h`; unset or `0` = off, the default), the Control Manager submits `system.facts` runs for managed agent hosts whose facts are missing or older than the interval: at most one run of 200 hosts per workspace per minute, at most one attempt per host per interval, none while an earlier refresh is unfinished.
- **Visible effects:** the runs appear in the run list with no creator; their audit event has no actor and the source `facts-refresh`. They are not gated by the execution-enabled setting or protected-environment confirmation, because they only read. Metrics `machinarchy_facts_refresh_*`.
- **Limits:** needs the agent gateway in the Control Manager process. Refresh runs are never deleted, so the run history grows with the fleet. SSH hosts, disks and interfaces are not covered.
- **No schema change:** stale hosts and earlier attempts come from existing tables.
- **Affected:** `internal/controlmanager`, `internal/config`, `internal/bootstrap`, `internal/domain/resource`, `internal/store/resources`, `.env.example`, `docs/operations.md`, `docs/architecture.md`.
- **Checks run:** `make fmt`, `make vet`, `make build`, `make smoke`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...` (includes `./test/e2e`; the added `internal/bootstrap` test ran separately afterwards), `go test ./test/e2e/`, `scripts/db/test-postgres.sh` with `postgres:15-alpine`: pass. With `postgres:16-alpine` only `TestRestoreExercise/postgres` failed (local `pg_dump` is 15.1). Not run: `make test-ha`, CI, a run against a real agent, a process started with both the interval and the agent gateway.

## 2026-12-02 — Show host facts in the API and CLI (Phase 25.2)

- **Behavior changed:** `GET /api/v1/managed/hosts/{id}` now returns `facts` with the collection time, `null` when none are stored, with the same permission and workspace scope as before. `hosts show` prints them (or `none reported`), and its `-o json|yaml` has the `facts` key. The host list is unchanged.
- **Not done:** nothing refreshes facts (25.3-25.4); disks and interfaces are not reported (25.5-25.6).
- **Affected:** `internal/service`, `internal/transport/http/v1/managedresource`, `internal/cli` (`api`, `commands`, `hosts-show` schema golden), `docs/api` (regenerated, which also reordered the `resource.TargetState` enum), `docs/cli/commands.md`.
- **Checks run:** `make fmt`, `make vet`, `make build`, `make smoke`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...`, `go test ./test/e2e/`: pass. Not run: PostgreSQL contract suite (no store change), `make test-ha`, CI, a run against a real agent.

## 2026-12-02 — Store facts reported by agent hosts (Phase 25.1)

- **Behavior changed:** a successful `system.facts` result is now stored on its host as the latest observed facts (OS platform, name and version, kernel, architecture, logical CPUs, memory, root filesystem, collection time). Older or repeated results are ignored. Output that is invalid, over 16 KiB, or dated more than 5 minutes ahead is logged and dropped; the result is still recorded. Facts change no Host spec, generation or revision, are not audited, and are deleted with the host.
- **Schema:** migration 2 adds `managed_host_facts` (SQLite and PostgreSQL), the first after the baseline. A baseline database upgrades in place; an older build refuses the upgraded database.
- **Not done:** no API or CLI shows the facts (25.2), nothing refreshes them automatically (25.3-25.4), and disks and interfaces are not reported by protocol v0.1.0 (25.5-25.6).
- **Affected:** `internal/domain/resource` (`facts.go`), `internal/store` (migrations, `resources/facts.go`), `internal/operationworker`, `docs/architecture.md`, `docs/operations.md`.
- **Checks run:** `make fmt`, `make vet`, `make build`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...`, `go test ./test/e2e/`, `scripts/db/test-postgres.sh` with `postgres:15-alpine`: pass. With `postgres:16-alpine` `TestRestoreExercise/postgres` failed because the local `pg_dump` is 15.1. Not run: `make smoke`, `make test-ha`, CI, a run against a real agent.

## 2026-12-02 — Fix a timing race in a control-manager test

- **Changed:** test only. `TestEngineUsesLatestStateForDuplicateAndOutOfOrderEventsAndResyncsMisses` counted outbox acknowledgments as soon as two reconciliations ran, which the startup scan alone can provide; it failed in CI run 46852860699 with 0 acknowledgments. It now waits for both. The engine is unchanged.
- **Checks run:** the failure reproduced with a temporary 200 ms delay in the fake outbox claim; `go test -race` of the test with that delay (after the fix), 200 repeats without it, `make coverage`, `golangci-lint run ./internal/controlmanager/...`. Not run: CI.

## 2026-12-02 — Document login/token audit events and target and manager guards (Phase 24.4)

- **Changed:** documentation only, for behavior from 24.1-24.3: residual risks in `docs/SECURITY.md` (plus a new SQLite control-manager section), status and risk rows in `docs/ROADMAP.md`, ADR-047 implementation note, ADR-015 and ADR-047 index rows, the single-node row in `docs/operations.md`, and two stale rows in `docs/product-vision.md`.
- **Not done:** other statements in `docs/SECURITY.md` that predate this phase were not re-audited.
- **Checks run:** `git diff --check` and a relative-link check of the changed files. Not run: code tests (docs-only), CI.

## 2026-12-02 — One control manager per SQLite file (Phase 24.3)

- **Behavior changed:** on SQLite, the control manager (standalone or in the monolith) now takes an exclusive advisory lock on `<database>.manager.lock` (mode 0600) and fails at startup if another process holds it (AUDIT A-11, ADR-047). A separate API process on the same file is not affected. The lock ends with the process; the lock file stays and needs no cleanup. PostgreSQL is unchanged (fenced leases).
- **Limitations:** guards one machine and managers that include this change; it does not make a network filesystem safe, and hard links to the database are not detected. Non-Unix builds refuse to run a manager on SQLite.
- **Affected:** `internal/store/sqlite` (`managerlock.go`, `managerlock_other.go`), `internal/bootstrap` (`runtime.go`, `managerlock_test.go`).
- **Not done:** `docs/SECURITY.md`, `docs/ROADMAP.md`, ADR-047 and its index row still describe the missing guard until step 24.4.
- **Checks run:** `make fmt`, `make vet`, `make build`, `make smoke`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...`, `go test ./test/e2e/`, `GOOS=linux go build ./...`: pass. The Go test covers two runtimes in one process; a manual run with two processes (monolith, then control manager) on one temporary database refused the second. Not run: PostgreSQL contract suite, `make test-ha`, CI, independent security review.

## 2026-12-02 — Reject denied targets at host registration and update (Phase 24.2)

- **Behavior changed:** create, batch import (including validate-only) and update of a managed host now refuse an endpoint the SSH target policy denies (400 `invalid_request`; per-item `invalid` in a batch). A refused update writes nothing, including an environment move. With the default policy every TCP port is denied, so `MACHINARCHY_SSH_ALLOWED_PORTS` must be set before a host with an endpoint can be registered. A stored host whose endpoint became denied must have it changed to be updated.
- **Scope:** IP literals and numeric ports only; hostnames are not resolved at save time and are still enforced at dial. Hosts on an agent Access Profile are exempt (never dialed).
- **Affected:** `pkg/netpolicy` (`CheckEndpoint`), `internal/service` (`managed_resources.go`, `managed_hosts_batch.go`), `internal/bootstrap/runtime.go`, `scripts/smoke.sh` (allows its loopback ports), `docs/cli/user-full-guide.md`.
- **Not done:** `docs/SECURITY.md`, `docs/ROADMAP.md` and ADR-047 still describe the old behavior until step 24.4.
- **Checks run:** `make fmt`, `make vet`, `make build`, `make smoke`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...`, `go test ./test/e2e/` (RabbitMQ case skipped): pass. Not run: PostgreSQL contract suite (no store change), `make test-ha`, CI, independent security review.

## 2026-12-02 — Audit token 401s (Phase 24.1, complete)

- **Implemented:** tokens refused with 401 are counted (`machinarchy_auth_token_rejected_total{reason}`). Ones tied to a workspace (validly signed but ended session; stored API token that is revoked, expired or refused) add an `auth.token_rejected` audit event with outcome `denied`, no actor, and no token or hash, at most one per API token (or per user for sessions) and reason per 15 minutes. Others are logged once per reason and client network per window, in a table that stops logging when full. Responses are unchanged. A refused API token now costs one extra lookup by hash, behind the API rate limiter.
- **Affected:** `internal/transport/http/middleware` (`auth.go`, `token_audit.go`; the window dedupe moved from `denial_audit.go` to `dedupe.go`), `internal/domain`, `internal/store/accounts`, wiring in `router.go` / `bootstrap/runtime.go`, `docs/operations.md`.
- **Known limitations:** session tokens past their signed expiry or signed with a dropped key are unattributable (reason `invalid`); a removed member's API tokens are deleted and report `api_token_unknown`; dedupe tables are per process. `docs/SECURITY.md` residual-risk updates remain step 24.4.
- **Checks run:** `go build ./...`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...`, `scripts/db/test-postgres.sh` with `postgres:15-alpine` (also covers the login-failure contract not run for the previous entry): pass. The default `postgres:16-alpine` run failed only `TestRestoreExercise/postgres` because the local `pg_dump` is 15.1. Not run: `make test-ha`, CI, an independent security review (self-review of the diff only).

## 2026-12-02 — Audit failed logins (Phase 24.1, partial)

- **Implemented:** `auth.login_failed` audit event (outcome `denied`; details `network`, `reason`) for the first failed login of an existing account per throttle window, so a guessing loop adds one event per account per window. Unknown accounts have no workspace chain: the first failure per name per window logs one `Warn` line with the client network only (no name, no password). Responses and timing are unchanged. Documented in `docs/operations.md`. Files: `internal/domain/audit.go`, `internal/store/accounts/login_throttle.go`, `internal/service/auth_service.go`, tests.
- **Not done (known limitation):** invalid/expired token 401s from the auth middleware are not audited or counted; follow-up needed. `docs/SECURITY.md` updates are step 24.4.
- **Checks run:** `go build ./...`, `go vet`, `go test -race ./...` (SQLite contract; PostgreSQL contract not run, no Docker DB in this run). Not run: separate security review.

## 2026-12-02 — Record `test/ha` CI evidence (Phase 23.3)

- **Changed:** documentation only. The `ha` job ("HA scenarios (PostgreSQL, NATS, two replicas)") ran green in CI run 46778385059 (PR #35, `ai/p23-ci-fix`), alongside build/race/e2e, govulncheck/fuzz and container-image jobs. This closes the A1 exit gap: `test/ha` is confirmed in CI. It runs on PostgreSQL only by design; SQLite has no HA topology. The job is still not in `orchestrate-release` `needs`.
- **Checks run:** `gh run view 46778385059` job conclusions. Not run: code tests (docs-only).

## 2026-12-02 — Fix invalid `secrets:` key in CI workflow

- **Changed:** removed the empty `secrets:` mapping left on `docker-production-delivery` in `.github/workflows/ci.yml` when `AGENT_REPO_TOKEN` was dropped (Phase 22.1). GitHub rejected the workflow file, so the `main` push run 46776738774 failed in 0 s with no jobs.
- **Checks run:** YAML parses. Not run: CI itself (needs push), `actionlint` (not installed).

## 2026-12-02 — Squash migrations 2-8 into the baseline; single branch for the PR

- **Changed:** `internal/store/migrations/{sqlite,postgres}/000001_baseline.up.sql` now contain the default environment row, `environments.protected`, `member_onboarding`, `audit_checkpoints` (with the checkpoint-aware delete guard), `audit_anchors`, `PendingApproval`, `operation_approvals` and `operation_targets.output_expired`; migrations 000002-000008 are deleted. The project is still in development, so no upgrade path is kept: a database that recorded versions 2-8 is refused with `ErrIncompatibleSchema` and must be recreated (existing behavior). `contract_test.go` now expects one applied migration. `docs/operations.md` states the new squash date. Stale "migration 000002" comments fixed.
- **Branch:** `ai/p23-ha-ci` work (23.3) cherry-picked onto `ai/p23-pg-baseline`, so one branch carries 21.1, 21.2, 22.1, 23.1, 23.3 and this change for one PR.
- **Checks run:** `go build`, `go vet` (touched packages), `go test -race -count=1 ./...` (incl. e2e and `test/ha` default run): pass; `scripts/db/test-postgres.sh` with `postgres:15-alpine`: pass. A later non-race `go test ./...` showed `TestLoginTimingDoesNotRevealAccounts` fail once under load (timing test); it passes when rerun alone.
- **Not run:** CI, `make test-ha` against the squashed schema, upgrade of an existing database (not supported by design).

## 2026-12-02 — Run `test/ha` in CI (Phase 23.3)

- **Changed:** `mk/checks.mk` adds `make test-ha` (`MACHINARCHY_HA=1 go test -v -timeout 40m ./test/ha/`); `.github/workflows/ci.yml` adds an `ha` job (both repos checked out, Docker PostgreSQL started by the harness). The job is not in `orchestrate-release` `needs`, so it does not gate releases yet. `test/ha` runs on PostgreSQL only by design (multi-replica); SQLite has no HA topology.
- **Checks run:** `make test-ha` locally (Docker, `../machinarchy-agent`): `TestHighAvailability` pass in 563 s, all 8 scenarios. CI YAML parses. The new job has not run in CI (branch not pushed), so the A1 exit check is not yet met.

## 2026-12-02 — 100-host benchmark on PostgreSQL (Phase 23.1)

- **Changed:** `test/bench/fleet_test.go` runs on PostgreSQL when `MACHINARCHY_TEST_POSTGRES_URL` is set (own schema per fleet, dropped afterwards); default stays SQLite. `docs/operations.md` records the numbers and environment in "100-host baseline on PostgreSQL" and updates the references that said SQLite only.
- **Result (PostgreSQL 16.16, Docker, local laptop, `-benchtime 30x`, two runs):** import p50 455-472 ms, list p50 3.6-3.8 ms, check p50 0.9-1.0 ms, operation on 100 targets p50 504-912 ms; no errors. SQLite 5-run comparison on the same machine in the doc.
- **Checks run:** `gofmt`, `go vet ./test/bench/`, benchmarks on both engines. Not run: full test suite, remote or managed PostgreSQL, fleets above 100 hosts. Benchmark only; no product behavior changed.

## 2026-12-02 — Protocol module as a tagged version (Phase 22.1)

- **Changed:** `go.mod` requires `machinarchy-agent/protocol v0.1.0` (existing tag, identical to the local `protocol/` tree) and drops the `../machinarchy-agent/protocol` `replace`; `go.sum` updated. `Dockerfile`, `mk/containers.mk` and `docker-compose.yml` no longer use the `agent-protocol` build context or `AGENT_SOURCE`. `ci.yml` drops the agent checkout from the `security` job and the unused `AGENT_REPO_TOKEN` pass-through; `release.yml` and `template-docker.yml` drop the agent checkout and token. `verify` (end-to-end test) and `images` (agent image) still check out the agent. New ADR-068 (accepted); docs updated (`README.md`, `.github/WORKFLOWS.md`, `docs/operations.md`, ADR index).
- **Local dev:** untracked `go work init . ../machinarchy-agent/protocol` (`go.work` is gitignored); `go build ./...` checked with it.
- **Checks run:** `GOWORK=off go build ./...`, `make tidy-check`, `go vet ./...`, `go test -race -count=1 ./...` (includes e2e against the sibling agent): pass; `make image-cli` built with no agent context; workflow YAML parses.
- **Not run:** CI on a pull request (workflow changes unverified remotely), `test/ha`, `make image-monolith`. Owner step 22.2 (tag): `protocol/v0.1.0` already exists in `machinarchy-agent`.

## 2026-12-02 — Record Phase 19.2 check evidence (Phase 21.2; docs only)

- **Changed:** brings the 19.2 entry from `ai/p19-config-leftovers` (3144477) to `main`, with CI evidence.
- **Checks run (19.2, local):** `go test -count=1 ./test/e2e/... ./test/ha/...`: pass. `scripts/db/test-postgres.sh` with `POSTGRES_IMAGE=postgres:15-alpine`: pass (store, management, resources, sqlite, sqlx). With the default `postgres:16-alpine`, only `TestRestoreExercise/postgres` failed locally because host `pg_dump` 15.1 refuses a 16.16 server (environment, not a regression).
- **CI evidence:** `main` run 46745316535 (#30) was green (race tests and e2e; PostgreSQL 16 required via `MACHINARCHY_REQUIRE_POSTGRES_TESTS`). Run 46748070775 (release #31) failed on a grpcserver flake, fixed by #32; runs 46756284570 and 46759286629 were green. `test/ha` in CI is not confirmed; it passed locally only.
- **Not run for this entry:** no tests (docs only).

## 2026-12-02 — Docs match the code (Phase 21.1)

- **Changed:** `docs/architecture.md` (agent is reached through the gRPC agent gateway, ADR-059/057), `docs/ROADMAP.md` (signup joins the shared workspace as reader; ADR-040 risk row says partially implemented via ADR-063; Phase 7 wording and the "placeholder agent" line), `docs/adr/README.md` (ADR-046 now Partially implemented: restore exercise and RPO/RTO exist, not measured at production size).
- **Not changed:** the stack-level `../README.md` (outside this repository; it names a separate `machinarchy-protocol` module, but the protocol lives in `machinarchy-agent/protocol`). Owner action.
- **Checks run:** none applicable (docs only); claims checked against `internal/store/accounts/accounts.go`, `docs/operations.md` and the ADRs.

## 2026-12-01 — Fix reconnect redelivery order in the agent gRPC stream (Phase 20.4)

- **Changed:** `internal/transport/grpcserver/server.go`: `admit` now returns the replaced stream's done channel and the new stream waits (bounded by `AckTimeout`) until the old handler has Nacked its unacknowledged command. Before, a fast reconnect could be handed the next command before the old one was requeued, so commands arrived out of order. This was the intermittent CI failure of `TestOfflineQueueIsDeliveredOnReconnectAndUnackedIsRedelivered` on the 0.1.0 release commit.
- **Checks run:** `go vet`, `go test -race -count=200 ./internal/transport/grpcserver -run Offline`, `go test -race ./internal/transport/grpcserver ./internal/agentgateway`: pass. The flake was not reproduced before the fix locally, so the 200-run pass is supporting, not proof. e2e, PostgreSQL, HA not run.

## 2026-12-01 — Fix RabbitMQ CI service: loopback_users

- **Changed:** `.github/workflows/ci.yml` sets `-rabbit loopback_users []` instead of `none`. With `none` the broker passes an atom where a list is expected, so the management API crashed (`lists:member(<<"guest">>, none)`) and every `PUT /api/vhosts/...` returned 500, failing `TestAgentEnrolsAndRunsCapabilitiesOnRabbitMQ` in CI.
- **Reverted:** the 5xx retry in `rabbitmqtest.go` (35ed846) was based on a wrong readiness theory and is removed.
- **Checks run:** reproduced locally with `rabbitmq:4.1-management-alpine`: `none` gives 500, `[]` gives 201 (vhost) and 204 (permissions). CI run not yet seen; e2e not run locally.

## 2026-12-01 — Merge main (0.0.5) into ai/p19-config-leftovers

- **Merged:** `origin/main` (release 0.0.5, squash of earlier phase work) with `-X ours` for conflicting hunks: main's squash predates this branch's later work, so the branch version was kept in 22 conflicting files. Only main's `CHANGELOG.md` and release manifest changes were taken.
- **Checks run:** `go build ./...`, `go vet ./...`, `go test -race ./...`: pass. e2e, PostgreSQL contract, `test/ha` not run.

## 2026-12-01 — Owner decisions on the architecture review (docs only; branch docs/product-vision)

- **Decided:** Option B accepted; CM first on Linux amd64/arm64; broker code kept as an optional `broker` delivery engine with `database` as default; no legacy API shapes; schema rebuilt freely during development.
- **Updated:** `docs/architecture-review-cm.md` (status, summary, Option B delivery port, R3/R5, ADR list, risks, §10 decisions, new §11 comparison with today and with Kubernetes); `docs/product-vision.md` (stage R accepted, R3/R5, D6, D8, A4).
- **Also:** six more Option B risks added to review §9 (coarse sudo privilege, devices that cannot run the executor, host-side visibility, engine starvation, `LISTEN/NOTIFY` with PgBouncer, JSON task inputs).
- **Also:** review F15 (SSH I/O inside the Host reconcile step, shared 4-worker queue); design and R2/R4 updated: per-controller queues and limits, no remote I/O in controllers (Host checks become dispatcher probes), per-class dispatcher slots, import and starvation tests.
- **Also:** executor upload risk in review §9 updated with measured sizes of the current agent build (12.7 MB raw, 5.0 MB gzip, 3.8 MB xz; `gzip`/`xz` on the existing `bin/machinarchy-agent`) and concrete mitigations.
- **Also:** ADR-067 marked Accepted (owner, 2026-12-01); product-vision status and ROADMAP pointer updated to match.
- **Checks run:** none (docs only).

## 2026-12-01 — Architecture review for the CM direction (docs only; branch docs/product-vision)

- **Why:** owner asked for a full architecture review and 2–3 target architectures for configuration management, choosing the best long-term option rather than the fastest.
- **Added:** `docs/architecture-review-cm.md`: strengths to keep; findings F1–F14 (two scheduling engines; operation worker with three executors; kind-specific Operation model, with approval applied to Run but not Capability; no SSH/agent parity while `runner.sh` already ships shell code to hosts; broker duplicating database durability; ADR-059 drift: per-agent NATS JWTs still issued and agent NATS subjects still served; Host-specific engine resync; Agent type living in the gateway; two audit trails; mixed time/JSON storage; one large managed service; 200-target cap; conflicting verification claims; minor layering). Options A (extend), B (one executor, task model, one engine, no broker; recommended), C (agent-first pull). Migration stage R1–R7 and ADR list. `docs/product-vision.md`: stage R added (conditional on accepting Option B); C1 links the review.
- **Checks run:** none (docs only; no Go toolchain on the review machine). Findings are from reading code, schema and ADRs; not verified by running tests.

## 2026-12-01 — Proposed product vision and CM direction (docs only; branch docs/product-vision)

- **Why:** a generic feature roadmap (stack `tmp/feature-roadmap.md`) proposed a configuration-management direction but ignored shipped work and conflicted with ADRs on brokers, HA and SSH/agent parity.
- **Added (proposals, nothing implemented):** `docs/product-vision.md` (baseline table of shipped/partial/missing capabilities, principles, decisions D1–D10, 44 small phases (A1–H8, plus E6+ item types) grouped in stages A–I, each with one exit check; an appendix maps all 128 checklist items and every section of the draft to a phase or to shipped work); `docs/adr/ADR-067-configuration-management-direction.md` (status Proposed); ADR index row; a pointer at the top of `docs/ROADMAP.md`.
- **Noted for Phase 0 (not fixed here):** doc contradictions in `architecture.md` (agent "not integrated"), `ROADMAP.md` (signup workspace, ADR-040 risk row, Phase 7), ADR index (ADR-046 status), stack README (protocol module location); stray branch `$`.
- **Checks run:** none (docs only; Go not available on the review machine). Link checker and `make fmt` not run.

## 2026-12-01 — Config leftovers: parse vs validate (19.1; branch ai/p19-config-leftovers)

- **Why:** audit anchor, run approval, run output retention and SSH target policy still mixed reading with rules in one loader (left out of 17.2).
- **Implemented:** `AuditAnchorConfig` gets `WithDefaults()` and `Validate(environment)`; `loadAuditAnchor` only reads. Run approval and run output retention split into `parseX` + `validateX`; `loadX` composes them. New `TestAuditAnchorConfigValidate`. Env names, defaults and error messages unchanged.
- **Deviations:** (1) `loadSSHTargetPolicy` unchanged: it only parses (CIDRs, ports), nothing separate to validate. (2) With several invalid settings at once, parse errors now come before rule errors, so a different one may be reported first (single-error cases identical). (3) Audit anchor: for the http sink the token file is read before the URL is checked.
- **Checks run:** `make fmt`, `go build ./...`, `go vet ./internal/config/...`, `golangci-lint run ./internal/config/...`, `go test -race ./...`: pass. e2e, PostgreSQL contract not run.

## 2026-12-01 — Re-sync ROADMAP status lines (18.1; branch ai/p18-roadmap-sync)

- **Why:** `docs/ROADMAP.md` (synced 2026-11-28) still called `test/ha` broken and listed benchmarks, output retention/export and the approval step as open.
- **Implemented (docs only):** Phase 4, 5 and 6 status lines and the sync date updated from ChangeLogAI entries for 13.2, 13.3, 14.1-14.5, 15.2, 15.5-15.7. Each claim traced to a changelog entry; code not re-read. `docs/architecture.md` has no config-package description, so it is unchanged.
- **Still open (stated in the docs):** failed-login audit for unknown users, real-host/PostgreSQL benchmarks, measured RPO/RTO.
- **Checks run:** `make fmt`. Link checker not run.

## 2026-12-01 — Config defaults and validation on each sub-struct (17.2; branch ai/p17-config-restructure)

- **Why:** `loadWithGetter` mixed reading, defaults and rules for every area. Owner direction 2026-11-28: each sub-struct owns its own, no behavior change.
- **Implemented:** `DatabaseConfig`, `HTTPConfig`, `BrokerConfig` (+ `NATSConfig`, `RabbitMQConfig`), `AgentGatewayConfig`, `MailConfig` and `BootstrapAdminConfig` each have a loader, `WithDefaults()` and `Validate(...)`. `loadWithGetter` composes them and runs the cross-field checks (environment-dependent rules take the `Environment`). Env names, defaults and error messages are unchanged; `validate_test.go` adds one `Validate` table test per sub-struct.
- **Deviations:** (1) when several settings in one area are invalid at once, parse errors now come before range/rule errors, so a different one of them may be reported first (single-error cases are identical). (2) `agentgateway_test.go` called the removed `loadAgentGRPC`; it now calls `readAgentGRPC` + `validateGRPC` (same assertion). (3) `HTTPConfig.Validate` judges values as given (0 is out of range); it is not defaulted first.
- **Checks run:** `make fmt`, `go build ./...`, `go vet`, `golangci-lint run ./internal/config/...`, `go test -race ./...` (all packages): pass. e2e, PostgreSQL contract, `test/ha` not run.

## 2026-12-01 — Split `internal/config` into domain files (17.1; branch ai/p17-config-restructure)

- **Why:** `config.go` had grown to 1264 lines. Owner direction 2026-11-28: one package, domain files. Phase 16 (decision only, needs measurement) was left pending; owner said "start", so 17.1 ran next.
- **Implemented:** pure move, no logic change: `config.go` (Config, Environment, Load*), `database.go`, `http.go`, `broker.go`, `agentgateway.go`, `mail.go`, `bootstrapadmin.go`, `sshpolicy.go`, `cli.go`, `parse.go`. `config_test.go` split to match (`*_test.go` per domain). Same 27 top-level tests, unchanged bodies. Declarations were moved by AST; imports fixed with goimports.
- **Not done / limits:** 17.2 (per-struct `WithDefaults`/`Validate`) not started.
- **Checks run:** `make fmt`, `go build ./...`, `go vet ./internal/config`, `go test -race ./internal/config/... ./internal/bootstrap/...`: pass. Full suite, e2e not run.

## 2026-12-01 — Server version in `machinarchy version` (15.7; branch ai/p15-workspace-cli-followups)

- **Why:** operators could not see which server release they talk to without a failed command. Owner approved 15.7 ("start"); no new API was needed, the public `GET /api/v1/version` already exists.
- **Implemented:** `machinarchy version --remote` adds `server:` and `api:` lines (and a `server` object in JSON/YAML). `api.HTTPClient.ServerVersion` reads the endpoint without a credential and sanitises the release string; the C-11 decode-failure explanation now reuses it. Plain `version` is unchanged: no network, no config file. Tests: `TestVersionRemote` (text, JSON, no credential sent, control characters stripped, failure without a server). `docs/cli/commands.md` updated.
- **Not done / limits:** `--remote` needs a saved server or `--server` and, because the shared client validates a token, a credential; it is opt-in rather than default so offline use keeps working. Clients other than the real HTTP one report an error.
- **Checks run:** `go vet`, `go test -race -count=1 ./internal/cli/...`, `golangci-lint run ./internal/cli/...`: pass. Full suite, e2e, PostgreSQL not run.

## 2026-12-01 — `-o name` output (15.6; branch ai/p15-workspace-cli-followups)

- **Why:** kubectl-style one-ID-per-line output for scripts. Checked overlap with `-q` first: they are the same behavior, so `-o name` is an alias, not a second implementation.
- **Implemented:** `-o name` / `MACHINARCHY_OUTPUT=name` is accepted; `Store.Quiet()` is true for `--quiet` or `-o name`, so every list that prints IDs under `-q` prints them under `-o name`. `ParseFormat("name")` returns the table format. `-o` help and the unsupported-format error now list `name`. Tests: config (`-o name` is quiet, `-o json` is not), `ParseFormat`, `tokens` and `hosts --status` (`-o name` equals `-q`). `docs/cli/commands.md` updated.
- **Not done / limits:** no new per-command ID support; commands that print no IDs under `-q` treat `-o name` the same (status output suppressed, no error). `-o name` is not checked against `MACHINARCHY_OUTPUT` values in docs other than `commands.md`.
- **Checks run:** `go vet ./internal/cli/...`, `go test -race -count=1 ./internal/cli/...`, `golangci-lint run ./internal/cli/...`: pass. Full suite, e2e, PostgreSQL not run.

## 2026-12-01 — List `completion` in root help (15.5; branch ai/p15-workspace-cli-followups)

- **Why:** CLI comparison with kubectl, gh and docker, which all list `completion`. It was hidden; only the help footer pointed to it. Owner approved.
- **Implemented:** `completion` is listed under Advanced in `machinarchy --help` (cobra `HiddenDefaultCmd` removed, completion command put in the `advanced` group). Behavior of the command is unchanged. `TestHelpLayout` asserts it is listed; `docs/cli/commands.md` and `docs/cli/spec/02-commands.md` updated.
- **Not done / limits:** root help now lists 15 commands again (14 after 15.4, plus `completion`); the spec target of 10 stays unenforced.
- **Checks run:** `go vet ./internal/cli/...`, `go test -race -count=1 ./internal/cli/...`, `golangci-lint run ./internal/cli/...`: pass. Full suite, e2e not run.

## 2026-12-01 — Move `get agent-tokens` to `hosts agent-tokens` (15.4; branch ai/p15-workspace-cli-followups)

- **Why:** CLI comparison with kubectl/gh. `get` had one subcommand and invited `get hosts`-style guesses; the command exists only to find the agent ID for `hosts revoke-agent`, so it belongs under `hosts`. Owner approved.
- **Implemented:** `machinarchy hosts agent-tokens` (owner-only, same output and API call); top-level `get` removed (14 commands in `--help`); `get agent-tokens` is refused with the usual "was removed" message naming `machinarchy hosts agent-tokens` (exit 2, nothing sent). Hints in `hosts revoke-agent` errors, `docs/cli/commands.md` and `docs/cli/configuration.md` updated; tests moved/extended (owner-session check, removed-form, command tree). Historical spec/notes files still mention `get agent-tokens`.
- **Not done / limits:** no API change; steps 15.5 (list `completion` in help) and 15.6 (`-o name`) are planned, not implemented.
- **Checks run:** `go vet ./internal/cli/...`, `go test -race -count=1 ./internal/cli/...`, `golangci-lint run ./internal/cli/...`: pass. Full suite, e2e, PostgreSQL not run.

## 2026-12-01 — Revert hiding of operator commands; keep all commands listed (15.3; branch ai/p15-workspace-cli-followups)

- **Why:** step 15.3. Commit 88c429c hid `get`, `runtime-config`, `secret` and `version` from root `--help` to approach the spec target of 10. Owner reversed it: kubectl lists everything in groups, the runbook and `access remove` send operators to `secret`, and the 10-command target was arbitrary with no A-01 evidence behind it.
- **Implemented:** 88c429c reverted; root `--help` lists all 15 commands in the four groups again. `docs/cli/spec/M6-notes.md` records that the target of 10 is not enforced and any cut waits for the human A-01 result.
- **Not done / limits:** A-01 human beginner test still not recorded. No command was removed or hidden.
- **Checks run:** `go test -race ./internal/cli/...`, vet, lint (see below); full suite, e2e, PostgreSQL not run.

## 2026-12-01 — Output schema goldens for members, audit and hosts check (15.2; branch ai/p15-workspace-cli-followups)

- **Why:** step 15.2 (split from the command cut by the owner). N-01/N-02 already had schema goldens for hosts, envs, access, tokens, whoami, run, home and version; commands added later had none.
- **Implemented:** tests only. `TestOutputSchemas` now also covers `members`, `members invites`, `audit`, `audit verify` and `hosts check` in `-o json` and `-o yaml` (key paths and types; keys may be added, never removed or retyped), with byte-stability (N-02) for `hosts check`. Goldens in `internal/cli/commands/testdata/schema/`. No product code change.
- **Not done / limits:** time-stamped or map-ordered outputs (members, invites, audit) check shape only, not byte stability; other `-o` commands (`hosts import`, `run approve`, `secrets`/management documents, `audit prune`) still have no golden. The CLI top-level command cut is now step 15.3 and stays blocked on owner-run A-01.
- **Checks run:** `go vet ./internal/cli/...`, `go test -race -count=1 ./internal/cli/...`, `golangci-lint run ./internal/cli/commands/...`: pass. Full suite, e2e, PostgreSQL not run.

## 2026-12-01 — Drop legacy workspace consolidation (15.1; branch ai/p15-workspace-cli-followups)

- **Why:** step 15.1 planned a path to consolidate legacy per-account workspaces. `docs/SECURITY.md` says pre-baseline databases are refused at startup and migrations are a single baseline plus 000002-000008, so no supported database can hold them. Owner confirmed dropping it.
- **Implemented:** docs only. `docs/ROADMAP.md` (workspace paragraph, Phase 1 and Phase 4 status, risk-table row) no longer lists consolidation as open work. No code change.
- **Also:** `docs/ROADMAP.md` tenancy paragraph now states the owner direction that the default workspace stays and adding more workspaces is a planned later feature (not implemented, not in the current plan).
- **Checks run:** none applicable (docs only; link checker not run).

## 2026-12-01 — Checksum manifest script and make target (14.5; branch ai/p14-scale-operations)

- **Why:** step 14.5 / ROADMAP Ph5 artifact integrity. The release workflow already wrote `checksums.txt` and the README already documented verification; the manifest logic was inline and untested.
- **Implemented:** `scripts/release/checksums.sh DIR` (sha256sum or shasum): lists regular `machinarchy-*` files only (skips symlink aliases and `checksums.txt`), sorted, refuses an empty directory or an empty binary, writes atomically and verifies the result. `make checksums` (release build, then `bin/checksums.txt`). `release.yml` now calls the script after the build step. `scripts/release/checksums_test.sh` covers listing, sorting, rerun, tamper detection and refusals. README and CONTRIBUTING note it.
- **Limits:** the release workflow change was not executed (needs a real release); agent binaries are published by the agent repository, outside this repo; no signing beyond the existing GitHub attestation.
- **Checks run:** `scripts/release/checksums_test.sh`, `shellcheck`, `make checksums` (see below).

## 2026-12-01 — Backup/restore exercise, recovery objectives, profiles, SLOs, metrics review (14.4; branch ai/p14-scale-operations)

- **Why:** step 14.4 and the acceptance carried from 11.5: ADR-046/ADR-022 required a recorded restore exercise and published RPO/RTO; none existed.
- **Implemented:** `internal/store/restore_exercise_test.go` (`TestRestoreExercise`): populates audit events, a canary secret and delivered plus pending outbox events; backs up (SQLite `VACUUM INTO`; PostgreSQL `pg_dump` and `psql` into a second schema); opens the restored copy and checks schema acceptance, audit chain validity with the same head and count, canary decryption (and failure with a different key), and outbox replay (only the undelivered event is claimable). No product code changed.
- **Docs:** `docs/operations.md` new sections: Backup and restore (what to back up, SQLite and PostgreSQL procedures, post-restore checklist), Recovery objectives (RPO/RTO per mode), Deployment profiles, Service objectives, Metrics cardinality (review of every metric vector: all labels bounded, no identifiers); `docs/runbook.md` "After restoring a backup"; `CONTRIBUTING.md` tool note.
- **Limits:** RPO/RTO are targets set by the operator's backup schedule, not measured on production-size data; Operation uncertainty after a restore is documented (lease expiry) but not exercised by this test; no backup-age metric or alert exists (the application does not know when backups run); CI may lack `pg_dump`, so the PostgreSQL half may skip there (not verified).
- **Checks run:** `go vet ./internal/store/`; `go test -run TestRestoreExercise` on SQLite and on PostgreSQL 15 (Docker, `pg_dump` 15.1, `MACHINARCHY_REQUIRE_POSTGRES_TESTS=1`): pass.
- **Not run:** PostgreSQL 16 (CI version; local `pg_dump` is 15), the CI workflow, restore at production data sizes.

## 2026-12-01 — Approval step for broad or destructive runs (14.2, part 3; ADR-066; branch ai/p14-scale-operations)

- **Why:** last part of step 14.2: some runs should need a second person. Owner approved ("approval") with the ADR's defaults: owner-only `runs:approve`, 1h TTL, off by default.
- **Implemented:** `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS` / `_PROGRAMS` / `_TTL` (`internal/config/run_approval.go`; with no rule set nothing changes). Runs that match are stored in the new state `PendingApproval`, which the worker never reads (it only scans `Queued`). Migration 000008: PostgreSQL widens the state CHECK; SQLite rebuilds `operations` (children copied to temp tables and restored in the same transaction, verified on a populated database: rows, cascade and FK check intact); new table `operation_approvals`. `POST /operations/{id}/approve|reject` (owner-only `runs:approve`; the initiator is refused, even an owner; wrong state or closed window answer 409, a late approval cancels instead of approving). Compare-and-swap on the revision so a run is decided once and loses to a concurrent cancel. Audit events `operation.approved|rejected|approval_expired` in the same transaction; creation event carries `approval=required`. Worker sweep every 30 s cancels runs past their window. A host with a pending run cannot be deleted. CLI: `run ID --approve|--reject` (shows command and hosts, confirms), a held `run` prints the ID (`-q`), does not watch and exits 10. Swagger, `docs/operations.md`, `docs/cli/commands.md`, ADR-066 (now fully implemented).
- **Limits:** agent capability runs are not held; the policy is bootstrap configuration (restart to change); no notification of waiting runs; one approver is enough.
- **Checks run:** `go test -race` for `internal/domain/...`, `internal/config`, `internal/service` (`run_approval_test.go`: policy, queue invisibility, wrong roles, self-approval, cross-workspace, double decision, rejection, expiry, late approval), `internal/cli/...` (approve/reject/held-run/usage tests); `go test ./internal/store/...` on SQLite and PostgreSQL 16 (Docker) with the new `operation approval` contract test and migration count; swagger route test; `golangci-lint`, `go vet`.
- **Also fixed:** `internal/bootstrap/authz_matrix_test.go` lacked entries for the export route of the previous step (it failed until now) and the two new routes: export is `writers`, approve/reject are `ownerOnly`.
- **Full suite:** `go test -race ./...` and `golangci-lint run ./...` pass (SQLite; PostgreSQL only for `internal/store`).
- **Not run:** e2e, PostgreSQL for the HTTP matrix, a real controller expiring a run end to end (expiry is covered at service/store level).

## 2026-12-01 — Run export (14.2, part 2; ADR-066; branch ai/p14-scale-operations)

- **Why:** retention clears old output permanently, so owners need a supported way to save a run first.
- **Implemented:** `GET /api/v1/managed/operations/{id}/export` (finished runs only, 409 otherwise; needs `runs:execute`, as the output endpoint does) returns `{exportedAt, operation}`; the service records an `operation.exported` audit event (target count, no output) before returning, and refuses when it cannot record. CLI `machinarchy run ID --export FILE|-` (`--force` to replace): new file mode 0600, never overwrites without `--force`, no file left when the server refuses. Swagger regenerated; `docs/cli/commands.md`, `docs/operations.md`, ADR-066 implementation note.
- **Deviations from the ADR text:** JSON only (no NDJSON); `run ID --export` instead of a `run export` subcommand; no `truncated` field beyond what the stored output already carries.
- **Planned, not implemented:** the `runs:approve` approval step (14.2 part 3).
- **Checks run:** `go test -race` for `internal/service` (new `TestExportOperation`: queued run, reader, no-workspace and cross-workspace refusals, audit event without output), `internal/cli/...` (new export tests: 0600 file, no overwrite, `--force`, `-`, server refusal leaves no file, usage errors), `internal/transport/...` incl. the swagger route check; `golangci-lint`, `go vet`.
- **Not run:** PostgreSQL for the export audit path (same code as the retention audit, covered there), full suite, e2e, a real server round trip.

## 2026-12-01 — Run output retention (14.2, part 1; ADR-066 accepted; branch ai/p14-scale-operations)

- **Why:** run output (can hold secrets a command printed) was kept forever. Owner approved ADR-066 ("start") with the proposed defaults and a split: retention and export first, approval later.
- **Implemented:** `MACHINARCHY_RUN_OUTPUT_RETENTION` (min 24h, 0/empty = off; `internal/config/run_output.go`); migration 000007 (SQLite, PostgreSQL) adds `operation_targets.output_expired`; `Store.ExpireOperationOutput` clears `output`/`live` of finished Operations older than the cutoff, keeping state, exit code, error class and the Operation, and chains one `operation.output_expired` audit event per workspace (counts and cutoff only); `OperationTarget.outputExpired` in API JSON; `internal/outputretention` sweeper (10 min, batches of 100, metrics `machinarchy_run_output_swept_total` / `_sweep_failures_total`) started with the Control Manager workers; `docs/operations.md`; ADR-066 status and README row.
- **Deviation from the ADR text:** argument (`spec`) clearing was left out; only output is cleared. Retention is not reachable from the CLI (configuration only, as decided).
- **Planned, not implemented:** export endpoint/CLI and the `runs:approve` approval step (14.2 parts 2 and 3).
- **Checks run:** `go test -race` for `internal/config`, `internal/outputretention`, `internal/bootstrap`; `go test ./internal/store/...` against SQLite and PostgreSQL 16 (Docker) including the new contract test `operation output expiry`; `golangci-lint run` on touched packages (0 issues); `go vet ./...`.
- **Not run:** full suite, e2e, a real controller sweep end to end.

## 2026-12-01 — ADR-066 proposed: run output retention, export and approval (14.2, first half; branch ai/p14-scale-operations)

- **Why:** step 14.2 requires the ADR (Proposed) before code, as decided in 11.6.
- **Implemented (docs only):** `docs/adr/ADR-066-run-output-retention-export-and-approval.md` and its `docs/adr/README.md` row. Proposes configuration-only output expiry that keeps run history, an audited `export` endpoint and CLI, and a `PendingApproval` state with a `runs:approve` second-person gate, all off by default. Four open questions for the owner are listed in the ADR.
- **Not implemented:** no code, API, migration or CLI change. Retention, export and approval are planned only and need owner approval of the ADR first.
- **Checks run:** none applicable (docs only); link checker not run.

## 2026-12-01 — 100-host fleet benchmarks (14.1; branch ai/p14-scale-operations)

- **Why:** ROADMAP Ph2/4/5 and the risk table assert a 100-host scale target with no recorded evidence.
- **Implemented (test code only, no behavior change):** `test/bench/fleet_test.go`, `BenchmarkFleet100/{import,list,check,execute}`: real SQLite stores, services and operation worker; fake SSH connector and host checker (no network time). Reports p50/p95/p99, heap in use and goroutines. Run: `go test -run '^$' -bench Fleet100 -benchtime 30x ./test/bench/`.
- **Baseline (30 iterations, Intel i7-9750H 12 threads, macOS, Go 1.27, SQLite):** import 100 hosts p50 90 ms / p95 104 ms; list 100 hosts p50 1.4 ms / p99 2.1 ms; check (per host, 10 parallel) p50 0.55 ms / p95 2.0 ms / p99 3.1 ms; execute 100 targets (concurrency 10, 4 workers) p50 499 ms / p95 539 ms / p99 626 ms. Heap 2.5-3 MiB, 4-9 goroutines after each run, no growth. Execute is dominated by the worker's 500 ms queue scan interval, not per-target cost. The 30-sample run-level p95/p99 are rough.
- **Checks run:** `go vet ./test/bench/`, `golangci-lint run ./test/bench/...` (0 issues), benchmark runs at 5x and 30x, and with `-race` at 1x (no races).
- **Not run:** PostgreSQL, real SSH or agent hosts (remote latency is not measured), full suite. The benchmark makes no claim above 100 hosts.

## 2026-12-01 — Tests for `pkg/crypto` and `internal/sessionkey` (13.4; branch ai/p13-test-coverage-ci)

- **Why:** `go test -cover ./...` showed both packages with no tests (AUDIT/03 Q-14); they sit on trust boundaries (secret encryption, session-token verification).
- **Implemented (test code only, no behavior change):** `pkg/crypto/crypto_test.go` (AES-GCM round trips, AAD binding, wrong key, tampering, short and bad-base64 payloads, key-length rejection, nonce freshness, `DeriveKey` determinism, domain separation and input checks); `internal/sessionkey/sessionkey_test.go` (secret validation, key id, sign/parse, rotation with previous keys and dropped keys, rejection of wrong issuer, missing/expired/future/too-old/over-long times, missing claims, forged signature, missing or unknown `kid`, `alg=none`, HS512).
- **Coverage:** `pkg/crypto` 82.8%, `internal/sessionkey` 97.7%.
- **Checks run:** `go test -race -cover` and `go vet` on both packages; `golangci-lint run` on both (0 issues).
- **Not run:** full suite, e2e. Other 0% packages (`telemetry`, `buildinfo`, `store/accounts`, `store/agents`, `store/postgres` own-package coverage, `cmd/*`) are not covered by this step; `store/*` is exercised through other packages' tests.

## 2026-12-01 — `test/ha` harness starts agents through the gateway (13.3 = 10.4; branch ai/p13-test-coverage-ci)

- **Why:** the harness used removed `MACHINARCHY_AGENT_NATS_*` settings (ADR-059), so `test/ha` could not pass. Owner lifted the 10.4 hold ("start", 2026-12-01).
- **Implemented (test code only):** each Control Manager gets its own `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR`; a TCP `grpcBalancer` spreads agent gateway connections over them and skips a dead replica; agents use `MACHINARCHY_AGENT_SERVER_URL` (plus enrolment token, controller key, state file); dropped `MACHINARCHY_AGENT_NAME` (rejected by the agent) and the NATS bootstrap credentials. `partition NATS` adapted: agent streams stay on the replica they connected to, so after earlier scenarios cm-1 may have no agents and answer no renewals; the post-heal check is now "cm-1 ready again" instead of "cm-1 answering agents again". Operations during and after the cut are still asserted. Comments in `gatewaysShareTraffic` updated (balancer, not NATS queue group).
- **Checks run:** `go vet ./test/ha/`, `gofmt -l test/ha` (clean), `MACHINARCHY_HA=1 go test -count=1 -v -timeout 40m ./test/ha/` — all 8 scenarios PASS (537s; Docker PostgreSQL 16).
- **Not run:** CI wiring (out of scope), full suite. No product bugs found.

## 2026-11-28 — RabbitMQ in CI, amqps and end-to-end tests (13.2; branch ai/p13-test-coverage-ci)

- **Why:** step 13.2 under ADR-065 (approved 2026-11-28): RabbitMQ was never exercised in CI or end to end.
- **Implemented:** `rabbitmq` service in `.github/workflows/ci.yml` with `MACHINARCHY_TEST_AMQP_URL`, `MACHINARCHY_TEST_AMQP_MANAGEMENT_URL`, `MACHINARCHY_REQUIRE_AMQP_TESTS=1`; new `internal/broker/rabbitmq/rabbitmqtest` (per-test vhost, skip or fail when no broker); broker contract uses it; `internal/bootstrap/rabbitmq_tls_test.go` (live `amqps` through an in-process TLS proxy: trusted CA carries a message, other CA and system roots are refused); `test/e2e/agent_test.go` runs the agent scenario on NATS and on RabbitMQ (`TestAgentEnrolsAndRunsCapabilitiesOnRabbitMQ`). Docs: ADR-065 Accepted, ADR-062 limits, `docs/adr/README.md`, `docs/ROADMAP.md`, `CONTRIBUTING.md`. No product behavior change.
- **Checks run:** against a local `rabbitmq:4-management` container: `go test -race` of `internal/broker/rabbitmq/...`, `TestRabbitMQOverTLS`, and all of `test/e2e` (NATS, RabbitMQ and rotation tests) pass; `go build ./...`; `golangci-lint run` on broker, bootstrap and test packages.
- **Not run:** the GitHub Actions workflow itself (the image tag exists and pulls; the health check is untested in CI), full suite, test/ha.
- **Known limitation:** TLS is terminated by a test proxy, not by RabbitMQ itself; broker restart, clustering and load are untested.

## 2026-11-28 — ADR-065 proposed: RabbitMQ CI policy (13.2, first half; branch ai/p13-test-coverage-ci)

- **Why:** step 13.2 requires the ADR (Proposed) before wiring RabbitMQ into CI and e2e.
- **Changed:** `docs/adr/ADR-065-rabbitmq-ci-policy.md` (new), `docs/adr/README.md`. Docs only; no CI or code change yet.
- **Planned, not implemented:** RabbitMQ service in `ci.yml`, required AMQP contract, e2e on rabbitmq, live `amqps` test. Owner approval of the ADR is needed first.
- **Checks run:** none applicable (no link checker).

## 2026-11-28 — PostgreSQL run of the 13.1 denial-path tests (branch ai/p13-test-coverage-ci)

- **Why:** close the PostgreSQL gap left by 13.1. No code change; changelog only.
- **Checks run:** against a throwaway `postgres:16` Docker container with `MACHINARCHY_TEST_POSTGRES_URL` set: `go test -race -count=1 ./internal/bootstrap/...` pass; the postgres subtests of `TestCredentialDenialPaths` and `TestSharedInventoryAcrossAccounts` ran (not skipped) and passed; `go test ./internal/store/...` pass.
- **Not run:** full suite, test/e2e, test/ha.

## 2026-11-28 — HTTP denial-path and shared-inventory tests on both engines (13.1; branch ai/p13-test-coverage-ci)

- **Why:** step 13.1; the route authorization matrix ran on SQLite only, and invalid-credential and multi-account behavior had no HTTP-level test.
- **Changed (tests only, no product behavior change):** `internal/bootstrap/engine_test.go` (engine-parametrized fixture: SQLite always, PostgreSQL in an isolated schema when `MACHINARCHY_TEST_POSTGRES_URL` is set; `MACHINARCHY_REQUIRE_POSTGRES_TESTS` fails instead of skipping), `authz_matrix_test.go` (matrix now runs per engine), new `denial_paths_test.go` (revoked, garbage, tampered and truncated credentials get 401 on protected routes; every account and token sees one shared inventory, readers and reader tokens cannot write, demotion takes effect on the existing session).
- **Checks run:** `go build ./...`, `go test -race ./internal/bootstrap/` (SQLite), `golangci-lint run ./internal/bootstrap/...`: pass.
- **Not run:** PostgreSQL subtests (no PostgreSQL server available locally; they skip), full suite, test/e2e, test/ha.

## 2026-11-28 — Correct SSH port-policy docs (12.4 dropped; branch ai/p12-audit-security-gaps)

- **Why:** step 12.4 assumed port restrictions and address re-checks were missing. Code shows `Policy.CheckPort` (default-deny, `MACHINARCHY_SSH_ALLOWED_PORTS`) and a policy check on every dial (`pkg/netpolicy`, `internal/hostaccess/connector.go`). Owner chose a docs fix and dropped the step.
- **Changed:** `docs/ROADMAP.md`, `docs/SECURITY.md` only. Docs only; no behavior change.
- **Known limitation (unchanged):** a denied target can still be registered; it reports `TargetNotAllowed` instead of being rejected at the API.
- **Checks run:** none applicable (no link checker).

## 2026-11-28 — Credential rotation and Host reason stability (12.3; branch ai/p12-audit-security-gaps)

- **Why:** step 12.3; ADR-064 approved by the owner (now Implemented). Rotating a secret did not repoint profiles, old versions were never retired on purpose, and reason names had no stability promise.
- **Implemented:** `POST /api/v1/managed/access-profiles/{id}/rotate-credential` (owner, human; `expectedRevision`, optional `secretVersion`, 0 = newest not retired) via `ManagedResourceService.RotateAccessProfileCredential`, which reuses `UpdateAccessProfile` validation (version exists, not retired, SSH purpose). The store writes one chained `access.credential_rotated` audit event (ids and versions only) in the same transaction when a revision changes the secret version. `DELETE /api/v1/secrets/{id}/versions/{version}` retires one version (`secrets.Service.RetireVersion`, `Repository.RetireSecretVersion`, management audit `secret.version_retired`); refused with 409 for the secret's current version and while a live profile's current revision or an unfinished Operation target's profile revision pins it (`Store.SecretVersionPins`; fails closed without a checker or on unreadable documents). CLI: `access rotate NAME [--version N] [--check-all]` (checks one host or all, exits 7 on a failed check, keeps the change) and `secret retire-version ID VERSION`. `internal/hostaccess/reason_contract_test.go` pins Host reason names against `reconciler.go` and `docs/runbook.md`.
- **Docs:** `docs/runbook.md` (rotation procedure, stability promise, missing reasons documented), `docs/SECURITY.md`, `docs/ROADMAP.md`, `docs/cli/commands.md`, ADR-064 and README status.
- **Limits / not done:** `access show` and `secret versions` do not yet list which profiles pin each version (the retire refusal names them); the post-rotation check runs from the CLI, not the server; no scheduled rotation, no external secret manager, no rotation of the credential on the remote host.

## 2026-11-28 — Propose ADR-064 credential rotation (12.3, first part; branch ai/p12-audit-security-gaps)

- **Why:** step 12.3 requires the new ADR to be approved before credential rotation and the Host reason stability promise are built.
- **Changed:** `docs/adr/ADR-064-credential-rotation-and-reason-stability.md` (Proposed) and its row in `docs/adr/README.md`. Docs only; nothing is implemented, no behavior changes.
- **Checks run:** none applicable (no link checker).

## 2026-11-28 — Off-database audit anchor (12.2; branch ai/p12-audit-security-gaps)

- **Why:** ADR-040/ADR-063: a database administrator could rewrite the audit chain or cut its tail undetected. Design approved by the owner (ADR-063 Accepted).
- **Implemented:** new `internal/auditanchor` (anchor `Record` with its own hash chain, `file` and `http` sinks; the HTTP sink sends `Idempotency-Key`, optional bearer, no redirects) and `internal/auditanchor/job` (`Anchorer`: anchors a workspace when its head changed, at most once per interval, at once after a prune, with backoff and metrics `machinarchy_audit_anchors_total`, `_audit_anchor_failures_total`, `_audit_anchor_lag_seconds`; `Guard` for the required mode). Migration `000006_audit_anchors` (SQLite and PostgreSQL) keeps the newest anchor per workspace. Config `MACHINARCHY_AUDIT_ANCHOR_SINK|FILE|URL|TOKEN_FILE|TOKEN|INTERVAL|REQUIRED` (`internal/config/audit_anchor.go`; off by default). The job runs with the Control Manager workers. With `_REQUIRED=true`, `POST /api/v1/audit/prune` answers 409 while the anchor is stale (`domain.ErrAuditAnchorStale`). CLI `audit verify --anchors FILE` (`internal/cli/anchorcheck`, independent of server code per ADR-035) reports edited/missing anchors, rewritten events and removed tail events. `service.NewAuditService` takes an optional guard.
- **Limits:** only chain heads are anchored; anchors are not signed, so a compromised controller can write false anchors; the `file` sink is only as strong as the operator's mount or shipper; multiple controllers may each anchor (duplicates carry the same head). Anchors older than a prune checkpoint can be counted but not re-checked.
- **Docs:** `docs/operations.md` (new "Audit anchors" section, config and metrics rows), `docs/SECURITY.md`, `docs/ROADMAP.md`, `docs/cli/commands.md`, `docs/adr/` (ADR-040 Partially implemented, ADR-063 Implemented).
- **Checks run:** `make fmt`, `go build ./...`, `go vet ./...`, `golangci-lint run ./...`, `go test -race ./...`, `gosec` on the touched packages and `govulncheck ./...` pass. New tests: record/sink, job and guard, config, SQLite store contract, audit service guard, CLI `--anchors`, and a bootstrap end-to-end run with the file sink. Not run: PostgreSQL contract tests (no local server), `test/e2e`, `test/ha`.

## 2026-11-28 — Accept ADR-063 (12.2; branch ai/p12-audit-security-gaps)

- **Why:** owner approved the audit anchor sink design.
- **Changed:** `docs/adr/ADR-063-audit-anchor-sink.md` status Proposed -> Accepted; `docs/adr/README.md` row. Not implemented yet. Docs only.
- **Checks run:** `make fmt` (no Go changes); no link checker.

## 2026-11-28 — Propose ADR-063 audit anchor sink (12.2, first part; branch ai/p12-audit-security-gaps)

- **Why:** step 12.2 requires the new ADR to be approved before the ADR-040 anchor is built.
- **Changed:** `docs/adr/ADR-063-audit-anchor-sink.md` (Proposed) and its row in `docs/adr/README.md`. Docs only; nothing is implemented, no behavior changes.
- **Checks run:** none applicable (no link checker).

## 2026-11-28 — Audit authorization denials (12.1; branch ai/p12-audit-security-gaps)

- **Why:** denied attempts were not in the audit trail (ADR-040, ROADMAP Ph1/3). Design approved by the owner (`.plan/12.1.md`, local).
- **Implemented:** new audit action `authz.denied` (outcome `denied`, target type `permission`, target = permission name / `owner_only` / `human_session_required`; details `method`, `route` pattern, `role`, `via`). `RequirePermission`, `RequireOwner`, `RequireHuman` mark the denial; `middleware.DenialAuditor` (mounted on `/api/v1`) writes it through `domain.AuthzDenialStore` (`accounts.Store.RecordAuthzDenial`, own transaction, same hash chain). Dedupe per workspace/actor/rule/route in a bounded in-process table: one event per 15 min with a `suppressed` count; metric `machinarchy_authz_denied_total{target}` counts every denial; a failed audit write is logged and never changes the 403.
- **Limits:** 401s, failed logins for unknown users, and service-level `ErrPermissionDenied` refusals are not audited. Dedupe is per process, so each replica records its own first denial. No API/OpenAPI shape change beyond the new action value.
- **Docs:** `docs/operations.md`, `docs/SECURITY.md`, `docs/ROADMAP.md`.
- **Checks run:** `go build ./...`, `go vet ./...`, `go test -race ./...` pass (new unit, SQLite contract, and bootstrap end-to-end tests). PostgreSQL contract run and golangci-lint not run.

## 2026-11-28 — Resolve ADR vs ROADMAP conflicts (11.4; branch ai/p11-adr-hygiene)

- **Why:** ROADMAP said Host events share no outbox and the control-manager only logs; ADR-018/059 rows predated engine selection.
- **Changed:** `docs/ROADMAP.md` status line and outbox risk row now match code (outbox implemented, ADR-017 stands); `docs/adr/README.md` ADR-018 and ADR-059 notes reference the engines of ADR-062. Docs only; no code change.
- **Checks run:** none applicable (no link checker).

## 2026-11-28 — ADR implementation audit, batch 3: remaining Accepted ADRs (11.3 done; branch ai/p11-adr-hygiene)

- **Why:** finish giving every plain "Accepted" ADR an implementation marker.
- **Changed:** `docs/adr/README.md` rows for ADR-030, 032, 036-038, 040-044, 046, 049, 051. Not implemented: 040 (external audit anchor), 046 (restore exercise, key canary, RPO/RTO). Partially: 036 (denial audit events), 037, 041 (step-up/second-person approval). Docs only.
- **Checks run:** none applicable (code read only; no link checker).

## 2026-11-28 — ADR implementation audit, batch 2: ADR-013 to 029 (11.3, partial; branch ai/p11-adr-hygiene)

- **Why:** these ADRs were plain "Accepted" with no implementation marker.
- **Changed:** `docs/adr/README.md` rows for ADR-013..017, 019..029 now carry a status and note. Partially implemented: 015 (SQLite one-manager rule is docs only), 017 (no consumer Inbox), 019 (`Stores.DB` exposed), 022 (Operation/metrics retention unverified), 025 (no PostgreSQL `LISTEN`). Docs only.
- **Checks run:** none applicable (code read only; no link checker). Remaining 11.3 ADRs not yet audited.

## 2026-11-28 — ADR implementation audit, batch 1: 0001-0003, 005-012 (11.3, partial; branch ai/p11-adr-hygiene)

- **Why:** these ADRs were plain "Accepted" with no implementation marker.
- **Changed:** `docs/adr/README.md` rows for 0001-0003 and 005-012 now carry a status and one-line note; ADR-007 is "Partially implemented" (outbox and polling exist, no `LISTEN/NOTIFY` found). Docs only.
- **Checks run:** none applicable (code read only; no link checker). Remaining 11.3 ADRs not yet audited.

## 2026-11-28 — Re-audit ADR-031/039/050/047 statuses (11.2; branch ai/p11-adr-hygiene)

- **Why:** the agent gateway exists, so "not implemented" was wrong for ADR-031/039/050.
- **Changed:** `docs/adr/README.md` rows: 031, 039, 050 now "Partially implemented" with what exists and what is missing; ADR-047 two-managers-on-SQLite guard recorded as open (not built). Docs only.
- **Checks run:** none applicable (code read only; no link checker).

## 2026-11-28 — Accept ADR-053 and ADR-062 (11.1; branch ai/p11-adr-hygiene)

- **Why:** owner approved both ADRs on 2026-11-28.
- **Changed:** status lines in `ADR-053` and `ADR-062`, matching rows in `docs/adr/README.md`. Docs only.
- **Checks run:** none applicable (no link checker run).

## 2026-11-28 — Sync ROADMAP with broker work and record open gaps

- **Why:** the roadmap did not mention the broker engine selection (ADR-062) and omitted the broken `test/ha` harness and remaining open items.
- **Changed:** `docs/ROADMAP.md` (sync date, capabilities line, Phase 5 status). Docs only.
- **Checks run:** `go build ./...`, `go vet ./...`, `go test ./...` all passed (no code changed). Not run: link checker.

## 2026-11-28 — L3 verification of the broker moves (10.3; branch ai/p9-grpc-transport-move)

- **Why:** the 9.1 move and the broker commits had not been run against Postgres, the HA harness, the vuln scan or the real agent binary.
- **Result:** no regression found, no code change. Postgres contract (`scripts/db/test-postgres.sh`, `./internal/store/...`) passes; `TestRealAgentBinaryAgainstGateway` passes with an agent built from `../machinarchy-agent` (branch ai/protocol-auto-tag, dirty `AGENTS.md`); `make vuln` reports no unaccepted vulnerabilities.
- **Known failure, not caused by these commits:** `MACHINARCHY_HA=1 go test ./test/ha/` fails at startup (`TestHighAvailability`): the harness starts agents with `MACHINARCHY_AGENT_NATS_URL`, `_CREDENTIALS_FILE` and `MACHINARCHY_AGENT_NAME`, which the current agent rejects (agent NATS transport was removed; agents are gateway-only, ADR-059). The harness has used these settings since the initial commit; a32aa94 only renamed imports. Fixing it means rewriting the harness to enrol agents through the gateway: a new step, not done.
- **Checks run:** the three passing runs above. Not run: full race suite, lint (no code changed).

## 2026-11-28 — RabbitMQ adapter run against a live server (10.2; branch ai/p9-grpc-transport-move)

- **Why:** the adapter had only ever skipped its contract tests (no server).
- **Result:** `internal/broker/rabbitmq` contract and error tests pass against RabbitMQ 3 (docker `rabbitmq:3-alpine`), `-race -count=3`. No adapter bug found, no code change. The tests connect only after the broker has finished starting; an early run failed with `EOF` because the AMQP listener was not up yet (test setup, not an adapter fault).
- **How to rerun:** `MACHINARCHY_TEST_AMQP_URL=amqp://guest:guest@127.0.0.1:5672/ go test -race ./internal/broker/rabbitmq/` (documented in the test file header).
- **Not done:** end-to-end agent run with engine=rabbitmq (the e2e harness in `test/e2e` issues NATS credentials; a RabbitMQ variant would be new test infrastructure, left unplanned); TLS (`amqps://`) path not exercised; CI does not run this test. ADR-062 text updated to match.
- **Checks run:** the contract run above, `go vet ./internal/broker/...`. Not run: full suite, lint, Postgres contract.

## 2026-11-28 — ADR-062: broker engine selection (10.1; branch ai/p9-grpc-transport-move)

- **Why:** the engine switch and the `MACHINARCHY_BROKER_NATS_*` rename had no ADR; ADR-059 only said "RabbitMQ or Kafka later".
- **Change:** new `docs/adr/ADR-062-broker-engine-selection.md` (status Proposed, owner must approve), row in `docs/adr/README.md`, one-line pointer in ADR-059. Docs only; no code or behavior change.
- **Not done:** live RabbitMQ run (10.2), full verification (10.3).
- **Checks run:** none applicable (docs only); link checker not run.

## 2026-11-27 — Broker engine switch `MACHINARCHY_BROKER_ENGINE` (branch ai/p9-grpc-transport-move)

- **Why:** brokers are a pluggable family like `store`; the engine is chosen by env, not hardcoded to NATS.
- **Config (breaking):** the gateway is on when `MACHINARCHY_BROKER_ENGINE` is set (`nats`, `rabbitmq`, `memory`; empty = off, which replaces "off unless the NATS URL is set"). `MACHINARCHY_AGENT_GATEWAY_NATS_*` is renamed `MACHINARCHY_BROKER_NATS_*`; the old names are refused at startup with the new name. New `MACHINARCHY_BROKER_RABBITMQ_URL` and `_CA_FILE`. Production: `memory` refused, NATS needs TLS and per-agent credentials (as before), RabbitMQ needs `amqps://`. Gateway-level settings (`MACHINARCHY_AGENT_GATEWAY_*` enrolment, signing key, lease, heartbeat, gRPC, `AGENT_JWT_TTL`) are unchanged.
- **Code:** `internal/bootstrap/broker.go` builds the engine. `natsjwt.go` moved to `internal/broker/nats` as `Issuer` (with `ControllerPermissions`); the gateway no longer knows NATS and uses the optional `broker.CredentialIssuer` interface (`Config.NATSIssuer` removed). `internal/testutil/natstest` moved to `internal/broker/nats/natstest`. `deployments/nats/generate` prints the new names. Docs: `.env.example`, `docs/operations.md`, `docs/runbook.md`, `docs/architecture.md`.
- **Limitations:** the `NATSUserJWT` wire field keeps its name (protocol change is separate); RabbitMQ has no per-agent credentials and its dedupe is per process (existing adapter limits); not tested against a live RabbitMQ server here. Rollout: operators must rename env vars and set the engine before upgrading.
- **Checks run:** `go build`, `go vet ./...`, golangci-lint `./...` (0 issues), `go test -race -count=1 ./...` (full repo), `go test ./test/e2e`. Not run: Postgres contract, HA harness, vuln scan, live RabbitMQ.

## 2026-11-27 — Move the message bus to `internal/broker` (branch ai/p9-grpc-transport-move)

- **Why:** brokers are a pluggable backend family like `store`, so they sit at the top level, not inside `agentgateway`.
- **Change:** `internal/agentgateway/bus` -> `internal/broker` (`nats`, `memory`, `rabbitmq`, `brokertest`). Package `bus` -> `broker`, interface `Bus` -> `Broker`, `bustest` -> `brokertest`, `Config.Bus` -> `Config.Broker`. The import-guard test in `internal/agentgateway` now only allows `natsjwt.go` to import nats-io and forbids amqp091-go there. No behavior change.
- **Not done (needs owner decision):** `MACHINARCHY_BROKER_ENGINE` env switch, moving the NATS env vars and `natsjwt.go` into `internal/broker/nats`.
- **Checks run:** `go build`, `go vet ./...`, golangci-lint (broker, agentgateway, bootstrap, transport), `go test -race` for broker, agentgateway, grpcserver, bootstrap. Not run: full suite.

## 2026-11-27 — Move the agent gRPC adapter to `internal/transport/grpcserver` (9.1; branch ai/p9-grpc-transport-move)

- **Why:** the gRPC adapter over the agent gateway mirrors `internal/transport/http`; it belongs beside it, not inside the gateway package.
- **Change:** `git mv internal/agentgateway/server internal/transport/grpcserver`; directory and package are `grpcserver` (a `grpc` name would clash with google.golang.org/grpc), imported in `internal/bootstrap/agentgrpc.go`. Path mentions updated in `docs/architecture.md`, `docs/adr/README.md` (ADR-059 text left as historical). No behavior change.
- **Checks run:** `go build ./...`, `go test -race` for `internal/agentgateway/...`, `internal/transport/...`, `internal/bootstrap/...`, golangci-lint on transport and bootstrap. Not run: full repo suite, `TestRealAgentBinaryAgainstGateway` (needs agent binary).

## 2026-11-27 — `run` uses the `default` env when none is chosen (F9; branch ai/p8-cli-scorecard-fixes)

- **Why:** owner decision: like the Kubernetes default namespace, a run with no env chosen must not go ahead in "no env" (scorecard F9). Every workspace already has a `default` env.
- **Change:** `activeEnv` (`internal/cli/commands/runexec.go`) resolves an empty env to the server's `default`; `--env any` stays the explicit unscoped choice; a server without `default` keeps the old behaviour. Affects `run`, `run --again`/retry and `--cancel` scope. Test `TestRunUsesDefaultEnvWhenNoneChosen`. Docs: `docs/cli/commands.md`, `M7-review.md` (F7.3-1..3 were already fixed in 5328ee2).
- **Limitation:** hosts in other envs need `--env NAME` or `--env any`.
- **Checks run:** `go test -race ./internal/cli/...`, `go vet`, golangci-lint on `./internal/cli/...`. Not run: Postgres contract, e2e, vuln.

## 2026-11-27 — Beta release baseline 0.0.4 (branch ai/beta-manifest-baseline)

- **Why:** `.github/release-please/manifest.beta.json` was `{}`, so Release Please had no baseline on `beta` and opened "chore(beta): release 0.0.3" (PR 21, closed unmerged) from the whole history. It now matches the stable manifest (`0.0.4`), so the next beta should be `0.0.5-beta.1`.
- **Checks run:** none (config only). Not verified: the version Release Please proposes after this merges.

## 2026-11-27 — Fix flaky fuzz bound in `group.Normalise` test (branch ai/p6-ssh-host-check)

- **Why:** CI "fuzz smoke" failed on PR 20: `FuzzNormalise` found `[1][1][1][1][1]` (15 bytes, 35 after normalising). Each `[1]` becomes `[<pid>]` (7/3 growth), above the test's `len/4+16` allowance. Not caused by this PR; `Normalise` itself is unchanged and stays idempotent.
- **Change:** test bound is now `3*len+16` (a true upper bound), and the failing input is a fuzz seed.
- **Checks run:** `go test ./internal/cli/group/` and a 10 s `FuzzNormalise` run (20 s, 2.3M execs, passed). Not run: full repo suite.

## 2026-11-27 — Invitation email: HTML with button, base64 transport, 8 hour token (branch ai/p6-ssh-host-check)

- **Mailer:** the invitation is now `multipart/alternative` (plain text + branded HTML in the Machinarchy palette), both parts `Content-Transfer-Encoding: base64`. The HTML has a button (opens the server URL), the one-time token and, below, the `machinarchy login SERVER --invite` command. The `curl` block was dropped to simplify. The token was already URL-safe base64 (256-bit); unchanged. Values are escaped by `html/template`.
- **Token lifetime:** emailed invitations now expire after 8 hours (was 7 days); owner-added activation tokens stay 24 hours. Docs, swagger text, CLI help and ADR-060 updated.
- **Limitation:** no web page accepts the invitation (owner decision); the button only opens the server URL, acceptance stays CLI/API.
- **Checks run:** `go test` for mailer, service, domain, CLI commands, members handler; gofmt; `go vet ./internal/mailer`. Not run: full repo suite, lint, real SMTP delivery or rendering in mail clients.

## 2026-11-27 — 6.2: on-demand SSH host check (branch ai/p6-ssh-host-check)

- **Owner approved the API shape** (`POST /api/v1/managed/hosts/{id}/check`, no body). Deviation from the spec: agent hosts are not "not applicable"; they answer with their connection state (`AgentConnected`, `AgentDisconnected`, ...). No audit event is written (a check changes nothing); no new rate limiter beyond one running check per host and the SSH capacity limit.
- **Controller:** `ManagedResourceService.CheckHost` runs the same `HostReconciler` the control manager uses and returns `ready`, `reachable`, `reason`, `message`, `checkedAt`. It needs inventory write (operator or owner), uses a 30 s limit, refuses a second check of the same Host while one runs (409), answers 503 when the process has no checker, and stores nothing: the observation is discarded and a verifier's request to pin keys (tofu) is ignored. Address policy, pinned-key check and capacity limit are those of normal dials; a changed or unknown key fails closed before any credential is offered. `internal/bootstrap/runtime.go` builds the reconciler for both the control manager and the API through `newHostReconciler` (separate connectors, so separate capacity limits).
- **CLI:** `machinarchy hosts check NAME` prints the reason and the message, exits 1 when not ready, and names the next step (`hosts trust`, with `--replace` for a changed key; never a command that trusts for you). `-o json|yaml` supported. No new top-level command.
- **Docs:** `docs/api/swagger.*` regenerated (additions only), `docs/cli/commands.md`, `docs/cli/spec/06-api-matrix.md`, `docs/ROADMAP.md` Phase 3, `docs/runbook.md`, `docs/SECURITY.md`.
- **Tests:** service (authorization, availability, no writes, concurrent check refused), handler over SQLite (401/403/503/400/404/200), authorization matrix entry, SSH test-server integration (trusted key verifies with no command run, changed key fails closed with zero auth attempts and the trusted key kept, approval-pending is not approved, address policy refuses a loopback dial), CLI (ready, not ready for three reasons, refusals, completion).
- **Checks run:** gofmt, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...` (full repo), `govulncheck ./...`, `make smoke`. Not run: PostgreSQL contract suite, gosec (tool/Go version mismatch), a real-server end-to-end `hosts check`.
- **Not done:** credential references/rotation, a stability promise for reason names, a per-user rate limit on checks.

## 2026-11-27 — 6.1: SSH host-key docs sync (branch ai/p6-ssh-host-check)

- **Docs only:** `docs/ROADMAP.md` Phase 3 now lists the shipped host-key workflow (scan, owner trust and replace, key-change audit and metric, fail-closed conditions) and keeps the real gaps (on-demand validation endpoint, credential references/rotation, reason-name stability). `docs/runbook.md` gains a "Host condition reasons" table taken from `internal/hostaccess/reconciler.go`. `docs/SECURITY.md` MITM row no longer says acquisition and rotation are missing.
- **Checks run:** `go test -race -count=1 ./internal/hostaccess/... ./pkg/sshclient/... ./pkg/netpolicy/...` pass (the ROADMAP said these tests had not been run). Not run: link checker, full suite.
- **Known limitations:** the reason names are documented as current behavior, not a stability promise; the `HostKeyRejected` action text is inferred from `classify` and not exercised by a test I ran.

## 2026-11-27 — 5.1: documentation sync (branch ai/p5-docs-drift)

- **Docs only:** `docs/architecture.md` known limitations now describe the agent gateway as built (`internal/agentgateway`, gRPC server, `internal/bootstrap/agentgrpc.go`; NATS is the only `Bus`), `RunSpec.Concurrency` as bounding parallel targets (`internal/operationworker/worker.go`, `detached.go`), and control-manager and operation-worker metrics as present. `docs/ROADMAP.md` re-dated and brought in line with shipped members, invitations, audit export/retention, bulk import (`hosts import`), execution and CLI state; the removed "no invitations" risk row is replaced by the real remaining audit gaps. `docs/adr/README.md` marks ADR-059 Implemented.
- **Checks run:** none applicable (docs only; statements checked against the cited code). Not run: link checker.
- **Known limitations:** other ROADMAP phase sections (3, 5) were not re-audited line by line; ADR-050 and ADR-031 statuses left unchanged.
## 2026-11-27 — 4.2: `hosts import FILE` CLI (branch ai/p4-bulk-host-import)

- **CLI:** `machinarchy hosts import FILE|-` registers up to 100 SSH hosts from YAML (`hosts:` list) or CSV (header row) through the 4.1 batch endpoint. File is capped at 1 MiB, unknown YAML keys/CSV columns are refused, each entry is checked like `hosts add` (name, `HOST[:PORT]`, tags, repeated names), env and access names are resolved before any write, and every problem is reported at once with nothing sent. Preview = server `validateOnly` call, shown per host; apply needs confirmation (`--yes`), `--dry-run` stops after the preview, `--skip-invalid` applies only the hosts that passed (otherwise any non-valid host stops the import). Create-only; exit 8/9 for partial/total failure. No command execution and no key trust; prints the `hosts trust --all-pending` next step.
- **API client:** `Client.CreateHostsBatch` plus result types (`internal/cli/api`). No new dependency (existing yaml.v3, encoding/csv).
- **Tests:** parser table and fuzz target `FuzzParseHostImport` (20 s run clean), command tests against an httptest server (apply, dry-run sends only validate-only, confirmation required, invalid stops/skips, bad file sends nothing, stdin), dry-run sweep and command-list updates.
- **Docs:** `docs/cli/commands.md`, `docs/cli/spec/06-api-matrix.md`.
- **Checks run:** gofmt, `go vet`, `golangci-lint run ./internal/cli/...` (0 issues), `go test -race ./...` (full repo), fuzz 20 s, `make smoke`. Not run: PostgreSQL contract, gosec, a real-server end-to-end import.
- **Not done:** progress for large files (limit is 100 per file), resumable/async import, upsert, agent hosts.

## 2026-11-27 — 4.1: batch host registration API (branch ai/p4-bulk-host-import)

- **Owner approved the API shape** (`POST /api/v1/managed/hosts/batch`, limit 100, create-only). Deviation: no new per-request chained audit event; each created host already writes a chained `resource.host.created` event in its own transaction, and the request adds a `host.batch_registered` slog line (actor, counts, names). Per-request chained event not built.
- **Controller:** `POST /api/v1/managed/hosts/batch` with `{validateOnly, hosts[1..100]}` (same item shape as single create). Items are independent (partial success, always 200 with `results[]` of index, name, status `created|valid|conflict|invalid|forbidden|error`, id, error). Create-only: an existing or in-request duplicate name (environment + case-insensitive name) is a `conflict`, never overwritten. `validateOnly` runs all checks and the existing-name lookup, writes nothing. A host bound to an Access Profile needs the owner, per item (`forbidden`); the caller needs inventory write. No command execution, no probe, no host-key trust. Cancelled context stops the loop and reports remaining items `cancelled`. Hosts are created sequentially through the existing store path. Validation errors are echoed (truncated to 200 chars); other errors use fixed messages.
- **Service:** `ManagedResourceService.CreateHostsBatch`. No migration.
- **Docs:** `docs/api/swagger.*` regenerated with `make api-docs` (unrelated enum reordering reverted by hand); `docs/cli/spec/06-api-matrix.md`.
- **Tests:** service (partial success, duplicates, validate-only writes nothing and reports existing, 0/101/100 sizes, reader/anonymous denied, operator profile binding forbidden per item, cancellation), handler over SQLite (401/403/400, preview, apply, re-run all conflicts), authorization matrix entry.
- **Checks run:** gofmt, `go vet`, `golangci-lint run ./...` (0 issues), `go test -race ./...`, `make smoke`, `govulncheck` pass. Not run: PostgreSQL contract suite, `make gosec` (tool/Go version mismatch), a 100-host benchmark.
- **Not done:** `hosts import` CLI and YAML/CSV (4.2), async jobs, upsert mode. `docs/ROADMAP.md` still claims batch registration was implemented before this step (stale; Phase 5).

## 2026-11-27 — 3.2: audit retention, `audit prune` with a verifiable checkpoint (branch ai/p3-audit-export)

- **Owner approved ADR-061 and its API shape.** Nothing is pruned unless an owner runs it; no scheduler; 30-day minimum age; archive first.
- **Controller:** `POST /api/v1/audit/prune` (human owner session; API tokens refused) with `{beforeId, archiveHeadHash, archiveCount}`. In one transaction, under the workspace audit lock, it re-walks the events below `beforeId` from the previous checkpoint, refuses when the chain is broken (400), when the newest event to remove is younger than 30 days (400), or when the caller's hash/count differ from the recomputed ones (409 `ErrAuditArchiveMismatch`). Otherwise it inserts a checkpoint (`audit_checkpoints`: newest removed id and hash, count, actor), deletes the range, and appends an `audit.pruned` event linked to the checkpoint when nothing else is left. `GET /api/v1/audit/verify` now starts at the latest checkpoint (first retained event must link to its hash) and reports it; appends continue from the checkpoint when no event remains.
- **Schema (migration 000005, SQLite and PostgreSQL):** `audit_checkpoints` with update/delete triggers; the `audit_events` delete trigger (a guard function on PostgreSQL) now allows deleting a row only when a checkpoint of the same workspace covers its id. UPDATE stays forbidden. A database administrator can still replace a checkpoint; documented (ADR-040 anchor still open).
- **CLI:** `audit prune --before-id N --archive FILE` reads an unfiltered, linked export, sends only the cutoff, head hash and count, and needs typed confirmation (`--confirm N`; `--yes` is not enough). `--dry-run` supported. `audit verify` prints the checkpoint. No new CLI dependency.
- **Docs:** ADR-061 (now Accepted, implementation notes) and index, `docs/cli/commands.md`, `docs/SECURITY.md`, `docs/runbook.md`, `docs/ROADMAP.md`, `docs/api/swagger.*` regenerated with `make api-docs` (unrelated enum reordering reverted by hand).
- **Tests:** store contract (SQLite): refusals leave nothing changed, partial or wrong archive, young events, broken chain, prune then verify, second prune from a checkpoint, prune of everything, new events keep chaining, retained events and checkpoints stay append-only, other workspace's rows cannot be deleted, altered or removed checkpoint is detected, prune racing appends; service validation and denial; handler mapping and owner-only guards; CLI (proof only on the wire, typed confirmation, dry run, unusable archives never reach the server, broken-chain archive, server refuses a partial archive, API token refused); authorization matrix and command tree updated.
- **Checks run:** gofmt, `go build ./...`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` (includes e2e and HA), `make smoke`, `make vuln` pass. Not run: PostgreSQL contract suite (migration 000005 and the guard function are untested on PostgreSQL), `make gosec` (tool/Go version mismatch), a real server.
- **Not done:** off-database anchor, scheduled or per-event-type retention, server-side streaming export, configurable minimum age. A very large prune holds the workspace audit lock for the walk.

## 2026-11-27 — 3.2: ADR-061 audit retention (docs only, branch ai/p3-audit-export)

- **Owner accepted the recommended defaults:** keep forever unless an owner prunes; explicit owner-only prune (30-day minimum cutoff); archive via `audit export` before delete, verified server-side; checkpoint row so `verify` starts from it; ADR-040 anchor stays open and the limit is documented; no scheduler yet; scope is `audit_events` only.
- **Added** `docs/adr/ADR-061-audit-retention-and-checkpoints.md` (Proposed) and its index row. Records the current facts it relies on: per-workspace chain, append-only triggers, `verify` walking from the first row.
- **Not implemented:** nothing in code. The prune endpoint, checkpoint table/migration, trigger exception, CLI `audit prune` and docs/SECURITY.md wording wait for owner approval of the API shape in ADR-061 section 8.
- **Checks:** docs only; no tests, link checker or builds run.

## 2026-11-27 — 3.1: CLI `audit list|verify|export` (branch ai/p3-audit-export)

- **Owner said "go"** after the blocker listed the open shape choices; I took the lowest-risk reading: **no new API or controller change**. The CLI pages through the existing owner-only `GET /api/v1/audit/events` (500 per page, `before_id`) and `GET /api/v1/audit/verify`.
- **CLI:** new top-level `audit` (16th) in the Everyday group: `audit [--action] [--limit]`, `audit verify` (non-zero exit when broken; prints the head hash), `audit export [--output FILE] [--action] [--max N]`. Export streams JSON lines newest first, checks each event's `prevHash` against the next older event's hash while streaming, and ends with a `{"summary":...}` line (`events`, `headId`, `headHash`, `oldestId`, `chainLinked`, `brokenAtId`, `truncated`). Bounded by `--max` (default 100000); `--output` is created 0600 with O_EXCL (never overwrites) and removed on failure; a broken chain exits non-zero after writing. Filtered exports skip the chain check. Owner-only: an API token is refused locally.
- **Docs:** `docs/cli/commands.md` (Audit trail section).
- **Tests:** list/verify, broken chain, paged export across 3 pages with summary, bound and truncation, broken-chain detection and filtered export, private non-overwritten output file, API token refused, command-tree test.
- **Checks run:** gofmt, `go build ./...`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...`, `make smoke`, `make vuln` all pass. Not run: Postgres contract, e2e/HA, `make gosec` (tool/Go version mismatch), a real server.
- **Not done:** server-side streaming export endpoint, retention (3.2), off-database anchor, denied-attempt events; export head hash is whatever the first page returned, so events appended mid-export are not included.

## 2.4: add a user without email, `members add|link` (2026-11-27, branch ai/p2-members)

- **Controller:** `POST /api/v1/members` (human owner session; username, optional email, role reader or operator) creates the account with a locked password hash (`!locked`, matches no password), its membership and a 24-hour one-time activation token (stored as a SHA-256 hash in `member_onboarding`, kind `add`) in one transaction with a `member.added` audit event; the response carries the token once (`Cache-Control: no-store`). `POST /api/v1/members/{id}/link` replaces the token (`member.link_reissued`) and is refused with 409 unless the account is a still-locked operator or reader of the caller's workspace, so it cannot reset a working account or an owner. The existing public `POST /api/auth/invitations/accept` also redeems activation tokens: the username must be the added one, the password is set only while the hash is still locked, `member.joined` is audited (source `onboarding`); a wrong username changes nothing and keeps the token. `docs/api/swagger.*` regenerated (enum drift reverted by hand).
- **CLI:** `members add USERNAME [--role] [--email]` and `members link USER` print the username and token once on stdout (or as a document with `-o json`), nothing is saved; owner role refused locally; API tokens refused locally. The invitee uses `login SERVER --invite` (2.5); its 404 hint now also covers the username.
- **No temporary passwords:** nobody chooses, sees or stores a password for another person. Email is only recorded; the add flow never sends mail.
- **Docs:** ADR-060 (status and 2.4 notes), `docs/cli/commands.md`, `docs/ROADMAP.md`, `docs/SECURITY.md`, `docs/architecture.md`, ADR index.
- **Tests:** store contract (`testAddMember`: duplicates leave nothing behind, locked hash, wrong username keeps the token, reissue kills the old token, reissue refused for activated/working/owner/other-workspace/unknown, a refused reissue leaves no usable token and a working password untouched, expiry, removed member's token useless, audit actions and chain, no secret in details), service, HTTP handlers (guards, error mapping, no token in error bodies, no-store), CLI (add then activate through `login --invite`, link, refusals), authorization matrix entries.
- **Checks run:** gofmt, `go build ./...`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` all pass (SQLite store contract and the authorization matrix included), `make smoke` OK, `make vuln` clean. Not run: Postgres contract, e2e/HA, `make gosec` (tool/Go version mismatch).
- **Not done:** email delivery of the activation token; web page; PostgreSQL contract suite not run for these paths; no real terminal or mail server.

## 2026-11-27 — 2.5: invitee CLI `machinarchy login SERVER --invite` (branch ai/p2-members)

- **CLI (owner chose the `login --invite` shape; no new top-level command):** `login --invite [--username NAME]` creates the account from an emailed token and signs in. On a terminal the token, the password and its repeat are hidden prompts and the username is asked; without one, stdin carries the token (line 1) and the password (line 2) and `--username` is required. Nothing secret is a flag. Mismatched passwords create nothing. A 404 gets one generic message (invalid, expired, used, replaced or revoked; ask for a new invitation); a 409 (taken username) says the token is still valid. `--invite` excludes `--with-token`, `--email`, `--password-stdin`. New `api.AcceptInvitation` (token and password only in the request body, no redirects followed, like `Login`).
- **Email text** now leads with `machinarchy login SERVER --invite`, keeping the `curl` line as the no-tool fallback. ADR-060 notes, `docs/cli/commands.md` and `docs/ROADMAP.md` updated.
- **Tests:** terminal flow (hidden prompts exactly token, password, repeat; no secret printed or saved; token only in the accept body; reuse refused), stdin flow (CRLF, username case kept), refusals (taken username keeps token usable, unknown token, missing username/token/password, password mismatch sends nothing, flag exclusions); the fake server in `authserver_test.go` gained the accept route and accounts.
- **Checks run:** gofmt, `go build ./...`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` all pass (CLI dependency allowlist test included), `make smoke` OK. Not run: Postgres contract, e2e/HA, `make gosec` (tool/Go version mismatch), a real terminal.
- **Not done:** add-user without email (2.4); web page; real mail server and PostgreSQL not exercised.

## 2026-11-27 — 2.3: email invitations, API and CLI `members invite|invites|revoke` (branch ai/p2-members)

- **Owner approved** the ADR-060 design ("let's"): email invitations, no temporary passwords. Status of ADR-060 is now Accepted for invitations; deviations are listed in its implementation notes (mail settings are bootstrap env settings; token in the email body with a `curl` line because there is no web page yet).
- **Controller:** `POST/GET /api/v1/members/invitations`, `DELETE /api/v1/members/invitations/{id}` (human owner session only; reader or operator role, never owner; 202 answer without id or token, identical for an address that already has an account) and public `POST /api/auth/invitations/accept` (token, username, password; creates the account with the invited role; generic 404 for an unknown, expired, revoked, used or replaced token; 409 for a taken username, which keeps the token valid). Token: 256-bit random, only its SHA-256 hash stored, 7 days, single use (the row is deleted first in the accepting transaction, so concurrent redemptions cannot both win), 100 pending per workspace, a new invitation for the same email replaces the old one. Audit events `member.invited`, `member.invite_revoked`, `member.joined` in the same transaction (no token or hash in details). If the email cannot be sent the invitation is revoked and the API answers 502; without mail 501. `docs/api/swagger.*` regenerated with `make api-docs` (unrelated enum reordering reverted by hand).
- **Mail:** `internal/mailer` (standard library `net/smtp`, no new dependency): STARTTLS required by default (or implicit TLS; `none` only for loopback hosts), TLS 1.2+, recipients validated as plain addresses before connecting, no header injection from names, SMTP errors never reach clients. Settings `MACHINARCHY_SMTP_HOST|PORT|TLS|USERNAME|PASSWORD_FILE|FROM` and `MACHINARCHY_PUBLIC_URL` (required once a host is set; password from a 0600 file).
- **Schema:** migration 4 `member_onboarding` (SQLite and PostgreSQL); the migration-count assertion in the store contract test is now 4.
- **CLI:** `members invite EMAIL [--role reader|operator]`, `members invites`, `members revoke ID` (owner session only; owner role refused locally). No new top-level command.
- **Docs:** `docs/operations.md` (mail settings), `docs/cli/commands.md`, `docs/architecture.md`, `docs/ROADMAP.md`, `docs/SECURITY.md`, ADR-060 and ADR index.
- **Tests:** store contract (replace, reuse, revoke, expiry, taken username keeps the invitation, role, audit contents and chain, cap, concurrent redemption), service (hashing, owner/role/email/injection refusals, existing account, delivery failure revokes, accept validation, human-owner guard), mailer against a fake SMTP server (message, injection, STARTTLS required, server down), config (`TestLoadMail`), HTTP handlers (guards, error mapping, public accept, no credential in answers), CLI (`members_test.go`), authorization matrix entries.
- **Not done / known limits:** the invitee has no CLI command yet (accepts with the `curl` from the email); no web page or fragment link; add-user without email (2.4); owner invitations; per-token rate limit; mail settings are not in runtime configuration or the secret store; PostgreSQL contract suite not run for the new table (needs `MACHINARCHY_TEST_POSTGRES_URL`); no test against a real mail server.

## 2026-11-27 — 2.2: ADR-060 member onboarding (branch ai/p2-members)

- **Added (docs only):** `docs/adr/ADR-060-member-onboarding.md` (Proposed) and its row in `docs/adr/README.md`. Decides two flows, email invitations and owner "add user", both through single-use hashed onboarding tokens delivered as links; no temporary passwords anywhere. Optional SMTP (secret in the secret store), audit events, owner-only issuing, role fixed at issue time.
- **Not implemented:** no API, CLI, migration or mailer yet (steps 2.3, 2.4). API shape and mailer settings still need owner approval.
- **Checks run:** none applicable (docs only; no doc/link checker run).

## 2026-11-27 — 2.1: owners can remove workspace members; CLI `members` (branch ai/p2-members)

- **Controller (owner approved the API shape, audit event chosen, self-removal allowed):** `DELETE /api/v1/members/{id}` (human owner session only; 204, 404 for a non-member or another workspace, 409 `ErrLastOwner`). `UserStore.RemoveWorkspaceMember` deletes the membership in one transaction with the last-owner check (one statement; Postgres advisory lock shared with role changes) and writes a hash-chained `member.removed` audit event (`previous_role`) in the same transaction; the member's API tokens go with the membership through the existing `ON DELETE CASCADE`. The account is kept. An owner may remove themselves while another owner remains. `MemberService.Remove` adds the owner/human guard. `docs/api/swagger.*` regenerated with `make api-docs` (only the new path).
- **CLI:** `machinarchy members` (list), `members role USER ROLE`, `members remove USER` (typed name or `--confirm NAME`; `--yes` is not enough; owner-only, API tokens refused locally). `api/members.go`, `commands/members.go`, catalogue messages `member.role_changed`/`member.removed`. The command adds a 15th top-level command (scorecard target 10, see Phase 9.1 deferred).
- **Docs:** `docs/cli/commands.md` (Members), `docs/ROADMAP.md`, `docs/architecture.md` limitation line.
- **Tests:** store contract (`member_removal_contract_test.go`: not found, wrong workspace, last owner, tokens gone, account kept, audit event, self-removal, concurrent owner removal keeps one owner), service, HTTP handler (guards, error mapping, 204), CLI (`members_test.go`), command-tree test updated.
- **Authorization matrix:** `internal/bootstrap/authz_matrix_test.go` gains `DELETE /api/v1/members/{id}` (owner human only; targets a throwaway member so later routes keep their operator).
- **Checks run:** gofmt, `go build ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./...` all pass (SQLite store contract included), `make smoke` OK. Not run: PostgreSQL store contract (needs `MACHINARCHY_TEST_POSTGRES_URL`; the new advisory-lock path is untested live), e2e/HA, real-terminal prompt.
- **Not done:** invitations (2.2, needs ADR); login session rows are not deleted on removal; they stop working at once because each request joins the membership (`GetSessionRole`, asserted in the store contract test).

## 2026-11-27 — Fix: flaky `TestWatchAppliesRevisionsFromOtherProcesses` (CI coverage job, release 0.0.3)

- **Fixed:** `internal/runtimeconfig/config.go`: `SnapshotManager.Run` returned `context canceled` when the context was cancelled while the initial `Reload` was still recording process status (the revision was already applied, so the test cancelled at once). Cancellation during the initial load is now a clean stop (`nil`), matching the loop's behavior.
- **Checks run:** `go test -race -count=20 -run TestWatchApplies ./internal/runtimeconfig` pass. Reproduced under CPU load (8 busy loops, `-cpu 1`): 4/40 failures without the fix, 0/40 with it. Not run: the full `make coverage`.

## 2026-11-27 — Fix: huge `Retry-After` overflowed to a negative pause (found by CI fuzz smoke; branch feat/task-first-cli-gateway-transport)

- **Fixed:** `internal/cli/api/errors.go`: `seconds * time.Second` wrapped negative for values above about 9.2e9 seconds, so `RetryAfter` could be negative; the value is now capped (24 h) before it is multiplied. Regression seeds added to `FuzzNewError` (`fuzz_test.go`); verified the seed fails on the old code (`retry-after out of range: -1s`) and passes now.
- **Checks run:** `go test -race -count=1 ./internal/cli/api/` pass. Not run: the 15 s `make fuzz` in full.
- **Known, not fixed here:** CI job "e2e" fails because CI builds the agent from `machinarchy-agent` `main` (`AGENT_REF`), which still uses NATS; the gateway-transport agent commit (1c1b3ee) is only on a local agent branch. It needs that agent change merged (or `MACHINARCHY_AGENT_REF` pointed at it) first.

## 2026-11-26 — 14.1: C-07 not built; docs say where the agent binary comes from (branch ai/p10-controller-gaps)

- **Decision (owner, option C):** no `GET /api/v1/agents/install`. The controller has no source for agent release data, releases are per platform in the agent repository, and the agent-repo `install.sh` (Q10) does not exist yet. No controller or CLI change; revisit as option A (operator-configured manifest, `.plan/14.1.md`) when `install.sh` exists.
- **Docs:** `docs/operations.md` ("Getting the agent binary": release location, per-tag `checksums.txt` and attestation verification, pointer to the agent's `systemd.md`/`INSTALL.md`); `docs/cli/commands.md` points there; matrix C-07 row marked decided.
- **Checks run:** none applicable beyond reading the agent repo's release workflow and `docs/deployment/systemd.md` to confirm asset names and URL pattern; no doc/link checker run. The `gh attestation verify` command line was not executed against a real release.

## 2026-11-26 — 13.1: C-09 agent list documented; `hosts revoke-agent NAME` finds the agent (branch ai/p10-controller-gaps)

- **Controller (owner approved A+B):** `GET /api/v1/agents` now has a typed response (`agents.agentList`/`agentView`, `docs/api/swagger.{json,yaml}` regenerated with `make api-docs`). JSON is unchanged except that `agentView` names its fields: same keys as before (`id, hostname, agentVersion, os, architecture, capabilities, leaseExpiresAt, registeredAt, lastSeenAt, revokedAt?, connected`), still no key material or lease id. Regeneration also reordered the `TargetState` enum; that unrelated drift was reverted by hand.
- **CLI:** `hosts revoke-agent NAME` without `--agent-id` takes the agent that used one of the host's enrolment tokens, ignoring revoked agents. It refuses (exit 2, naming the candidates) when there are none or several, and on servers whose tokens carry no host id. `--agent-id` still overrides; the typed-name confirmation is unchanged (`--yes` is not enough). Docs: `commands.md`, matrix C-09 row.
- **Tests:** `TestListAgentsShapeHasNoKeyMaterial`, `TestHostsRevokeAgentFindsTheAgentByHostName`, `TestHostsRevokeAgentRefusesWhenAmbiguousOrUnknown`.
- **Checks run:** gofmt, `go vet`, `go test -race -count=1 ./internal/transport/http/v1/... ./internal/cli/...` pass , `golangci-lint` (0 issues), `go test -race ./internal/bootstrap/...` pass (spec and authz matrix tests). Not run: Postgres tests, `make smoke`, e2e, a real controller with agents.

## 2026-11-26 — 12.1: test that `access` never echoes credential fields (branch ai/p10-controller-gaps)

- **Added:** `TestAccessShowNeverEchoesCredentialFields` (`internal/cli/commands/accessentries_test.go`): a server returning `password`, `privateKey`, `token` and a credential `value` in an access entry must not leak them, nor the secret id, through `access show` (table, json, yaml) or `access` list (table, json). Closes the Phase 7.4 gap "redaction not asserted". Test only; no behaviour change (the output is built from fixed fields).
- **Checks run:** gofmt, `golangci-lint run ./internal/cli/commands/...` (0 issues), `go test -race -count=1 ./internal/cli/...` pass. Not run: Postgres tests, `make smoke`, e2e.

## 2026-11-26 — 11.1: host-key condition messages name `hosts trust` (branch ai/p10-controller-gaps)

- **Changed:** `internal/hostaccess/reconciler.go`: the `HostKeyPendingApproval` and `HostKeyChanged` condition messages now say `machinarchy hosts trust NAME [--replace]` instead of the removed `machinarchy trust host`. Message text only; no behaviour or API shape change. `rescan_test.go` asserts both messages.
- **Checks run:** gofmt, `go vet ./internal/hostaccess/`, `golangci-lint run ./internal/hostaccess/...` (0 issues), `go test -race -count=1 ./internal/hostaccess/... ./internal/cli/...` pass. Not run: Postgres tests, `make smoke`, e2e.

## 2026-11-26 — 10.6: e2e tests use the gateway gRPC agent transport (branch ai/p10-controller-gaps)

- **Changed:** `test/e2e/{agent_test,rotation_test}.go`: the controller serves `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR` on a free port and agents get `MACHINARCHY_AGENT_SERVER_URL=http://127.0.0.1:<port>` (development) instead of the removed `MACHINARCHY_AGENT_NATS_*`/`_NAME`. The state-file assertion now checks that no NATS credential is stored. No controller code changed: the monolith already serves the gRPC listener (ADR-059); NATS remains only as the controller-side bus.
- **Checks run:** gofmt, `go vet ./...`, `golangci-lint run ./test/...` (0 issues), `go test -race -count=1 ./...` all pass, including both e2e tests against `../machinarchy-agent` (branch with commit 1c1b3ee). Not run: Postgres tests, `make smoke`.

## 2026-11-26 — Phase 10 closing check: authorization matrix entry for `/api/v1/version` (branch ai/p10-controller-gaps)

- **Fixed:** `TestRouteAuthorizationMatrix` failed because the new public `GET /api/v1/version` (10.4) had no matrix entry; added it as `public` in `internal/bootstrap/authz_matrix_test.go`.
- **Checks run:** `go test -race ./...` (full): everything passes except `test/e2e` `TestAgentEnrolsAndRunsCapabilitiesThroughMachinarchy` and `TestControllerSigningKeyRotation`; `internal/bootstrap` passes after the fix.
- **Known failure, not fixed:** the two e2e tests fail because the `machinarchy-agent` binary used rejects `MACHINARCHY_AGENT_NATS_URL`, `_NATS_CREDENTIALS_FILE` and `_NAME` ("unsupported settings are set"), i.e. the agent build does not match this controller's transport. Not caused by Phase 10 changes; needs an agent-side or test-harness decision. Not run: Postgres tests.

## 2026-11-26 — C-05/C-06: operation target cap decided as final at 200 (branch ai/p10-controller-gaps)

- **Decision (owner, option A):** `MaxOperationTargets` stays 200; C-06 (`summary` and `targets` endpoints) is not built. No controller behaviour changed. A raise would need C-06 and a 500/5,000-host load test; no such lab exists.
- **Changed:** matrix C-05/C-06, `docs/cli/commands.md` wording, a comment in `runutil.go`; new test `TestOperationTargetCapIsFinal` (200 accepted, 201 refused). The CLI refusal at 201 hosts was already tested (`runs_test.go`).
- **Checks run:** gofmt, `go vet`, `go test -race ./internal/domain/resource/ ./internal/cli/...`. Not run: Postgres tests, smoke, e2e, any load test (no lab).

## 2026-11-26 — C-11: server version and API range at `GET /api/v1/version` (branch ai/p10-controller-gaps)

- **Implemented (controller, additive):** public `GET /api/v1/version` (no auth, registered with the health routes) returns `{"version","apiMin","apiMax"}`; the range constants `buildinfo.APIMin/APIMax` (both 1) are new. No `X-Machinarchy-Version` header (owner-approved shape). `docs/api/swagger.*` regenerated.
- **Implemented (CLI):** only after a response fails to decode, the CLI asks the endpoint without a token; if the server's range does not overlap the CLI's it exits 4 with `incompatible server: this server speaks API version X (release R); this CLI supports Y`. A compatible, missing (404), unreachable or malformed answer keeps the previous wrong-shape / not-JSON messages; the server's release string is stripped to printable ASCII, 32 characters. Docs: `docs/cli/commands.md` ("Supported servers"), `06-api-matrix.md`.
- **Limitations:** compatible-range skew that still decodes is not detected; the check is not run on every call. K-04 "old commands keep working" stays unimplemented (no-legacy rule).
- **Tests:** `TestVersionEndpointIsPublicAndReportsRange`, `/api/v1/version` in the operational-routes table, `TestDecodeFailureNamesIncompatibleServer` (incompatible, compatible, 404, garbled; no token sent; control characters removed).
- **Checks run:** gofmt, `go build ./...`, `go vet`, `golangci-lint` on touched packages (0 issues), `go test -race ./internal/cli/... ./internal/transport/http/... ./cmd/...` pass, `make api-docs`, `make smoke`. Not run: whole-repo suite, Postgres tests, `test/e2e`.

## 2026-11-26 — C-03: `GET /api/v1/me` reports role, auth method and token details (branch ai/p10-controller-gaps)

- **Implemented (controller, additive):** `/api/v1/me` now also returns `role` (effective role), `authMethod` (`session` or `api_token`) and, for an API token, `tokenId`, `tokenName` and `expiresAt` (looked up in the caller's own tokens; left out if the lookup fails). No secret or hash is returned. A session returns no expiry. `docs/api/swagger.*` regenerated.
- **Implemented (CLI):** `whoami` (table, json, yaml) and `login --with-token` show the server's role, token name and expiry; what the server reports wins over what the CLI saved. An older server still gets "not reported by this server" / "Expires: unknown".
- **Limitations:** a session's expiry is still read from the saved credential or the session list. The `whoami` schema golden did not change (it is generated against an old-style server).
- **Tests:** `TestGetMeReportsRoleAndTokenDetails` (session, token, other tokens and hash absent, no lookup), `TestWhoamiShowsWhatTheServerReports`, `TestWhoamiOnAnOlderServerSaysNotReported`.
- **Checks run:** gofmt, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race` on `internal/cli/...`, `internal/transport/...`, `internal/domain/...`, `cmd/...`, `make smoke` pass. Not run: the whole repo suite, Postgres tests (no store change), `test/e2e`.

## 2026-11-26 — C-02: protected environments held by the server (branch ai/p10-controller-gaps)

- **Implemented (controller, additive API):** migration `000003_environment_protected` (SQLite and PostgreSQL) adds `environments.protected` (default false). `POST/PUT /api/v1/environments` take an optional `protected` (a `PUT` without it keeps the stored value; anyone with inventory write may protect, only the workspace owner may unprotect, else 403); environments are returned with `protected`. A change of the value is audited in the same transaction (`environment.protection_changed`, target `environment`). Guarded calls: run submit (by ids, rule or `--on all`), host update, move (source and target env), trust, and delete refuse with HTTP 409 `protected_environment_confirmation_required` (message lists the env names) unless the request carries `confirmEnvironment` naming every protected env touched, by exact name, for every principal including API tokens and `curl`. The field is a string or a list in the body; for `DELETE /managed/hosts/{id}` it is a repeated query parameter. Enforcement is in `ManagedResourceService` (`internal/service/protected_environments.go`) with the names carried in the context (`domain.WithConfirmedEnvironments`). `docs/api/swagger.*` regenerated.
- **Implemented (CLI):** the CLI reads `protected` from the server; `envs` shows `yes` (server) or `yes (local)` (old server); `envs add --protected` sends it and needs no local-guard consent when the server reports protection (an old server keeps the local guard and its warning); host commands and runs treat a server-protected env like the local guard (typed name or `--confirm-env`); the confirmed names are sent as `confirmEnvironment`; `--confirm-env` is repeatable; the 409 has its own Why/Next. `InventoryClient.CreateEnvironment` takes `protected`. Docs: `docs/cli/commands.md`, `04-security.md`, `06-api-matrix.md`.
- **Limitations:** host label changes (`PATCH .../labels`), environment rename and the agent-side/automatic host writes are not guarded. A host change not covered by the listed calls (for example host creation into a protected env) is not guarded. Existing scripts that mutate hosts of an env after it is protected now get 409. Old-server detection is "some environment reports `protected`".
- **Tests:** `TestProtectedEnvironmentsAreEnforcedByTheServer` (service: no/wrong/inexact name, two envs, bulk `All`, move in and out, trust, delete, reader checked first), `TestProtectedEnvironmentOverHTTP` (409 code, string and list), `TestUnprotectingAnEnvironmentIsOwnerOnly`, store contract test for the column and its audit events, CLI tests (`protectedenv_test.go`, API client confirm fields). Migration count test updated.
- **Checks run:** gofmt, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race ./internal/... ./cmd/... ./pkg/...` pass, `go test ./internal/cli/...` pass, PostgreSQL store/service/transport tests via `scripts/db/test-postgres.sh` pass, `make smoke` pass. Not run: `test/e2e` (known unrelated agent NATS-settings failure, see the C-01 entry), the HA suite.

## 2026-11-26 — C-01: every host belongs to an environment; `hosts add --env`, `hosts move` (branch ai/p10-controller-gaps)

- **Implemented (controller, additive API):** migration `000002_default_environment` (SQLite and PostgreSQL) creates an environment `default` in every workspace and moves hosts without one into it. `POST /api/v1/managed/hosts` and `PUT /api/v1/managed/hosts/{id}` accept an optional `environmentId`: on create, absent means `default`; on update, absent means unchanged, and a changed ID moves the host (inventory write is enough, like labels) as its own revision before the spec write. An unknown ID is 422 `invalid_request`; a stale revision is still 409. There is no way to clear an environment. `DELETE /api/v1/environments/{id}` is 409 while the environment has hosts; `default` cannot be deleted or renamed (409), its description can change. New service methods `CreateHostInEnvironment` and `UpdateHostInEnvironment` (the old ones use `default`/unchanged). `docs/api/swagger.*` regenerated.
- **Implemented (CLI):** `hosts add` (SSH and `--agent`) sends the active env (`--env` or `envs use`; none = server default); `hosts move NAME --env ENV` works, with the local protected-env confirmation for source and target; a server that ignores the env (older) is reported after create/move instead of silently succeeding. New `api.Client.MoveHost`. Docs: `docs/cli/commands.md`, `06-api-matrix.md`.
- **Deviations / limitations:** no "which env?" wizard question (the active env is used; the plan wanted the question restored). The domain still accepts environment 0 (legacy rows, tests); the service always resolves it to `default`, and the column stays nullable. A move plus spec change is two writes: a failure in between leaves the host moved with its old spec. A concurrent host create can still hit the FK when its environment is deleted (the delete check is not in the same transaction). Existing databases pick the change up with the new migration; a workspace created by raw SQL after migration has no `default` until one is added.
- **Tests:** `TestHostEnvironments` (service + SQLite: default, explicit, unknown, move, reader, stale revision, delete/rename guards), `TestHostEnvironmentOverHTTP`, `TestHostsAddEnvironment`, `TestHostsMove` (incl. old server); store contract tests updated for the `default` environment and the second migration.
- **Checks run:** gofmt, `go build ./...`, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race` on every package except `test/e2e` (pass; Postgres contract tests skipped: no `MACHINARCHY_TEST_POSTGRES_URL`). `test/e2e` agent tests FAIL: the installed agent binary rejects the old `MACHINARCHY_AGENT_NATS_*` settings the e2e harness sets (agent/Phase 8 mismatch, unrelated to this change; not fixed here). Not run: `make smoke`, the PostgreSQL migration.

## 2026-11-26 — Owner decisions: scorecard command count and keychain (branch ai/p8-gateway-transport)

- **Decided by the owner (docs only):** the scorecard target "10 top-level commands" counts the commands shown in the default `--help`, not Cobra's own `help`; today 14 are listed, and the plan is to remove `get` and group `secret` and `runtime-config` under one `admin` entry (not implemented yet, see PLAN.md step 9.1). Q5: the keychain backend does not ship in V1; credentials stay in the `0600` file and the limits are documented. Edited `07-brand.md` (scorecard row), `05-architecture.md` 4.4, `10-roadmap.md` Q5.
- **Not done:** the command changes themselves; no code changed. **Checks run:** none (docs only).

## 2026-11-26 — Small CLI findings F7.3-1..3, F4, F2 fixed (branch ai/p8-gateway-transport)

- **Implemented:** F7.3-1..3: new `internal/cli/removed.go` holds a table of the removed old commands and flags (`get|create|delete|label|trust|cancel|logs ...`, `config set-*`, `run -l/--all/--exclude/--selector`, `login --context`, `config set-credentials --token`). Using one is refused with exit 2 and `Error: "X" was removed`, with the replacement as the `Next:` line (for example `logs operation 1` now gives `machinarchy run ID --follow`, not `login`). Still no aliases and nothing is sent; unknown words that are not in the table keep the "closest command" suggestion. F4: when `login` also saves a device token it no longer says `Role: not reported by this server` (the device-token line states the role `whoami` shows); a session-only login still says it. F2: `hosts add` prints the repeat-without-questions command only when the host ended ready or waiting for its key, not after a "cannot connect" or "still checking" warning.
- **Tests:** `TestRemovedFormsNameTheReplacement` (7 forms), `TestOldTrustHostCommandIsGone` updated to expect the replacement. No test for the F4 login wording or the F2 twin suppression (not run).
- **Checks run:** gofmt, `go vet`, `golangci-lint run ./internal/cli/...` (0 issues), `go test -race ./internal/cli/... ./cmd/...` pass. Not run: `go test ./...`, `make smoke`, pty.
- **Limitation:** the removed-form match is by words anywhere in the arguments, so it only runs when Cobra already failed on the line; the table must be kept in step with removals.

## 2026-11-26 — Beginner test protocol added; test NOT run (branch ai/p8-gateway-transport)

- **Implemented:** `docs/cli/spec/M6-usability-protocol.md`: participants, clean setup, verbatim task, facilitator rules, what to record, pass/fail. Documentation only.
- **Not done:** the beginner test itself (A-01, release-blocking). It needs two real people who have never used Machinarchy; it cannot be done or simulated by Claude. A-01's time and comprehension stay unmeasured.
- **Checks run:** none (docs only).

## 2026-11-26 — Usability findings F3, F5, F6, F7, F9 fixed before the fresh-user test (branch ai/p8-gateway-transport)

- **Implemented:** F7: leaving the host-key prompt of `hosts add` (end of input, interrupt, wrong answer) prints `Next:  machinarchy hosts trust NAME`. F9: a run preview that reaches hosts outside any environment adds a line explaining `no env` (decision: explain, not require `envs use`, because hosts cannot be moved into an env until C-01). F3: the credential-send note says "over plain HTTP (not encrypted in transit)" on an `http://` server and "over HTTPS" otherwise. F5: `whoami` (table output only, not `-o json|yaml`) ends with `Next:  machinarchy`. F6: each fingerprint in the trust prompt shows its key type, e.g. `(ssh-ed25519)`.
- **Tests:** whoami Next assertion, `TestHostsTrustLabelsKeyType`, `TestSendNoteMatchesScheme`. No test for the F7 Next line or the F9 note (not run against a real prompt/run).
- **Checks run:** gofmt, `go vet`, `golangci-lint run ./internal/cli/...` (0 issues), `go test -race ./internal/cli/... ./cmd/...` pass. Not run: `go test ./...`, `make smoke`, pty.

## 2026-11-26 — Phase 8 step 8.6: RabbitMQ bus adapter spike (branch ai/p8-gateway-transport)

- **Implemented (spike, not wired):** `internal/agentgateway/bus/rabbitmq` implements `bus.Bus` on AMQP 0-9-1 (`rabbitmq/amqp091-go` v1.17.0, new dependency, confined to that package; `imports_test.go` now enforces it). One durable classic queue per agent with publisher confirms; results arrive on a topic exchange whose routing key carries the agent identity; `Next` uses a channel per delivery, so nack, ack and the ack wait (default 30s) all return unacknowledged commands to the queue in order; a dropped connection is re-established. The `bustest` contract passes on it unchanged. RabbitMQ was chosen over Kafka: a queue per agent with per-message ack and requeue fits the contract, a Kafka topic or partition per agent does not.
- **Not done / known limitations:** not selectable from config or `internal/bootstrap` (no config key; the spike only proves the interface). Idempotent publish is an in-process window, so it is not shared between controller replicas (NATS dedupes in the broker); production would need the broker-side deduplication plugin or a store. Classic queues only (no quorum queues, so no replicated HA); no Register/Renew handlers (the gRPC path carries them).
- **Checks run:** gofmt, `go vet` and `golangci-lint run ./internal/agentgateway/...` (0 issues), `go test -race ./internal/agentgateway/...` pass. The RabbitMQ contract ran against `rabbitmq:4` in Docker (both suites, all subtests pass, including redelivery after ack wait); it was not re-run after the final lint-only edit to the connection-closed branch (the package tests were, and skip without a broker). The test skips unless `MACHINARCHY_TEST_AMQP_URL` is set. Not run: Postgres tests, `make smoke`, e2e/HA.

## 2026-11-26 — Phase 8 step 8.5: CLI prints server URL + token only (branch ai/p8-gateway-transport)

- **Implemented:** `hosts enroll` and `hosts add --agent` build the install blob from the active server URL (`MACHINARCHY_AGENT_SERVER_URL`), the controller public key and the one-time token; no broker value, and the "not reported by this server" broker lines and install step are gone. `--nats-url`, `--nats-creds-file` and `--remember` are removed without aliases: they stay as hidden flags only so that using one is refused (exit 2, nothing sent) with the replacement named. `-o json|yaml` output gains `serverUrl`. Config fields `agent-nats-url`/`agent-bootstrap-creds` and their store methods are deleted (an old config file's unknown keys are ignored as before). Docs: `docs/cli/commands.md`, `M3-notes.md`, `06-api-matrix.md` (C-07 without broker fields).
- **Tests:** replaced the broker-flag tests with a blob-content test (server URL, token, keys, no broker text, token not repeated on stderr) and a refusal test for the three retired flags on both commands.
- **Checks run:** gofmt, `go vet`, `golangci-lint run ./internal/cli/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` pass, `make smoke` pass. Not run: A-02 against a live controller and agent, Postgres tests.
- **Known limitation:** the URL in the blob is the CLI's API server URL; the gateway's gRPC listener is separate in 8.3 (dedicated port) so a deployment must route it behind the same URL.

## 2026-11-26 — Phase 8 step 8.4 (controller side): real-agent compatibility test (branch ai/p8-gateway-transport)

- **Implemented:** `internal/agentgateway/server/compat_test.go`, test only, no production change. `TestRealAgentBinaryAgainstGateway` runs the `machinarchy-agent` binary built from the sibling repository against the real gateway and gRPC service of 8.3 (memory bus): the agent enrols with only a server URL, token and controller key, runs a command and returns its result, then after a restart without a token receives a command that was queued while it was down. It skips unless `MACHINARCHY_AGENT_BIN` names the binary.
- **Agent side** (repo `machinarchy-agent`, same step): gRPC client transport, NATS removed; see its `ChangeLogAI.md`.
- **Checks run:** the compat test passes with `-race` against the agent built at the 8.4 commit; `go vet` and `golangci-lint` on `internal/agentgateway/server` (see the final report). Not run: Postgres, `make smoke`, full suite beyond the gateway packages.
- **Known limitations:** the test uses plaintext loopback gRPC (TLS verification is covered in the agent repository's tests); CI does not yet build the agent binary to run it.

## 2026-11-26 — Phase 8 step 8.3: agent-facing gRPC service with lease credentials (branch ai/p8-gateway-transport)

- **Implemented:** new `internal/agentgateway/server` (gRPC `machinarchy.agent.v1.AgentGateway`: `Register`, `Renew`, `SendResult` unary and a bidirectional `Commands` stream). Bodies are the existing signed `agentv1` envelopes carried as raw bytes (custom codec, no protobuf schema). Stream identity comes from a signed lease-bound open request (renewal-shaped, current lease ID, clock skew checked), so a copied lease ID alone does nothing; results need a live lease and the agent ID in the signed body must verify against that agent's key. Commands are sent one at a time and acknowledged on the stream (unacknowledged or dropped streams redeliver, order kept); a revoked agent's stream is closed and an expired lease is refused. A new stream for the same agent replaces the old one. Limits: 512 KiB messages, 10000 open streams, per-client and per-agent rate limits.
- **Supporting changes:** `bus.Bus` gained `Next` (implemented by the NATS and in-memory adapters; the contract suite also runs through it); gateway gained transport entry points in `transport.go`; config keys `MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR`, `_GRPC_CERT_FILE`, `_GRPC_KEY_FILE` (TLS required in production, off when unset); `internal/bootstrap/agentgrpc.go` serves it as a worker on its own listener; `google.golang.org/grpc` is now a direct dependency (already in the module graph); `docs/operations.md`.
- **Deviations:** (1) served on a dedicated listener, not on the API port, because the API server's write timeout would cut long-lived streams and it terminates no TLS itself; (2) the service definition lives in the controller package, not in `machinarchy-agent/protocol/agentv1` (that repo is not touched; 8.4 mirrors it); (3) a request that gets no answer on NATS gets a generic gRPC `InvalidArgument`/`Unauthenticated` here; (4) the lease credential is the existing lease ID plus the agent-key signature, not a new token type.
- **Known limitations:** the NATS agent path, per-agent NATS JWTs and `MACHINARCHY_AGENT_GATEWAY_NATS_*` remain until the agent client (8.4) and CLI (8.5) land; a captured stream-open request can be replayed within the 2 minute skew window by someone who can also break TLS; no real-agent compatibility run (needs 8.4).
- **Tests added:** `internal/agentgateway/server` (e2e with a fake agent over gRPC; offline queue and redelivery; reused, expired, revoked and wrong-hostname tokens; wrong lease, stale request, copied lease with another key, expired lease; revocation closes an open stream; agent A never receives B's commands or writes B's results; oversize message, flood, result rate, stream bound and replacement; no token or lease in logs), config tests for the gRPC settings, bus contract via `Bus.Next`.
- **Checks run:** gofmt, `go vet ./...`, `golangci-lint run` on agentgateway, bootstrap and config (0 issues), gosec on agentgateway and bootstrap (no findings), `go test -race -count=1 ./...` (all packages pass, including `test/e2e` and `test/ha`). Not run: Postgres store tests, `make smoke`, real agent, multi-node HA over gRPC.

## 2026-11-26 — Phase 8 step 8.2: agent gateway uses a `Bus` interface with a NATS adapter (branch ai/p8-gateway-transport)

- **Refactor, behavior unchanged:** `internal/agentgateway` no longer imports nats-io (except `natsjwt.go`). New `bus` package (`Bus`: Serve, EnsureAgent, Publish, Ready), `bus/nats` (the moved JetStream code: stream, per-agent durable consumer AckWait 30s / MaxDeliver 20, publish with message-ID dedupe, inbox prefix, result subject to agent identity), `bus/memory` (in-process bus) and `bus/bustest` (shared contract). `Config.NATSURL`/`NATSOptions` are replaced by `Config.Bus`; `internal/bootstrap/agents.go` builds the NATS adapter. Register, renew and result handling is now transport-neutral byte handlers in the gateway (the base for the gRPC front in 8.3).
- **Deviations:** the interface lives in `internal/agentgateway/bus` (not `agentgateway/bus.go`) to avoid an import cycle with the adapter; no adapter config key was added because there is only one adapter. The NATS adapter does not test ack-timeout redelivery (fixed 30s); the in-memory bus does.
- **Tests added:** contract suite run against the in-memory bus and the NATS adapter (order, offline queue, isolation, idempotent message ID, nack redelivery, result identity), plus a test that nats-io is imported only in `bus/nats` and `natsjwt.go`.
- **Checks run:** `go build ./...`, `go vet ./...`, `golangci-lint run` on agentgateway and bootstrap (0 issues), `go test -race -count=1 ./internal/agentgateway/...`, `go test -race ./test/e2e/...`, `go test -race ./test/ha/...` and `go test ./internal/...` pass. Not run: Postgres store tests, real agent, multi-node HA beyond the harness.

## 2026-11-26 — Phase 8 step 8.1: ADR-059 gateway-only agent transport (branch ai/p8-gateway-transport)

- **Docs only (planned, not implemented):** added `docs/adr/ADR-059-agent-gateway-transport.md` (status Accepted, owner approved) with the owner's answers to Q7-Q10 (no legacy NATS agents, gRPC, current delivery guarantees kept, owner tags the protocol release), the transport-neutral flow, a kept/changed/dropped table of current guarantees and a threat list. Linked from `docs/adr/README.md` and `docs/architecture.md`.
- **Known limitation:** the agent-repo spec (`agentv1/doc.go`, `transport.md`) is not written; that repo had uncommitted changes that are not part of this work. No code changed.
- **Checks run:** none applicable (docs only; no doc or link checker in the repo was run).

## 2026-11-26 — CLI Phase 7 final review report (branch ai/p7-final-review)

- **Docs only:** added `docs/cli/spec/M7-review.md`: verification, audit re-check, breaking changes, security evidence, A-01 and scorecard status, open findings (F7.3-1..3, F3, F9), controller work (C-01, C-02, C-03, C-05/06, C-07, C-09, C-11), next steps. No code changed; A-01 time and fresh-user comprehension remain unmeasured.
- **Checks run:** in this phase gofmt, build, vet, golangci-lint, `go test -race ./...` (7.1) and the security tests and fuzz seeds under `-race` (7.4) pass. Not run: Postgres tests, pty layers, SSH lab automation, real agent, live HA, Windows.

## 2026-11-26 — CLI M6 step 6.9: scorecard re-measured; stale unreachable-server hint fixed (branch ai/p6-automation-docs-hardening)

- **Behavior changed:** the "cannot reach the API server" hint named `machinarchy config get-contexts`, a command removed in M2. It now says `machinarchy whoami` shows the server and `--server` changes it (`internal/cli/api/client.go`, test in `client_test.go`).
- **Docs:** `docs/cli/spec/M6-notes.md` section 6.9: each scorecard row with command output or test names. Targets missed or unmeasured: 14 top-level commands vs 10, no typo suggestion at depth 2, no `Why:` on the unreachable error, two concepts (server, environment), A-01 time unmeasured. Spec targets were not changed.
- **Checks run:** gofmt, `go vet ./...`, `golangci-lint run ./...` (0 issues), `go test -race -count=1 ./...`, `make smoke` all pass. Not run: Postgres tests, pty layers, SSH lab automation, real agent, Windows.

## 2026-11-26 — CLI M6 step 6.8: owner session recorded (branch ai/p6-automation-docs-hardening)

- **Docs only:** `docs/cli/spec/M6-usability.md` gets a partial record of the owner's lab run (login to `uptime` on web-01 succeeded) and findings F9 (`no env` in the run header with no environment selected) and F10 (brand line unverified). Time and exact outputs were not recorded; A-01 stays unmeasured and the human fresh-user session is still owed. No code changed; no checks run.

## 2026-11-26 — CLI M6 finding F8: first host key is trusted by typing yes (branch ai/p6-automation-docs-hardening)

- **Behavior changed (owner decision):** `hosts trust` and `hosts add` on a terminal now trust a first SSH host key when the person types `yes` or `y` (Enter or `no` skips). Before, the first 8 characters of the fingerprint were required, which does not scale to many hosts. Unchanged: the `--yes` flag never approves a key; without a terminal `--fingerprint` or `--trust-fingerprint` is still needed; a changed key (`--replace`) still needs the typed prefix and the host name. Security trade-off: typing `yes` is easier to do without comparing the key.
- **Areas:** `internal/cli/commands/{hoststrust,hostsadd}.go`, their tests, `docs/cli/{README,commands}.md`, `docs/cli/spec/{02,03,04,07,09,M6-usability}`.
- **Checks run:** gofmt, `go vet`, `go test -race` for `./internal/cli/... ./cmd/...` pass; golangci-lint on `./internal/cli/...` 0 issues. Not run: full suite, smoke, a real-terminal session. `04-security.md` was edited for this decision; the owner should re-read it.

## 2026-11-26 — CLI M6 finding F1: name the network policy when a host target is denied (branch ai/p6-automation-docs-hardening)

- **Behavior changed:** when the controller's SSH target policy denies an address or port, the host's Ready condition now has reason `TargetNotAllowed` and a message naming `MACHINARCHY_SSH_ALLOW_LOOPBACK`, `_ALLOW_PRIVATE`, `_ALLOWED_CIDRS` and `_ALLOWED_PORTS`. Before, it was a bare `ConnectionFailed`. The CLI lists such a host as "cannot connect". Areas: `internal/hostaccess/reconciler.go`, `internal/cli/commands/hostsgroup.go`, `docs/cli/user-full-guide.md`, `docs/cli/spec/{02-commands,06-api-matrix,M6-usability}.md`.
- **Tests:** `failure_reason_test.go` (new), `TestHostsListMapsReadiness` extended. Checks run: gofmt, `go vet` and `go test -race -count=1` for `./internal/hostaccess/... ./internal/cli/...` pass; live check on a default-policy controller shows the new message.
- **Not run:** golangci-lint, full suite, Postgres, API docs/OpenAPI check for the new reason string. Other findings F2-F7 are unchanged.

## 2026-11-26 — CLI M6 step 6.8: scripted walkthrough (branch ai/p6-automation-docs-hardening)

- **Docs only:** `docs/cli/spec/M6-usability.md`. A scripted run by Claude of the A-01 flow on a throwaway controller and the SSH lab: login, hosts add, key trust, run all work. Seven findings listed; F1 (loopback/ports denied by default, message does not say so) blocks a fresh lab run.
- **Limitation:** this is not the human fresh-user test. Time and confusion were not measured; A-01's pass criteria are unmeasured. No code changed, no automated tests run.

## 2026-11-26 — CLI M6 step 6.7 follow-up: S-series mapping (branch ai/p6-automation-docs-hardening)

- **Tests added:** `TestRunJSONOutputIsEscaped` (S-17) in `commands/runsops_test.go`.
- **Docs:** `M6-notes.md` maps S-02/04/05/10/11/12/15/17/18/19/20/21/29 to existing tests by reading them. S-16 needs a pty (not run); S-31 not applicable until the CLI consumes server install info.
- **Limitations:** mapping is by reading, not by per-ID execution; non-S unmapped IDs remain. Checks run: gofmt, golangci-lint 0 issues, `go test -race -count=1 ./internal/cli/... ./cmd/...` pass.

## 2026-11-26 — CLI M6 step 6.7: full acceptance run report (branch ai/p6-automation-docs-hardening)

- **Docs only:** `docs/cli/spec/M6-notes.md` section 6.7. Checks run, all pass: gofmt, `go vet ./...`, golangci-lint (0 issues), `go test -race -count=1 ./...`, `make smoke`, `make vuln`.
- **Findings:** 70 of 179 acceptance IDs are not referenced by ID in test code (listed in the notes), including several S-series IDs; they are reported as unmapped, not passing. A-01 not run (6.8).
- **Not run:** Postgres, pty layers, SSH lab, real agent/NATS, Windows.

## 2026-11-26 — CLI M6 step 6.6 follow-up: CLI fuzz targets in `make fuzz` (branch ai/p6-automation-docs-hardening)

- **Changed** `mk/checks.mk` (owner approved): `FUZZ_TARGETS` now lists the seven `internal/cli` fuzz targets, so `make fuzz` and the CI fuzz smoke run them. Checks run: `make fuzz FUZZTIME=3s` pass. Not run: CI itself.

## 2026-11-26 — CLI M6 step 6.6: hardening (branch ai/p6-automation-docs-hardening)

- **Tests added:** fuzz targets `FuzzReadDocument` (`internal/cli/config/fuzz_test.go`), `FuzzNewError` and `FuzzDecodeResponse` (`internal/cli/api/fuzz_test.go`); the sanitiser, target parser and normaliser fuzz targets already existed. No code under test changed.
- **Docs:** `docs/cli/spec/M6-notes.md` section 6.6: security review against T1..T16 with test evidence, scan results, and why R+1 removal stubs are not prepared (no-legacy rule).
- **Limitations:** the CLI fuzz targets are not in `FUZZ_TARGETS` (`mk/checks.mk`), so `make fuzz` and CI do not run them; wiring needs owner approval. Checks run: each new target 20 s and each existing CLI target 10 s fuzzing, `make vuln` (no unaccepted vulnerabilities), gofmt, golangci-lint, `go test -race -cover ./internal/cli/... ./cmd/...`, `go test ./...` (see result in the step report). Not run: smoke, pty, Postgres.

## 2026-11-26 — CLI M6 step 6.5: documentation (branch ai/p6-automation-docs-hardening)

- **Docs:** README "Five-minute path"; new `docs/cli/ci.md` (CI and scripts), `docs/cli/migration.md` (old to new, no aliases, behaviour changes), `docs/cli/messages.md` (generated from the message catalogue); `docs/cli/user-full-guide.md` rewritten for the current commands (lab hosts, ports and key paths taken from `deployments/testing`); `docs/cli/README.md` links and a pointer that the spec is a design record. One synopsis line in `commands.md` made a real example.
- **Tests added:** `commands/docs_test.go` `TestDocsExamplesParse` (every `machinarchy ...` line in `sh`/`bash` fences of the README and `docs/cli/*.md` is accepted by the command's parser; 20+ lines required); `msg/docs_test.go` `TestMessagesDoc` (fails when `messages.md` differs from the catalogue; `-update` rewrites it).
- **Limitations:** the guide has no recorded output (it was not re-run against the lab, so no output is claimed); the doc test checks parsing, not that the commands succeed. `troubleshooting.md` stays hand-written; the generated page is `messages.md`. Checks run: gofmt, vet, golangci-lint 0 issues, `go test -race -cover ./internal/cli/... ./cmd/...` pass; not run: `go test ./...`, smoke, the lab guide itself.

## 2026-11-26 — CLI M6 step 6.4: install and upgrade docs (branch ai/p6-automation-docs-hardening)

- **Docs only:** `README.md` section "Install the CLI" (checksum and attestation verification, `machinarchy version`, upgrade procedure); pointer in `docs/cli/README.md`. Verified against `.github/workflows/release.yml`: `publish-assets` already builds linux/darwin amd64/arm64, writes `checksums.txt` and attests; no workflow or script was changed.
- **Not done:** Windows build (Q6, owner decision, documented as not published); `--version` flag does not exist (not added); agent protocol pin waits for `protocol/v0.1.0` (agent repo only has `v0.0.1`). Checks: no doc link checker in the repo; none run.

## 2026-11-26 — CLI M6 step 6.3: version-skew messaging and C-11 proposal (branch ai/p6-automation-docs-hardening)

- **Changed** `internal/cli/api/client.go`: a response that is valid JSON of the wrong shape now says "Update the CLI" (exit 4); text that is not JSON keeps the "check the address" hint. Test `TestDecodeFailureSaysWhetherToUpdateOrCheckTheAddress`.
- **Docs:** `docs/cli/commands.md` "Supported servers" (same release); `docs/cli/spec/M6-notes.md` holds the C-11 proposal (`GET /api/v1/version`). **No controller change was made**; it needs owner approval.
- **Limitations:** the CLI cannot compare versions (O-20 not implemented); a wrong-shape answer can also come from a proxy. K-04 (old commands keep working) stays unimplemented by the no-legacy rule.

## 2026-11-26 — CLI M6 step 6.2: CI behaviour tests and docs (branch ai/p6-automation-docs-hardening)

- **Added** `commands/ci_test.go`: N-04/N-05 sweep (every prompting command exits 2 naming a flag, with no terminal and with `--no-input`, sending nothing that changes), N-06 (`MACHINARCHY_TOKEN/SERVER/NO_INPUT/OUTPUT` honoured, config dir stays empty), N-07 (JSON error on stderr, stdout empty), N-08 (`hosts -q`), S-30/N-09 (`--dry-run` on every changing command sends no non-GET request). N-03 already existed (`errors_test.go`). No production code changed: the audit (`.plan/6.2.md`, local) found no gap in behaviour.
- **Docs:** `docs/cli/commands.md` section "Scripts and CI".
- **Limitation:** only `run` previews under `--dry-run`; other changing commands refuse the flag (exit 2), so the S-30 "prints the preview" part is not implemented. `-q` is tested for `hosts` only, not `run -q` or `tokens create -q` here (`run -q` is covered in `runs_test.go`).

## 2026-11-26 — CLI M6 step 6.1: schema goldens for `-o json`/`-o yaml` (branch ai/p6-automation-docs-hardening)

- **Added** `commands/schema_test.go` and goldens `commands/testdata/schema/*.txt` (key path + type per output) for `hosts`, `hosts show`, `envs`, `access`, `access show`, `tokens`, `whoami`, `run`, `run ID`, home and `version`. Tests: N-01 a promised key that is gone or retyped fails (new keys allowed); N-02 the same command twice is byte-identical (JSON and YAML) for outputs that do not carry the clock; the check itself is tested against removed/renamed/retyped keys; YAML paths must exist in JSON. `-update` rewrites the goldens.
- **Docs:** `docs/cli/commands.md` section "Output compatibility". No code behaviour changed.
- **Finding (not changed):** `-o json` prints a zero `lastSeenAt` (`0001-01-01T00:00:00Z`) on observed host keys, `-o yaml` omits it (`omitempty` differs). Left as is: changing it would alter a documented key.
- **Limitations:** run list, tokens, home and version are shape-only (the fakes or the output carry the clock, map order or build data). Not pinned: `config show`, `hosts add`, `hosts enroll`, `tokens create`, `secret`, `runtime-config`.

## 2026-11-26 — CLI M5 step 5.5: lore guard, completion hint, plain audit (branch ai/p5-home-brand)

- **Added** one-time completion hint: the first interactive `login` prints `hint.completion` on stderr (points at `machinarchy completion --help`; `completion install` does not exist). Remembered per computer in the config (`hints:`, `Store.HintSeen/MarkHintSeen`); skipped with `--plain`, `-q`, or no terminal.
- **Added tests:** U-04 `TestLoreTextAppearsOnlyInTheCatalogue` (no lore line in any CLI source outside `msg`), complements the existing allowlist and renderer tests; U-05 `TestPlainHelpIsASCIIForEveryCommand` (help of every visible command under `--plain`); login hint tests (once, stderr, none on pipe or `--plain`). Docs: `docs/cli/commands.md`; `docs/cli/spec/M5-notes.md`.
- **Limitations:** plain audit covers help and catalogue messages, not every command's data output; inline `fmt.Errorf` and prompts are not catalogued, so lore there is guarded only by the source scan. No pty run.
- **Checks run:** gofmt (clean), `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (pass), `go test ./...` (pass), `make smoke` (OK). Not run: pty/colour look, Postgres, SSH lab.

## 2026-11-26 — CLI M5 step 5.4: help layout, examples, "did you mean" (branch ai/p5-home-brand)

- **Changed** help: commands are grouped Get started (login, hosts, run), Everyday (access, envs, tokens), Account (whoami, switch, logout), Advanced (get, runtime-config, secret, version, help) in `commands/registry.go`; a usage template (`internal/cli/help.go`) puts `Examples:` last, adds "Run 'machinarchy COMMAND --help' for details." and a tab-completion line on the root (`machinarchy completion --help`; `completion install` does not exist yet). "Available Commands" is now "Commands". Root got examples.
- **Added** `internal/cli/suggest.go`: an unknown command at any depth names the closest command (`Why:`) and the full corrected command line (`Next:`); nothing close keeps `<path> --help`. Cobra's own distance default only applied at the root, so it is set for the searched command.
- **Added** `Example` to `get`, `get agent-tokens`, every `runtime-config` and `secret` command and `access agent-tokens`.
- **Tests:** U-02 `TestEveryCommandHasParsableExamples` (every visible command incl. root; each example line parsed by the command's own parser), `help_test.go` (suggestions at three depths and after a flag, group order, Examples last), existing group test updated for "Commands:". Docs: `docs/cli/commands.md` ("Help and typos").
- **Limitations:** hidden `config` and `completion` have no examples (exempt). Suggestions cover commands only, not flags (Cobra reports unknown flags without a suggestion). The corrected line replaces the first argument equal to the typo.
- **Checks run:** gofmt (clean), `go vet ./internal/cli/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass). Not run: `go test ./...`, `make smoke`, pty/colour look, Postgres.

## 2026-11-26 — CLI M5 step 5.3: catalogue applied to plain status lines (branch ai/p5-home-brand)

- **Changed** plain status sentences in `internal/cli/commands/` now come from the catalogue and print through `printMessage`/`printMessageTo` (new, `envs.go`): empty lists, secret created/retired, key trusted and trust summary, "not signed in to SERVER", host registered, the `hosts add` waiting lines and the fingerprint note. New `msg` IDs: `list.no_hosts`, `list.empty`, `secret.*`, `host.registered`, `host.no_pending`, `host.key_trusted`, `host.trust_summary`, `host.waiting_*`, `host.fingerprint_note`, `auth.not_signed_in_server`. Output text is unchanged except that the fingerprint note now puts the `ssh-keygen` command on a `Next:` line.
- **Breaking (CLI, no alias by owner rule):** `hosts` and `hosts trust --all-pending` flag `--selector` is now `--tagged` (`-l` unchanged); `-l SELECTOR` in usage is `-l TAGS`. Help for `secret rewrap` says "run data" instead of "Operation data". Docs updated: `docs/cli/commands.md`, `docs/cli/README.md`, `docs/operations.md`.
- **Added tests:** U-03 `commands/vocabulary_test.go` (no forbidden word in name, help, examples or flag usage of any visible command); U-06 `msg` test that every success message has a `Next:` line or is on an explicit exception list.
- **Not changed (known limitation):** data rows and tables (`hosts show`, `run` preview, home rows, enrolment blob), progress fragments and prompts stay inline; error text built with `fmt.Errorf` in `commands/` is not yet in the catalogue.
- **Checks run:** gofmt (clean), `go vet`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass). Not run: `go test ./...`, `make smoke`, pty/colour look, Postgres.

## 2026-11-26 — CLI M5 step 5.2: logotype (branch ai/p5-home-brand)

- **Added** `ui.Style.Logotype()` (`internal/cli/ui/logotype.go`: ◆ tree with accent/bold/dim roles, ASCII `*` form for non-UTF-8 locales, empty in `--plain`) and `Factory.Logotype(w)`, which returns it only when `w` is a terminal and plain output was not asked for. Shown by `version` (text output), the home screen when not signed in, and the first `login` when no server is saved (on stderr). Never in `-o json/yaml` or on a pipe.
- **Already in place before this step** (verified, not rewritten): the 16-colour palette, symbol set with ASCII words, `NO_COLOR`, `TERM=dumb`, locale detection and plain mode in `ui/style.go`.
- **Deviations:** `machinarchy --version` does not exist (only the `version` command); documenting/adding it stays in step 6.4. Spec 07-brand.md section 4 says plain mode prints the tagline only, section 6 says no logotype; section 6 was followed (nothing printed in plain mode).
- **Tests:** `ui/logotype_test.go` (goldens rich/ASCII/plain, N-11, N-12, U-05, U-07 width, colour roles); `version` output to a pipe has no logotype or escape codes (N-10).
- **Checks run:** gofmt (clean), `go vet ./internal/cli/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass). Not run: `go test ./...`, `make smoke`, a pty/real-terminal look at the colours.

## 2026-11-26 — CLI M5 step 5.1: the home screen (branch ai/p5-home-brand)

- **Added** the state-aware home screen for bare `machinarchy` (`internal/cli/commands/home.go`, hooked in through the new `cli.Options.Home` in `root.go` and `cmd/machinarchy/main.go`; a mistyped word is still "unknown command" and `--help` still prints help). It shows not signed in, expired or refused credential (exit 3), unreachable server (exit 4), no hosts, attention needed and healthy, with the suggestion priority of `03-ux.md` section 1 (key changed, waiting for key, cannot connect, no hosts, otherwise a `run --on TAG -- uptime` example), and `-o json` with a `state` field. It makes `/me`, the hosts list (first 500, scoped to the active env) and the last two runs in parallel with a 3 s limit each; a failing request degrades one line. Host and server text is sanitised; no credential is printed or sent anywhere else.
- **Added** four `home.*` messages to the catalogue. Docs: `docs/cli/commands.md` ("Home screen").
- **Deviations from the spec transcript:** "Last runs" omits the command text (one request per run would break the 3-request budget); the session end comes from the saved credential instead of `GET /sessions`; at most 500 hosts are counted ("first 500 counted"); the lore allow-list in `msg_test.go` gained `home.not_signed_in` (the spec's own lore line). Not signed in also exits 3 (spec only fixes expired at 3).
- **Tests:** `commands/home_test.go` covers every state, the suggestion priority per fixture (U-10), expired = exit 3 and no request sent (B-04), pipe output without ANSI (N-10), `--plain` and `LANG=C` ASCII only (U-05, N-12), env scoping of the host request, slow-request budget, one-line degradation, sanitised host names, JSON document, typo and `--help` behaviour.
- **Checks run:** gofmt (clean), `go vet ./...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; commands 82.7 %), `go test ./...` (all pass). Not run: `make smoke`, a pty/real-terminal look at the colours, a real controller, Postgres tests.

## 2026-11-26 — Docs: AI workflow block in AGENTS.md; M3 and M4 approved by the owner

- **Added** an "AI workflow" section to `AGENTS.md` (local-only `PLAN.md`/`.plan/`, one step per run, narrow reads, no unverified check claims). The owner approved M3 (envs, access, hosts) and M4 (runs) in code; M5 is next. Docs only, no code changed.
- **Checks:** none applicable (documentation only); no tests run.

## 2026-11-26 — CLI M4: the `run` command (branch ai/p3-envs-access-hosts)

- **Added** the single `run` command (`internal/cli/commands/run*.go`): `run --on TARGET [--except TARGET] -- PROGRAM`, `--do CAPABILITY [KEY=VALUE...]` / `--input-json`, `run` (list), `run ID` (grouped result), `run ID --host NAME [--stream] [--raw] [--follow]`, `--follow`, `--retry-failed [--include-unknown] [--include-cancelled]`, `--cancel [--no-wait]`, `--detach`, `--timeout`, `--concurrency`, `--wait-timeout` (exit 5), `--no-groups`, `--groups N|all`, `--fail-on-drift`, `--dry-run`, `-q`, `-o json|yaml`. It waits by default and detaches with `--detach` or a timeout above 15 minutes. Exit codes 0 / 8 (some failed) / 9 (all failed) / 5 / 130 come from the M1 aggregator (`group.ExitFor`).
- **Added** `internal/cli/target`: the `--on` / `--except` parser (names, `web-*` globs expanded over the hosts in scope, tag selectors, `all`; names and tags never mixed; the active env joins the selector as `environment=ENV`, a conflicting env or a name outside the env is refused; `env=` is just a tag) with tests and a fuzz target.
- **Preview and safety:** the blast-radius preview (`[server · env]`, hosts, command with quoted arguments, env, limits) is printed on stderr before every run, also with `--yes`; submit is bound to the preview with `expectTargetsHash` (`targets_changed` → exit 7, "Nothing ran"); more than 200 hosts is refused before the preview prompt. The local protected-env guard follows the env of the previewed hosts (typed env name, or `--confirm-env` plus `--yes` without a terminal; `--yes` alone never answers it); `--on all` outside an env asks for the host count. Hosts, env names and remote output are sanitised before they reach the terminal; `--raw` is refused on a terminal.
- **Ctrl+C and failures:** Ctrl+C while watching only stops watching ("Stopped watching. The run keeps going on the hosts." + resume and cancel commands, exit 130, no cancel sent); during a submit, or when the connection drops there, the CLI says the run "may or may not have been created", shows `Next: machinarchy run`, never resubmits (exit 130 / 4); a watch whose polls keep failing ends with "Lost contact ... the run keeps going" (exit 4); brief outages are retried silently. A cancel never says "stopped" before the controller does and flags hosts that were unreachable while cancelling. `--retry-failed` starts a new run on `Failed`/`TimedOut` hosts, lists unknown-outcome and cancelled hosts as skipped, never says "fixed" and leaves the old run unchanged.
- **Added** `group.RenderPerHost` (`--no-groups`), `clierr.Reported` (an exit code with nothing more to print; `internal/cli/run.go` honours it), `api.OperationSpec.Capability` and `OperationStatus.CancelAsked`, 14 `run.*` messages, tab completion for `--on`, `--except`, run IDs, `--host`, `--do` and `--stream`.
- **Removed** (no aliases, per the no-legacy rule): `run -l/--host/--all/--exclude/--wait/--capability/--input`, `get operations`, `cancel operation`, `logs operation` (`commands/logs.go` deleted). Spec items for legacy semantics (08/10 item 9, K-04..K-06) are therefore not implemented.
- **Docs:** `docs/cli/commands.md` (Running programs, exit codes, completion), `docs/cli/README.md`, `docs/operations.md`, `docs/examples/example-usecases.md`, new `docs/cli/spec/M4-notes.md` (decisions and deviations). `docs/cli/user-full-guide.md` still shows the removed commands (banner; rewrite is step 6.4).
- **Tests:** operations acceptance tests with a scripted fake API (`runsfake_test.go`, `runs_test.go`, `runsops_test.go`): partial failure O-06/O-08/O-27, all fail/all ok O-07, targets and env O-23..O-26, 200-host refusal O-22, `targets_changed` O-21, Ctrl+C during submit O-16, dropped submit O-17, Ctrl+C while following O-14, lost stream O-18, `--wait-timeout`, retry-failed O-09..O-11, cancel O-12/O-13, protected env and `--on all` S-22..S-26, listing as reader O-31, capability form O-29/O-30, program on an agent host O-28, malformed answer O-19, sanitisation S-13/S-14, ID prefixes, drift and `--groups`.
- **Known limitations / not run:** a second Ctrl+C ending the process (O-15) and the redrawn progress line need a pty and were not run (the interrupt is tested with a cancelled context); no lab run on SSH hosts, no real controller or Postgres run; `scripts/smoke.sh` now uses `run --on` and `run` (changed with the owner's approval); the `run` list reads each listed run to show its command (heavy until C-06); runs above 200 hosts stay refused (C-05); the `hosts add` success hint still says `hosts show`.
- **Checks run:** `gofmt -l` (clean), `go vet ./...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; commands 82.2 %, target 96.2 %, group 93.7 %), `go test ./...` (all pass). `make smoke` (OK, against the real monolith). Not run: Postgres tests, lab and pty checks above.

## 2026-11-26 — CLI M3 step 3.8: remove the old resource commands, add dynamic completion (branch ai/p3-envs-access-hosts)

- **Removed** (no aliases) `get hosts`, `get profiles`, `create host|profile|agent-token`, `delete host|profile|agent-token` and `label host` with their code and tests (`commands/hosts.go`, `access.go`, `get.go`, `registry.go`); their replacements are `hosts`, `hosts show|add|tag|remove|enroll|revoke-agent`, `access` and `envs`. `get operations` stays until M4; `get agent-tokens` stays because `hosts revoke-agent` needs the agent ID it shows (C-09). A test asserts the old commands now fail with exit 2 and send nothing.
- **Added** dynamic shell completion (`internal/cli/completion.go`, `commands/completion.go`): host names for `hosts show|tag|move|trust|enroll|revoke-agent|remove`, access names for `access show|remove` and `hosts add --access`, env names for `--env` and `envs use|remove`. It uses the saved credential, has a 3 s limit, prompts for nothing, prints no errors and drops names with whitespace or control characters. Tests in `completion_test.go`.
- **Changed** tests that used `get hosts` now use `hosts` (`TestHostsList` replaces `TestGetHosts`); `scripts/smoke.sh` and the Makefile example use the new commands (approved per file).
- **Docs:** `docs/cli/{commands,README,configuration,troubleshooting,example-cli}.md`, `docs/examples/*`, `docs/operations.md`, `docs/runbook.md`, root `README.md`, new `docs/cli/spec/M3-notes.md`. `docs/cli/user-full-guide.md` still shows the removed commands; it has a banner and is rewritten in step 6.4 (known limitation).
- **Not implemented:** step 3.7b (deferred by the owner). Controller condition messages still say `trust host` (controller change, owner).
- **Checks run:** `gofmt -l` (clean), `go vet ./...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; commands 80.3 %), `go test ./...` (all pass), `make build` + `make smoke` (OK, against the real monolith). Not run: Postgres tests, real-terminal tab completion in a shell, SSH-container lab, real agent compatibility.

## 2026-11-26 — CLI M3: hide the `completion` command from help and menus (branch ai/p3-envs-access-hosts)

- **Changed** `internal/cli/root.go`: Cobra's `completion` generator is hidden from `--help` and command lists (`HiddenDefaultCmd`). It still works (`machinarchy completion bash`), as the spec (3.13) says: hidden, documented. `completion install` and dynamic completion stay planned for step 3.8; completion that turns itself on without installing a script is not possible, and the CLI never edits shell rc files.
- **Checks run:** `gofmt -l` (clean), `go build`, manual `--help` (no `completion` line) and `completion bash` (still prints). vet, golangci-lint (0 issues) and `go test -race -cover ./internal/cli/... ./cmd/...` pass. Not run: smoke, Postgres tests.

## 2026-11-26 — CLI M3 step 3.7: agent path of `hosts` (branch ai/p3-envs-access-hosts)

- **Added** `hosts add NAME --agent [--access ENTRY] [--tag K=V] [--ttl] [--token-out]`, `hosts enroll NAME [--ttl] [--token-out] [--revoke-old] [--show-controller-key]` and `hosts revoke-agent NAME --agent-id ID` (owner) in `internal/cli/commands/hostsagent.go`. The one-time token and controller key are returned as a base64 install blob on stdout only; `--token-out` writes it to a new 0600 file and never overwrites; a failed write revokes the token again. `revoke-agent` needs the typed host name (`--yes` is not enough) and the protected-env guard. Message `host.agent_revoked`; docs `docs/cli/commands.md`.
- **Added** `--nats-url`, `--nats-creds-file`, `--remember` on `hosts enroll` and `hosts add --agent`; per-server config `agent-nats-url` and `agent-bootstrap-creds` (a path, never the credential). The URL (nats:// or tls://, no userinfo) goes into the blob; the credential file is only referenced and the instructions give the copy command.
- **Limits (planned, not implemented):** the server does not report the broker address or credential (Q1/C-07), so without those flags the instructions name them as "not reported by this server"; no hosted `install.sh` exists yet (planned, agent repo); `revoke-agent` needs `--agent-id` (C-09); `--env` stays refused (C-01); automatic names, `hosts rename` and auto-approve are step 3.7b.
- **Checks run:** `gofmt -l` (clean), `go vet ./internal/cli/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass). Not run: smoke, Postgres tests, agent-side compatibility with a real agent, `go test ./...`.

## 2026-11-26 — CLI M3 step 3.6: guided `hosts add` for SSH hosts (branch ai/p3-envs-access-hosts)

- **Added** `machinarchy hosts add [NAME [ADDRESS]]` (owner) in `internal/cli/commands/hostsadd.go`: a wizard with `back` navigation that sends nothing until every answer is in (name, address, new key / new password / existing access entry, host-key policy, "Send it?" for a typed credential), plus the full flag twin (`--access`, `--access-name`, `--user`, `--key-file`, `--password-stdin`, `--host-key-policy`, `--tag`, `--trust-fingerprint`, `--wait`). It creates the secret and access entry when needed (rolling the secret back if the entry fails), registers the host, waits for the server to observe the SSH key, shows the key the server saw and asks for the first 8 characters (Enter skips); `tofu` entries ask nothing. `--yes` never approves a key; without a terminal the host is left `waiting for key approval` and the exact `hosts trust` command is printed; `--trust-fingerprint` trusts only a key the server saw. Address (`HOST[:PORT]`, default port 22), name and tags are validated before any request; a duplicate name exits 7; an unreachable host is reported as `cannot connect` with the server's reason (exit 0). The wizard prints the command that repeats it without questions. Messages `host.added`, `host.added_waiting_key`, `host.added_no_connect`, `host.added_checking`.
- **Changed** `accessentries.go`: `createAccess*` split into `makeAccess*` (returns the entry) plus the success line, so the host flow reuses them. Docs `docs/cli/commands.md`.
- **Deviations / limits:** `--env` is refused (gap C-01, no env on host creation); the success line points to `hosts show NAME` instead of the spec's `run --on NAME -- uptime` because `run --on` arrives in M4. The agent path (`--agent`, `hosts enroll`, `revoke-agent`) is step 3.7. Not tested against a real SSH container lab. Old `create host` stays until 3.8.
- **Checks run:** `gofmt -l` (clean), `go vet ./internal/cli/... ./cmd/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; commands 79.9 %). New tests cover H-01..H-07, O-03..O-05, S-06/S-07, `--wait`, key/password never printed and the secret rollback. Not run: `make smoke`, Postgres tests, a real-terminal wizard session, SSH-container lab, `go test ./...`.

## 2026-11-26 — CLI M3 step 3.5: `hosts trust` and the host-key safety changes (branch ai/p3-envs-access-hosts)

- **Added** `machinarchy hosts trust NAME [--replace] [--fingerprint SHA256:...]` and `hosts trust --all-pending [-l SELECTOR]` (owner) in `internal/cli/commands/hoststrust.go`. First trust shows the keys the controller saw and asks for the first 8 characters after `SHA256:` (Enter or `back` skips); in a script `--fingerprint` must be one of the seen keys; all seen keys are sent together. `--replace` shows old and new keys, asks for the new key's prefix and then the host's name (`--confirm NAME` in a script); a locally protected env also needs its name. `--all-pending` asks about every waiting host in turn. Keys that are not `SHA256:` fingerprints are refused. Messages `host.trusted`, `host.key_replaced`.
- **Safety (B5, B10):** `--yes` never approves a key; without a terminal and without `--fingerprint` nothing is trusted and the command names the flag to use; `--all-pending` is refused without a terminal or with `--no-input`.
- **Removed** the old `trust host` command (`commands/trust.go`) with no alias, per the project's no-legacy rule; its tests were replaced by `hoststrust_test.go`. Docs updated: `docs/cli/*`, `docs/operations.md`, `docs/runbook.md`.
- **Limits / known:** the controller still writes `machinarchy trust host ...` in the `HostKeyPendingApproval`/`HostKeyChanged` condition messages (`internal/hostaccess/reconciler.go`); not changed (controller is out of scope for this step), so that hint is stale. `scripts/smoke.sh` has no `trust` call (checked with `rg`).
- **Checks run:** `gofmt -l` (clean), `go vet ./internal/cli/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; commands 80.8 %). Not run: `make smoke`, Postgres tests, a real-terminal prompt session, `go test ./...`.

## 2026-11-26 — CLI M3 step 3.4: `hosts` list, show, tag, move, remove (branch ai/p3-envs-access-hosts)

- **Added** `machinarchy hosts` (NAME, ENV, ADDRESS, HOW, STATUS, TAGS; `--status ready|attention|all`, `-l` selector, `--env`, `-o json|yaml` keep the API field names, `-q` names), `hosts show NAME` (status with raw reason, env, address, access kind, every condition, observed and trusted host keys, last five runs), `hosts tag NAME KEY=VALUE... KEY-` (tag rules checked before sending; a stale revision is reported as "the host changed"), `hosts move` (checks the names, then refuses: the server cannot move hosts between envs, gap C-01) and `hosts remove NAME` (inventory only; typed name or `--confirm`, `--yes` is not enough; the output lists what was not done) in `internal/cli/commands/hostsgroup.go`. Readiness mapping per `docs/cli/spec/02-commands.md` 3.8.1. In a locally protected env `tag` and `remove` also need the env name (typed or `--confirm-env`). Messages `host.*`; docs `docs/cli/commands.md`.
- **Limits:** `hosts add`, `trust`, `enroll`, `revoke-agent` come in steps 3.5-3.7; the old `get hosts`, `label host`, `delete host` stay until 3.8. Condition reasons other than the documented ones show as `needs attention` (gap C-15).
- **Checks run:** `gofmt -l` (clean), `go vet ./internal/cli/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; commands 80.5 %). Not run: `make smoke`, Postgres tests, a real-terminal check of the typed env prompt, `go test ./...`.

## 2026-11-26 — CLI M3 step 3.3: `access` commands (branch ai/p3-envs-access-hosts)

- **Added** `machinarchy access` (list with how, user and host count; `-o json|yaml`, `-q` names), `access show NAME` (how it works, host-key policy in words, hosts using it; no secret reference or value), `access add NAME` (owner; guided on a terminal, flags `--how ssh-key|ssh-password|agent`, `--user`, `--key-file`, `--password-stdin`, `--host-key-policy approve|pinned|tofu`; the credential becomes a secret, then the entry, and the secret is retired again if the entry fails; `tofu` only with a key; a non-private-key file is refused) and `access remove NAME` (owner; typed name or `--confirm`, `--yes` is not enough; says the stored secret is not retired) in `internal/cli/commands/accessentries.go`. Messages `access.*`; docs `docs/cli/commands.md`.
- **Limits:** the old `create profile` / `delete profile` stay until step 3.8. The host-key policy of an existing entry cannot be changed yet. No controller change.
- **Checks run:** `gofmt -l` (clean), `go vet ./internal/cli/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; commands 80.5 %). New tests cover that the key and password are never printed, refusals, rollback of the secret and the typed-name removal. Not run: `make smoke`, Postgres tests, a real-terminal wizard session, `go test ./...`.

## 2026-11-26 — CLI M3 step 3.2: `envs` commands (branch feat/cli-m1)

- **Added** `machinarchy envs` (list with host counts, protected and active marks; `-o json|yaml`, `-q` names), `envs add NAME [--description] [--protected]`, `envs use NAME|any`, `envs remove NAME` (`internal/cli/commands/envs.go`). `--protected` is a local guard only (the server cannot enforce it, gap C-02): it asks first (`--yes` answers) and nothing is created if the answer is no. `envs remove` needs the typed name or `--confirm NAME` (`--yes` is not enough) and, for a locally protected env without a terminal, `--confirm-env NAME`; it clears the active env and the local guard and deletes no host.
- **Config:** `servers.<name>.protected-envs` (local guard) and store methods `SetEnv`, `LocalProtected`, `SetLocalProtected`. New messages `env.*` in the catalogue. Docs: `docs/cli/commands.md`.
- **Limits:** the active env is not yet applied by `envs` itself beyond marking it; the guard is not yet consulted by other commands (they arrive in 3.3-3.8 and M4). No controller change.
- **Checks run:** `gofmt -l` (clean), `go vet ./internal/cli/...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass after fixing a non-ASCII character in a new message; commands 81.8 %, config 83.1 %). Not run: `make smoke`, Postgres tests, a real-terminal check of the typed prompt (tested with flags only).

## 2026-11-26 — CLI M3 step 3.1: API client for inventory (branch feat/cli-m1)

- **Added** `internal/cli/api/inventory.go` (`InventoryClient`): create/delete environment, get one Access Profile (spec holds secret references only), list and revoke agents, controller public key. `ListAgents` returns the raw response because its shape is not in the API contract (gap C-09). `HostQuery` gained `Phase` and `Limit`.
- **Already present, unchanged:** host create/get/delete/labels/trust, access profile list/create/delete, enrolment tokens (`managed.go`, `access.go`), secret create (`ManagementClient.CreateSecret`). No controller change; no command uses the new methods yet (steps 3.2-3.8).
- **Checks run:** `gofmt -l` (clean), `go vet ./internal/cli/api/`, `golangci-lint run ./internal/cli/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; api 84.3 %). Not run: `make smoke`, Postgres store tests.

## 2026-11-26 — CLI M2: servers and authentication (branch feat/cli-m1)

- **New commands:** guided `login` (email and password, or an API token with `--with-token` from a hidden prompt or stdin; the token is checked before it is saved; "stay signed in" creates a device token), `logout` (revokes on the server, `--everywhere`), `whoami`, `switch`, `tokens` (list, create, revoke) and hidden `config path|show`.
- **Credentials:** config v2 holds servers only; secrets are in a separate `0600` file written atomically, shown as `***` everywhere. Order: `MACHINARCHY_TOKEN`, saved token, saved session. A saved credential is only sent to its own server; owner-only commands use the login session and stop with Error/Why/Next when only a token exists. TLS verification cannot be turned off (`--ca-file` per server); plain http to a non-local host needs `--insecure-http`; redirects are not followed.
- **Removed, by the owner's decision (no legacy support):** `config set-*`/`use-context`/`get-contexts`/`current-context`, `--context`, `--token`, `MACHINARCHY_CLI_*`, the token commands under `get/create/delete`, and the M1 deprecation mechanism. An old-format config is refused with the commands to move it aside; its tokens are not copied.
- **Fixed on the way:** `-o yaml` of an issued token panicked (duplicate key); a character device such as `/dev/null` was treated as a terminal.
- **Changed script (approved per file):** `scripts/smoke.sh` signs in with `login`.
- **Not done:** keychain backend (question Q5 unanswered); role and expiry from `/me` (controller work C-03). Deviations: `docs/cli/spec/M2-notes.md`.
- **Checks run:** `gofmt -l` (clean), `go build ./...`, `go vet ./...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; cli 92.2 %, api 84.3 %, commands 81.6 %, config 91.8 %, cred 92.3 %), `go test ./...` (all pass), `make smoke` (OK), and a manual run against a real `bin/machinarchy-monolith` (login, whoami, tokens, switch, owner-only refusal, logout). Includes the tests that a token is not visible in `ps`, output formats, errors or logs. Not run: the Postgres store tests, a real terminal session by a person.

## 2026-11-26 — CLI M1: foundations (branch feat/cli-m1)

- **New packages under `internal/cli`:** `sanitize` (terminal-safe text, with a stream form for followed output), `msg` (message catalogue: plain primary line, why, next, optional lore), `ui` (style detection, message rendering, `--plain`, progress line), `group` (grouped-output aggregator and renderer), `deprecate` (deprecated-alias mechanism). No new third-party dependency; a test checks that the CLI binary links only cobra, pflag, yaml, `x/term` and `x/sys`.
- **Errors:** every error prints `Error:` / `Why:` / `Next:` (the old `Hint:` label is now `Next:`); with `-o json` the same parts are one JSON object on stderr. Exit codes 5, 8 and 9 exist (wait timeout, some hosts failed, every host failed); no command returns them yet. API errors split their advice into a cause and a next step.
- **Options:** one precedence for global options: flag, `MACHINARCHY_<NAME>`, the deprecated `MACHINARCHY_CLI_<NAME>` (still works, one warning line), saved `defaults:` in the config file, default. Empty variables count as unset. New `--plain` / `MACHINARCHY_PLAIN`. `--yes`, `--confirm`, `--confirm-env`, `--dry-run` stay flag-only; `--dry-run` is refused by commands that do not support it.
- **Security fix:** table cells, followed command output, output headers, the trust prompt and operation messages are sanitised, so remote text cannot send terminal escape sequences (audit F-04).
- **Not changed:** no old command is registered as a deprecated alias yet (their replacements do not exist); no command uses the grouped renderer yet (M4). Deviations from the spec are in `docs/cli/spec/M1-notes.md`.
- **Checks run:** `gofmt -l` (clean), `go build ./...`, `go vet ./...`, `golangci-lint run ./internal/cli/... ./cmd/...` (0 issues), `go test -race -cover ./internal/cli/... ./cmd/...` (all pass; coverage cli 87.7 %, api 75.9 %, clierr 91.4 %, commands 81.1 %, config 72.8 %, output 92.0 %, sanitize 98.3 %, msg 98.0 %, ui 91.3 %, group 93.4 %, deprecate 100 %), and `go test ./...` for the whole repository (all pass, including test/e2e and test/ha). The 5,000-host x 15 KiB memory test runs only in a plain `go test` (measured about 0.5 s and no retained output). Fuzzing of the sanitiser ran for 20 s with no finding. Not run: `make smoke`, the Postgres store tests, a manual check in a real terminal.

## 2026-11-26 — CLI redesign specification (documentation only, branch docs/cli-spec)

- **What:** `docs/cli/spec/01-10` describe the target state of a task-first, beginner-friendly `machinarchy` CLI: summary and decisions, command contracts, UX transcripts, threat model, architecture, API matrix, brand and voice, migration, acceptance tests, and milestones M1-M6. The existing user docs in `docs/cli/` are not changed and still describe the current CLI.
- **Based on:** the Step 1 audit of the current CLI (code, `docs/api/swagger.json`, handlers, tests). Controller facts were read from the contract and the handler code; kubectl comparisons come from running kubectl v1.27.1 locally and are labelled as such.
- **Decisions made in the spec:** bare `machinarchy` is the home screen (no `status`); `access` stays top-level; agent enrolment lives under `hosts`; `switch` selects servers; capabilities use `--do NAME key=value`; envs are created with `envs add`; `--on env=...` is **not** shipped (a tag may be called `env`), use `--env`; run exit codes 8 (partial) and 9 (all failed); runs are limited to the controller's 200 targets in V1. **At the owner's request tab completion is in V1**, which reverses fixed decision 11 for completion only (`doctor`/`fix` stay out).
- **Controller work the design depends on** (listed in `06-api-matrix.md`, none done): environment on host create/update (C-01), protected envs (C-02), role and expiry on `/me` (C-03), agent install information (C-07), and others. Open questions that block implementation are at the end of `10-roadmap.md`.
- **Not implemented:** no Go code, dependency, config or workflow was changed. No test was run; `09-acceptance-tests.md` is a plan.

## 2026-11-25 — Release image scan failed on UNKNOWN advisories (Trivy SARIF severity)

- **First release run (v0.0.1, CI run 45686902170):** "Scan the exact published digest with Trivy" failed for the `api` image, which cancelled the other image jobs, so no image was signed. The step sets `severity: CRITICAL,HIGH` with `exit-code: "1"`, but in SARIF mode trivy-action ignores `severity` unless `limit-severities-for-sarif` is set ("Building SARIF report with all severities"), so any finding failed the job.
- **Findings:** a local Trivy 0.70.0 scan of the `api` image built from the release commit found 0 HIGH/CRITICAL (Go modules, Go binary and distroless packages clean) and 4 UNKNOWN Debian advisories in the distroless base: `tzdata` (DLA-4792-1, DLA-4854-1, DLA-4867-1) and `ca-certificates` (DLA-4845-1). The published GHCR image is private and was not scanned directly.
- **Fix:** `template-docker.yml` sets `limit-severities-for-sarif: true`, so the SARIF report and the exit code cover only HIGH/CRITICAL, as intended. A newer distroless digest will clear the UNKNOWN advisories.
- **Checks run:** the local Trivy scans above only; the workflow was not run. Re-running the failed run would use the old workflow; the images are built by the next release.

## 2026-11-25 — A capability test that failed on the CI runner (branch fix/capability-test-timing)

- **First CI run on `main`:** `TestCapabilityTargetWithoutResultBecomesLost` failed ("timed out waiting for 1 published requests") in `make coverage` (`-race ./...` on a GitHub runner). The test gave each agent command a 200 ms lifetime. The capability relay publishes a command only while it is valid (`now < ExpiresAt`), so when the first relay pass came later than 200 ms the command expired unpublished and the target failed as `agent_command_undelivered`, which the test does not expect. The code is right; the lifetime was too short for a slow runner.
- **Fix:** the lifetime is 2 s, so the target becomes Lost about 3 s after dispatch (lifetime + the Operation's 1 s timeout + 50 ms grace); the test still checks the same behavior (published, no result, Lost with `no_result`).
- **Checks run:** none; per the owner's instruction tests are not run locally during GitHub work, CI runs them. The other tests of the file keep their own short lifetimes on purpose (`TestCapabilityCommandNeverPublishedFailsTheTarget` expects the expiry).

## 2026-11-25 — First CI run: smoke test, a timing test, Node 24 actions (branch release/initial)

- **The smoke test failed in CI** (`scripts/smoke.sh`, "secret and Access Profile": `JSONDecodeError`). The script parsed the output of `secret create` as JSON, but since the CLI work of G-13C-03 that command prints a line for people by default. The script passes `-o json` now (the owner approved editing the script), and starts `machinarchy-monolith` instead of the deprecated alias. `make smoke` passes locally.
- **A timing test could fail on a loaded runner.** `TestAttachedRunFansOutToConcurrency` asserted wall-clock time (300 ms waves plus 1.5 s) and failed under `make coverage` (`-race ./...`) on this laptop: 2.17 s against 0.3 s. It is deterministic now: the commands hold until the test releases them, and it asserts how many run at once (`min(targets, concurrency)`), that no further target starts while they are held, and that everything completes. No data race was involved.
- **Node 20 deprecation warning:** `actions/upload-artifact` is v7.0.2 (was v4.6.2, which runs on Node 20) and `docker/setup-buildx-action` is v4.4.1 (was v3.11.0, Node 20; the agent repo already used it), both pinned by SHA. The upload step's inputs are unchanged.
- **Checks run:** `make coverage` (the CI command: `go test -race -count=1 ./...` with PostgreSQL required and the end-to-end test required): pass, no race, 57.5 % statements; `make tidy-check fmt-check vet`: pass; `make smoke`: pass; the workflow YAML parses. Other actions were not checked for their Node runtime (no warning was reported for them).

## 2026-11-25 — CI before the first push: pinned actions, aligned scanners (branch release/initial)

- **Every action is pinned by commit SHA** (the tag is in a comment): `actions/upload-artifact` v4.6.2, `actions/attest` v4.2.2, `docker/setup-qemu-action` v4.4.0, `docker/build-push-action` v7.4.0, `github/codeql-action/upload-sarif` v4.39.5 (an annotated tag: the SHA is the commit it points to). SHAs were read from the actions' public tags with `git ls-remote`; Dependabot (`github-actions`) proposes bumps.
- **Scanner versions (F9-03):** govulncheck v1.9.0 (was v1.1.4; it is the version the audit verified with and reads the current Go vulnerability database); golangci-lint stays v2.15.0, which is what runs locally. The separate gosec step is removed: golangci-lint already runs the gosec rules (`.golangci.yml`), and the pinned standalone gosec (v2.22.4) could not load Go 1.27 packages, as the locally installed one could not. `make gosec` stays for local use. `.github/WORKFLOWS.md` says so.
- **Checks run:** workflow YAML parses; every `uses:` is pinned; the cross-reference script from the `.github` review still reports nothing. The workflows were not run (they have never run on GitHub).
- **Not done here (needs GitHub):** tagging the agent protocol module and removing the `replace` (D-4); see AUDIT/push-plan.md for the order.

## 2026-11-25 — .github review (branch audit/open-issues)

- **The release binary attestation would have failed.** `release.yml` attests the release binaries with `actions/attest`, which signs with the job's OIDC token and stores the attestation, so it needs `id-token: write` and `attestations: write`. The job had only `contents: read`, and the calling job in `ci.yml` too (a reusable workflow cannot exceed its caller's permissions). Both grant them now. Not run on GitHub; the permission names follow the action's documented requirements.
- **Issue templates:** the bug report's version example is `v0.0.1` / `v0.0.1-beta.1` (the first release and the pre-release form), and says that vulnerabilities do not belong in issues; the issue chooser links to GitHub's private vulnerability report.
- **Cross-checks that passed:** a script checked every workflow for `needs` references, job outputs, reusable-workflow inputs and secrets, permissions the callee needs, and the `make` targets and scripts the workflows (and the PR template) name: no other problem. YAML of all workflows, templates and Dependabot parses.
- **Still open, all Phase 10:** `actions/upload-artifact`, `actions/attest`, `docker/setup-qemu-action`, `docker/build-push-action` and `codeql-action/upload-sarif` are pinned by tag, not SHA; the pinned scanner versions predate Go 1.27; Dependabot's `gomod` job cannot resolve the `replace` to the sibling agent module until the protocol module is tagged; the workflows have never run on GitHub; Trivy fails the image job on any HIGH or CRITICAL finding, including ones in the base image, which may block a release (a policy to decide when the first scan runs).
- **Checks run:** the script above and a YAML parse. `actionlint` is not installed (downloading it was not allowed), and the workflows were not run.

## 2026-11-25 — Open issues (everything open except Phase 10; branch audit/open-issues)

- **S-11, Scalar without integrity.** The API reference page loaded its script from jsDelivr. The bundle (`@scalar/api-reference` 1.75.0, `dist/browser/standalone.js`, 4,620,361 bytes) is now embedded, gzipped (1.3 MB in the repository), and served from the API origin at `/scalar/api-reference-1.75.0.js` (one-year immutable cache; gzip passed through when the client accepts it, decompressed otherwise). The page's CSP is `script-src 'self'`; no third-party host is contacted. The downloaded file is the one published to npm, not jsDelivr's re-minified default, and its SHA-256 equals the one in jsDelivr's package index; a test checks the embedded bytes against that hash. Checked in a browser: the reference renders and the console shows no CSP error. `internal/transport/http/scalar/README.md` records source, hash, license (MIT) and how to update.
- **F16-05 and H-13B-01, the pre-commit hook (owner approved editing it).** The test timeout was 30 s, which does not fit `test/e2e` or the worker packages on a loaded machine; it is 120 s now (`PRECOMMIT_TEST_TIMEOUT` overrides it). Under macOS's `/bin/bash` 3.2 the hook failed with "unbound variable" on an empty array; fixed with `${arr[@]+"${arr[@]}"}` and checked under `/bin/bash` 3.2.57.
- **S-20, container hardening.** The dev `docker-compose.yml` app service has `read_only: true`, a `/tmp` tmpfs, `cap_drop: [ALL]` and `no-new-privileges`. I built the image and ran it with those flags (SQLite on a volume): healthy, clean exit 0 on `docker stop`. The PostgreSQL and NATS images in `deployments/infra.docker-compose.yml` are pinned by digest (the digests of the images already on this machine), and Dependabot covers Compose files.
- **F16-06, an unused signing-key secret.** When recording a signing key failed after its seed was stored (a replica that lost the first-start race, or a database error), the encrypted seed stayed behind. It is retired now (`Service.RetireSystem`, which only touches system-purpose secrets). Tests: the concurrent-start test expects exactly one stored secret; a failed key record leaves none; an owner's secret cannot be retired through that path.
- **Already fixed, now marked in the tracker:** F13A-05 (reconcile status is not audited since F20-05) and T-13B-01 (every PostgreSQL fixture sets idle connections).
- **A flaky test.** `TestTimeoutWithoutProcessGroupKillsTheTree` (`runner`) failed three times when the whole suite ran at once: the supervisor needed more than its 20 s wait on a saturated machine. The wait is 90 s now; it still fails if the supervisor never starts.
- **Left, by decision or because it needs something else:** Phase 10 items (CI never run on GitHub, scanner versions, the protocol `replace`, the actions pinned by tag); `deadcode` is not installed (downloading it was declined); load figures come from a laptop. **Noted, not changed:** every reconcile bumps a Host's `revision` (the status write shares the spec revision), so a revision-checked update that races a reconcile gets a 409; separating the status revision would remove it.
- **Checks run:** `go test ./...` with PostgreSQL required: pass (44 packages); `golangci-lint run ./...`: 0 issues; the image test above; compose files validated with `docker compose config`.

## 2026-11-25 — SSH review: handshake timeout and pinned keys on certified hosts (branch audit/ssh)

Reviewed `pkg/sshclient` (client, host keys), `pkg/netpolicy`, and `internal/hostaccess` (connector, reconciler), and the argument quoting that builds the remote command.

- **A silent host held its slot for the whole call (Medium).** `dial` set the handshake deadline to the call's deadline whenever there was one, so a host that accepts TCP and never speaks SSH (a firewall that drops, a tarpit, a wrong service) kept a connector slot until the call ended: up to 15 minutes for an attached command, 60 s for a launch. A handful of such hosts exhausted `ssh.maxConcurrent` and blocked every other run. The key scan already used the shorter of the two. The handshake now has its own 10 s limit, capped by the call deadline. The regression test hung for the full 5-minute call deadline before the fix and returns in 0.3 s with a shortened limit after it.
- **A host pinned by its plain key was refused if it had a host certificate (Low).** A server with a host certificate lets the client negotiate the certificate form of its key; the pin (the plain key's fingerprint, from the scan) did not match the certificate's fingerprint, so a trusted host failed with `HostKeyRejected` and then showed `HostKeyChanged`. A pin now also matches the key inside a certificate (the server has just proved it holds that key); a certificate from an untrusted CA does not make a pinned key fail. Test: a certified host, pinned plain key, no CA.
- **Cleanup:** the empty `pkg/sshclient/connection_pool.go` is removed.
- **Looked at, left as is:** the egress policy (order of rules, DNS pinned to the dialed address, NAT64/6to4/Teredo, metadata addresses, ports denied unless listed) is sound; reserved IPv4 ranges such as 240.0.0.0/4 and 198.18.0.0/15 count as public (they are not routable on the public internet, so this is not an exposure); `QuoteArgv` single-quotes every argument correctly for a POSIX login shell (documented assumption); the credential is resolved before a connector slot is taken, so a queued call holds a decrypted credential in memory while it waits (bounded by the call deadline; the resolver audit is per attempt).
- **Checks run:** `go test -race` for `pkg/sshclient`, `pkg/netpolicy`, `internal/hostaccess/...`: pass; `go test ./...` with PostgreSQL required: pass (44 packages); `golangci-lint run ./...`: 0 issues. A real SSH server with a host certificate and OpenSSH `MaxStartups` behaviour were not tried (the test SSH server is Go's).

## 2026-11-25 — Operation worker review: panics no longer end the process (branch audit/operationworker)

Reviewed `internal/operationworker` (worker, detached launcher, poller, capability relay).

- **A panic in a target ended the whole process (High).** AUDIT Q-04 isolated a panic in the goroutine that runs an Operation (`safeExecute`), but the goroutines that run its targets had no recovery: the attached target (`runAttachedTarget`, one goroutine per target), the detached launch (`launchTarget`) and the per-host status poll. A bug in a connector or an SSH library, triggered by one odd host, would exit the API too in monolith mode. The test that reproduced it killed the test binary with `panic: connector bug`. Now:
  - an attached run or a detached launch that panics fails its target as `worker_panic` (never retried: the command may have run), the sibling targets and the Operation carry on, and the panic is logged with its stack and counted in `panics_total`;
  - a panic while polling a host is logged and counted; its targets are polled again at their normal interval, not on the next tick;
  - a panic in one pass of the capability relay (the gateway's publish, the store) is logged and the next tick tries again.
- **Host-key failures found while polling (G-13C-01, completed).** A detached command whose host changed keys while it ran failed every poll as "unreachable" without queueing a recheck. Poll failures on a host key now queue it (still at most once a minute per host).
- **A silent failure.** When the scan for overdue capability targets failed, nothing was logged, so targets would never become Lost without a trace; it logs a warning now.
- **Looked at, left as is:** a result from an agent other than the one a command went to is refused without acknowledgement, so a buggy agent would republish it; `markSettled` reads with an unbounded context; `recoverRunning` lists running Operations every 500 ms (cheap, bounded to 500).
- **Tests (each failed or crashed before its fix):** attached target panic, detached launch panic, poll panic, relay panic, poll host-key recheck.
- **Checks run:** `go test -race ./internal/operationworker/` three times: pass; `go test ./...` with PostgreSQL required: pass (44 packages) on the second run. The first full run had one failure, `TestTwoWorkersOnPostgresRunEachCommandOnce`, which hit its 130 s limit while the whole suite ran at once; it passes in 9 s alone and in 3 of 3 runs of the package, so it is load-sensitive (like the `runner` test noted earlier) and not caused by this change. `golangci-lint run ./...`: 0 issues. The HA harness was not run.

## 2026-11-25 — F14-01, F14-02, G-13C-01 (branch audit/small-fixes)

- **F14-01, timestamps compared wrongly within a second.** `sqlx.Time` wrote RFC 3339 text without trailing zeros, so a whole second (`…:00Z`) sorted after the half second following it (`…:00.5Z`, since `Z` sorts after `.`). A SQL comparison such as `expires_at > now` was wrong for up to a second: an API token stayed valid up to 1 s past its expiry (224 ms in the regression test). Times are now fixed-width (`2006-01-02T15:04:05.000000000Z`); `ParseTime` still reads both forms. Tests: text order equals time order; a token that expired at a whole second is refused on both engines (it was accepted before the fix).
- **F14-02, the health check ignored flags and the bootstrap file.** `healthcheck` read only `MACHINARCHY_LISTEN_ADDR`, so a server started with `--listen-addr` or `--config` was probed on `:8080`. It now resolves the address as the server does (flag, environment, bootstrap file, default; `config.ListenAddr`, sharing the argument parser with `LoadCommandLine`), taking the flags after `healthcheck`. With only the environment variable nothing changes. `Run` takes the arguments now.
- **G-13C-01, a changed host key stayed Ready.** A run that failed on a host key (attached, or a detached launch) did not trigger a re-check, so the host showed `READY True` for up to a resync interval while every command to it failed. The worker now asks the Control Manager to reconcile that host (`Store.RequestHostRecheck` writes the same event a spec change does, changes no host field), at most once a minute per host so a bulk run writes one event, never one per target. Tests: the worker queues a recheck for a host-key failure and not for other errors (attached and detached), the throttle, and the store writes one event and ignores a missing host (both engines).
- **Docs:** the guide's note on the five-minute delay, and the health-check flags in `docs/operations.md`.
- **Checks run:** `go test ./...` with PostgreSQL required: pass (44 packages); `go test -race ./internal/operationworker/`: pass; `golangci-lint run ./...`: 0 issues.
- **Not run:** a live check with a real host whose keys change (the lab SSH servers were left alone) and the HA harness. Existing development databases keep working: old-format times are still read, but mix with the new format until rewritten, so on a long-lived development database the first-second comparison error can persist for old rows; new databases are exact.

## 2026-11-25 — Control Manager review: queue and resync fixes (branch audit/controlmanager)

Reviewed `internal/controlmanager` (engine, queue, host controller, metrics) and how bootstrap runs it. Five defects, each found by a failing test first:

- **Delayed retries used the queue capacity (Medium).** `ResourceQueue` counted keys waiting for their next check (every not-Ready host waits `managedHostResyncSeconds`) against `capacity` (default 1024). A fleet with more not-Ready hosts than that could not admit new events: the startup scan waited on a full queue, so the Control Manager never became ready, and outbox events were retried again and again. The capacity now bounds only the keys ready to run; a delayed retry is never refused (before, a refused one was dropped silently and waited for the next scan).
- **A key could be lost for good (Medium).** A key added while a worker processed it was marked dirty and queued when the worker finished, but only if the queue had room. When it was full the key stayed dirty and in neither place, so every later event for it was coalesced into nothing and the host was never reconciled again until a restart. It now goes to the scheduler as an immediate retry and runs when there is room.
- **Shutdown ran every pending retry (Low).** `Shutdown` moved all delayed keys into the queue, so a stop with many not-Ready hosts started an SSH check for each of them and used the whole drain timeout. They are dropped now; the next start scans everything anyway.
- **The scan could loop forever (Low).** The resync advanced its cursor only for hosts it queued, so a full page of hosts without a registered controller was listed again and again. It advances for every host.
- **A panic left no trace (Low).** A controller panic was recovered into the error "controller panic" with no value and no stack. It is logged now (controller, resource, panic value, stack); the retry behaviour is the same.
- **Looked at, left as is:** a lease contention is counted as a successful reconcile in `reconciles_total` (rare, because only one replica receives an event); `queue_depth` includes delayed keys; `Get` leaves a cosmetic `waiting` counter off by one when its context ends. The host controller, metrics and `cmd/controlmanager` were fine.
- **Tests:** five new tests (queue capacity with delayed keys, requeue after Done on a full queue, shutdown with delayed keys, scan past hosts without a controller, panic log). Each failed before its fix.
- **Checks run:** `go test -race` for the package, the new tests 15 times: pass; `go test ./...` with PostgreSQL required: pass (44 packages); `golangci-lint run ./...`: 0 issues. The HA harness was not run.

## 2026-11-25 — Restart-required runtime settings can be changed (F21-01; branch audit/restart-settings)

- **Problem:** `PUT /runtime-config` answered 422 for any change to a restart-required setting (worker counts, resync interval, queue limits, SSH timeout and concurrency, Operation workers and timeout), and nothing else set them, so they stayed at their defaults.
- **Now:** the revision is stored like any other. Hot-reloadable changes in it apply at once; the response (publish and rollback) lists the restart-required settings it changed in `restartRequired`; each process uses the new values from its next start. The 422 and `ErrRestartRequired` are gone.
- **Visibility:** each process records the revision it started with (`startedRevision`, new column `started_revision` in `runtime_config_process_status`). `GET /runtime-config/status` sets `restartPending` for a process whose startup revision differs from the current one in a restart-required setting. A rollback to the startup settings clears it.
- **Docs:** `docs/operations.md` has a "Restart-required settings" section (the settings, the rolling restart, the status fields) and the resync note no longer says it is fixed; API descriptions say the same. The HA scenario comment was updated; the scenario itself is unchanged.
- **Breaking for development databases:** the baseline gained a column, so a database created from the previous baseline must be recreated (same as the baseline merge on the same day).
- **Checks run:**
  - `go test ./...` with PostgreSQL required: pass, except `TestTimeoutWithoutProcessGroupKillsTheTree` (`runner`), which failed again only when run with the whole suite on a loaded machine and passed alone earlier; it is not related to this change;
  - a real monolith (SQLite): publishing a changed `controlManager.resyncSeconds` returned 201 with `restartRequired`, the running process showed `restartPending: true`, and after a restart the new process showed `startedRevision: 2` and `restartPending: false` (the stopped process's row stays for two minutes);
  - `golangci-lint run ./...`: 0 issues; `make api-docs`: only the new descriptions changed.
- **Not run:** the HA harness; the PostgreSQL path is covered by the contract tests only (the live check used SQLite).

## 2026-11-25 — HTTP API v1: one shape for packages, routes and errors (branch audit/v1-handlers)

- **Routes:** every package under `internal/transport/http/v1` now has a `routes.go` with `RegisterRoutes(v1 *echo.Group, h *Handler)` that mounts its own prefix and states its own access rule (permission, owner, human session). Before, five packages had a routes file, `agents` and `managedresource` registered in `handler.go` with other signatures (two groups; different parameter names), `environments` took a read and a write group, and `router.go` built the groups and their middleware itself. `router.go` is now a list: build the handler, mount the package. `auth` has two functions in `routes.go` (`RegisterRoutes` public, `RegisterSessionRoutes` including `/me`).
- **Router signature:** `RegisterRoutes` no longer takes `sessionKeys` and `sessionTTL` as separate parameters; they were also in `Repositories`, so the two could disagree.
- **Handlers:** the `agents` and `managedresource` methods were unexported (`list`, `createHost`, …) while every other package exports (`List`, `Create`); they are exported now.
- **Errors:** seven packages each had their own hand-written `switch` (`tokenError`, `memberError`, `auditError`, `configError`, `secretError`, `sessionError`, `mapError`) and `environments` and `auth` had inline ones. They all use `httperr.FromError` with a per-package `errorMappings` list and one `respondError`, and `httperr.Map` builds a mapping. **Bug fixed on the way:** the old mappers answered 500 without logging the cause, so the F20-06 fix ("log the cause of a 500 with the request ID") covered only the managed-resource routes; now every unexpected error is logged. Status codes and codes are unchanged; the 500 message is now always `request failed` (it was a different sentence per package).
- **Middleware:** `RequirePermission` and `RequireHuman` answered 403 when there was no principal at all; `RequireOwner` answered 401. All three answer 401 now. The JWT middleware already runs first in production, so only tests could reach this.
- **Principal access:** `auth` read the principal with `c.Get("principal")`; it uses `middleware.Principal` like the others.
- **Not changed:** request type names differ by package (`EnvSavePayload`, `CreateRequest`, `SetRoleRequest`, …); renaming them changes the OpenAPI schema names, so it needs its own change and an API docs regeneration. Package names are plural except `secret`, and `configuration` serves `/runtime-config`.
- **Tests:** the handler tests mount through the new `RegisterRoutes` on a `/api/v1` group; new test that the three middlewares answer 401 without a principal. The route authorization matrix and the end-to-end test pass unchanged, which is the evidence that access rules did not move.
- **Checks run:** `go test ./...` with PostgreSQL required: pass, except `TestTimeoutWithoutProcessGroupKillsTheTree` (`runner`), which failed once at a machine load average of 16 and passes alone and is not related to this change; `golangci-lint run ./...`: 0 issues; `make api-docs`: only enum lines reordered, not committed.

## 2026-11-25 — Migrations merged into one baseline (before the first release; branch audit/baseline)

- **Schema:** migrations `000002`-`000010` (agent enrolment tokens, host key observations, detached targets, user sessions, login failures, agent signing keys, capability Operations, host label index, host keyset index) are folded into `000001_baseline.up.sql` for SQLite and PostgreSQL. Columns and constraints that were `ALTER`ed in are now part of their `CREATE TABLE`; the SQLite table rebuilds and the label backfill are gone (a fresh database has nothing to backfill).
- **Breaking for development databases:** a database that recorded versions 2-10 is refused with `ErrIncompatibleSchema` and must be recreated (delete the SQLite file; drop and recreate the PostgreSQL database). From the first release (0.0.1) on, schema changes are additive migrations. `docs/operations.md` "Upgrades and schema" says so.
- **Tests:** the two upgrade-path tests (`migration8_test.go`, the migration 9 backfill test) are removed, since the migrations they upgraded through no longer exist. Their lasting checks are kept: `TestSQLiteBaselineOperations` (Capability kind and `Lost` state accepted, deleting an Operation cascades to its targets) and the existing label-selector contract test. The idempotence test now expects one applied migration. Comments naming old migration numbers were updated.
- **Verification that nothing changed in the schema:**
  - PostgreSQL: the old chain and the new baseline, built in two scratch databases, give identical columns, indexes and constraints (411 rows compared);
  - SQLite: identical tables (columns, foreign keys), indexes and CHECK clauses;
  - column order inside a table was not compared on PostgreSQL.
- **Checks run:** `go test ./...` with PostgreSQL required: pass; `golangci-lint run ./...`: 0 issues.

## 2026-11-25 — Release channels: alpha and beta pre-releases (CI; branch audit/ci)

- **First version:** `initial-version` is `0.0.1` and the manifests start empty, so the first tags are `v0.0.1-alpha.1`, `v0.0.1-beta.1` and `v0.0.1`. Unverified until Release Please runs.
- **Channels by branch:** `main` releases stable versions (`v1.3.0`), `beta` releases `v1.3.0-beta.N`, `alpha` releases `v1.3.0-alpha.N`. Release Please adds the suffix itself (prerelease versioning); nobody types it. How it works and how to promote alpha → beta → main is in `.github/WORKFLOWS.md`, "Release channels".
- **`release.yml`:** selects the channel from the branch, passes per-channel config and manifest files to Release Please (`.github/release-please/config.*.json`, `manifest.*.json`, with separate changelogs so branch merges do not conflict), refuses a tag whose suffix does not match its branch, and starts pre-release notes with a "not for production" warning.
- **`ci.yml`:** runs on pushes to `main`, `beta` and `alpha`, and creates releases from all three.
- **`template-docker.yml`:** a pre-release image gets no `latest` and no `major.minor` tag (it keeps its exact tag and the branch tag `beta`/`alpha`).
- **Docs:** `WORKFLOWS.md` rewritten where it was stale (the "Before the first release" list described a review archive); `.github/SECURITY.md` says pre-releases get no security fixes.
- **Review of `.github`, not changed here:** scanner versions in `ci.yml` (govulncheck v1.1.4, gosec v2.22.4) predate Go 1.27; `actions/upload-artifact` and `actions/attest` are pinned by tag, not SHA; the workflows have never run on GitHub (all Phase 10).
- **Checks run:** all workflow YAML and release-please JSON parse; the tag-versus-branch guard and the tag regex were tested for stable, beta and alpha tags. **Not run:** the workflows themselves and Release Please (needs GitHub), actionlint (not installed). The prerelease version numbering follows Release Please's documented behavior and is unverified until the first run.

## 2026-11-25 — Security status, dev-only Compose defaults, CLI setup docs (Phase 21: S-20, docs; branch audit/final)

- **`docs/SECURITY.md` "Validation status":** rewritten. The old text said PostgreSQL, endpoint authorization and SSH policy were unproven; it now lists what the suite shows (the route authorization matrix, store contracts on both engines, SSH policy and host-key tests, the `test/ha` harness, govulncheck and gosec) and what is still not shown (production-like load, a penetration test, most alert paths).
- **Compose (S-20):** `docker-compose.yml` and `deployments/infra.docker-compose.yml` start with a "development only" header naming the plain HTTP, the default database password, PostgreSQL without TLS and unauthenticated NATS. No setting changed; container hardening and digest pinning remain open (S-20).
- **CLI docs:** `docs/cli/README.md` and `docs/cli/configuration.md` lead with `machinarchy login`; the token-by-hand setup stays for API tokens.
- **Checks run:**
  - `make vuln`: no unaccepted vulnerabilities in called code;
  - `docker compose -f docker-compose.yml -f deployments/infra.docker-compose.yml config -q`: valid;
  - `make gosec` could not run: the installed gosec binary was built with Go 1.26 and cannot load Go 1.27 packages. `make lint` runs gosec through golangci-lint (0 issues).

## 2026-11-25 — HA harness: the agent gateways share agent traffic (Phase 21: F20-09; branch audit/final)

- `test/ha`: a new scenario, run right after the baseline while both Control Managers are fresh, counts the lease renewals each gateway answers over 2 minutes and fails if either answers less than a fifth. It settles F20-09 (the Phase 20 counts were skewed by restarts).
- Result of the run: cm-1 36, cm-2 36 renewals; the NATS queue group shares agent traffic evenly.
- CONTRIBUTING lists the scenario; the harness now takes about 9 minutes.
- **Checks run:**
  - `MACHINARCHY_HA=1 go test -run 'TestHighAvailability/(baseline|gateways)' ./test/ha/`: pass, no process left running;
  - `golangci-lint run ./test/ha/...`: 0 issues.
  - The full harness was not re-run for this change.

## 2026-11-25 — CLI login, Access Profile and token commands (Phase 21: G-13C-03, part 2; branch audit/final)

- **`machinarchy login`:** prompts for the password without echo (`--password-stdin` for scripts; without a terminal it refuses to prompt) and stores the session token for the current context's user. A first login with `--server URL --context NAME` creates the cluster, user and context and makes it current when none is. The password is never stored or printed. The "no context" hint now starts with `login`.
- **Owner commands that needed `curl` before:**
  - `create profile NAME --connector ssh|agent` (`--username`, `--secret` by name or ID at its current version, `--auth`, `--host-key-policy`, `--supervisor`, `--description`) and `delete profile`;
  - `create token NAME --role reader|operator [--expires-hours N]`, `get tokens`, `delete token ID`;
  - `create agent-token --host NAME [--hostname H] [--ttl D]`, `get agent-tokens`, `delete agent-token ID`.
  - A new token is printed once; `-q` prints it alone so it can be piped into `config set-credentials --token-stdin`. The `get` lists never show token values.
- **Server:** a duplicate API token or environment name now returns code `already_exists` (it was `conflict`), so the CLI hint says to pick another name.
- **Docs:** the full user guide's steps 3, 4, 6 and 16 use `login`, `create profile` and `create token` instead of `curl`; README quick start and `docs/cli/commands.md` updated.
- **Checks run:**
  - `go test ./internal/cli/... ./internal/transport/...`: pass, with new tests for login (stored token, wrong password, no terminal, first login creating the context) and for every new command;
  - the guide's new commands, run against a scratch monolith (SQLite): login on an empty config, two profiles, token creation and the `-q` pipe, `get tokens`, re-login;
  - `golangci-lint run ./...`: 0 issues.

## 2026-11-25 — CLI rough edges (Phase 21: G-13C-03, part 1; branch audit/final)

- **Usage errors:** the hint now points at the help of the command that failed (`Run 'machinarchy logs operation --help' for its usage.`), not the list of all commands. Root-level errors keep the old hint.
- **`get hosts`:**
  - a new `REASON` column shows why a host is or isn't ready (`SSHVerified`, `HostKeyPendingApproval`, `AgentNotEnrolled`…), so the guide no longer needs `-o json | jq` for it;
  - an empty list prints `No resources found.` alone, not inside an empty table.
- **Breaking default output:**
  - `secret list` prints a table by default (`NAME ID PURPOSE VERSION UPDATED`);
  - `secret create` prints a line naming the new secret;
  - `-o json`/`-o yaml` give the JSON as before, and `-q` prints only IDs.
  - The guide's `jq` pipelines now pass `-o json`.
- **409 for a name that is taken:** the server's code is now `already_exists` (it was `conflict`), and the CLI hint says to choose another name instead of "retry with an up-to-date revision". ADR-034's code list is updated.
- **Docs:** the CLI guide's host tables now show the `REASON` column.
- **Checks run:**
  - `go test ./internal/cli/... ./internal/transport/...`: pass, with new tests for the command-specific hint, the secret table and JSON, the plain empty list, the reason column and the `already_exists` hint;
  - `golangci-lint run ./...`: 0 issues;
  - `make api-docs`: no change.

## 2026-11-25 — Agent host Ready follows enrolment and revocation at once (Phase 21: F17-04; branch audit/final)

- `store/agents`: binding a host (enrolment with a host-bound token) and revoking an agent each write a host event and its Control Manager delivery, in the same transaction, for every affected host. The host is reconciled within seconds, and its `Ready` condition (`AgentConnected`, `AgentNotEnrolled`) follows. Before, it waited for the next host resync, up to 5 minutes.
- `store/resources`: the outbox insert is shared as `InsertHostEvent` instead of being copied.
- A lease lapse is still noticed at the next resync; documented in `docs/operations.md`.
- **Test:** the store contract "capability operations" now checks one queued reconcile per binding and per revocation, on both engines. Before the fix: 0.
- **Checks run:**
  - `go test` for store, agentgateway, controlmanager and e2e: pass;
  - `golangci-lint run ./...`: 0 issues.

## 2026-11-25 — No accepted vulnerabilities left (Phase 21: D-14; branch audit/final)

- `scripts/security/govulncheck-allowlist.txt`: the entries for GO-2026-6875 and GO-2026-6872 are removed (owner approved), since Echo v4.16.6 fixes both. The file keeps its header; the script reads it.
- `docs/SECURITY.md`: "Accepted today: none".
- **Checks run:** `make vuln`: no unaccepted vulnerabilities in called code.

## 2026-11-25 — Faster resync takeover after a crash; recovery times documented (Phase 21: F20-08, F20-10; branch audit/final)

- **`controlmanager.Engine`:**
  - The cluster-wide resync lease lasts 1.25 × the resync interval, down from 2 × with a 2-minute floor. That still keeps one scan per interval cluster-wide.
  - A replica that finds the lease held now retries every quarter interval, at startup as well, instead of a full interval later. It is no longer logged as a failure.
  - After the holder crashes, the others resync within about 1.5 intervals (7.5 minutes by default), down from up to about 3.
- **Test:** `TestSurvivorTakesTheResyncLeaseSoonAfterItExpires`. Before the fix: the lease was taken after 1.03 s with a 1 s interval, and the TTL was 2 minutes. After: well under an interval and a TTL of 1.25 intervals; passes 5 of 5.
- **HA harness:** a new "SIGKILL during an outbox burst" scenario, sharing the burst code with the `SIGTERM` one. It passes, with all 120 hosts reconciled 5 s after the burst. In this run the killed replica had nothing queued, so it shows no host is lost; the resync takeover itself is covered by the unit test.
- **Docs:** `docs/operations.md` "High availability" lists each failure with its recovery time (F20-10).
- **Found on the way (F21-01, open):** the runtime-configuration API refuses any change to a restart-required setting (`controlManager.resyncSeconds`, worker counts, database settings), and nothing else sets them. They keep their defaults. Documented; recorded in AUDIT/21.
- **Checks run:**
  - `go test ./internal/controlmanager/ ./internal/bootstrap/`: pass;
  - `MACHINARCHY_HA=1` baseline and both burst scenarios: pass;
  - `golangci-lint run ./...`: 0 issues.

## 2026-11-25 — Lint 0, duplication cut, dead interface removed (Phase 21: D-15, Q-22, Q-23; branch audit/final)

- **Full `golangci-lint run ./...`: 15 issues → 0.**
  - 13 test uses of the deprecated `secrets.StaticKeyProvider` now use `LocalProvider`, and the alias is removed (no production user).
  - `api.APIError` is renamed `api.Error` (revive stutter). The package is internal, so no alias is needed.
  - One unused test parameter fixed.
- **Duplication** (the Phase 5 method: golangci-lint with `dupl` threshold 60): production fragments 26 → 20. The real duplications are extracted:
  - the gateway's two registration refusals → one `refuse` closure;
  - the poller's two live-output writes → `storeLive`;
  - the expired-Operation check in the run and capability paths → `Worker.expireIfPastDeadline`;
  - the agent store's row-scanning loops → generic `collect`.
- **The 20 remaining fragments are justified:**
  - Swagger annotation blocks around one-line handlers that already share `call`/`bind` (managed-resource handler 8, secret handler 2);
  - Cobra command declarations over the existing `managementRead` helper (CLI 6);
  - two typed `Submit…ForRule` entry points (2);
  - two 8-line queries of different tables (2).
- **Q-23:** `controlmanager.Queue` was declared and never used (the engine uses `*ResourceQueue`) and is removed.
- **Not run:** the `deadcode` tool (not installed, and downloading it was not approved). The `unused` linter reports nothing. `unparam` reports 6 test-helper parameters only.
- **Checks run:**
  - `golangci-lint run ./...`: 0 issues;
  - `go test` for secrets, cli, controlmanager, agentgateway, operationworker, store, hostaccess, service and transport: 31 packages pass.

## 2026-11-25 — ADR-034 amended to the implemented API design (Phase 21: D-15; branch audit/final)

- **Owner decision: amend rather than implement.** ADR-034 now records what the API does:
  - keyset pagination (`limit`, `cursor`, `{items, nextCursor}`);
  - the expected revision in the request (`revision`, `expectedRevision`, `expectTargetsHash`), with `409 conflict` or `targets_changed`;
  - `{error, code}` errors with the request ID in `X-Request-Id`, and unexpected errors logged (F20-06).
- RFC 9457 problem details and ETag/`If-Match` are deferred as an additive option. The ADR index row is updated.
- Docs only; no checks run.

## 2026-11-25 — `monolit` renamed to `monolith` (Phase 21: D-15; branch audit/final)

- **Renamed (owner decision):**
  - `cmd/monolit` → `cmd/monolith`;
  - binary `machinarchy-monolith`;
  - make targets `build-monolith`, `run-monolith`, `image-monolith`;
  - Compose service `monolith`;
  - telemetry service name `machinarchy-monolith`;
  - CI image and container names.
- **The old names keep working for one release:**
  - `make build` writes `bin/machinarchy-monolit` as a symlink, which `scripts/smoke.sh`, left unchanged, uses;
  - `build-monolit`, `run-monolit` and `image-monolit` print a deprecation note;
  - the image build and the Docker workflow template accept `MACHINARCHY_COMMAND=monolit`.
- **Docs:** README, architecture, operations (with a deprecation note), the CLI guide and troubleshooting, the development docs and examples.
- **Checks run:**
  - `go build ./...` and `make build`;
  - `make smoke`: OK, through the old binary name;
  - `go test ./internal/bootstrap/ ./test/e2e/`: pass;
  - `docker buildx build --check` with `MACHINARCHY_COMMAND=monolit`: no warnings.

## 2026-11-25 — Echo v4.16.6; Echo is kept (Phase 21: D-14; branch audit/final)

- `github.com/labstack/echo/v4` v4.16.4 → v4.16.6, which fixes GO-2026-6875 and GO-2026-6872. Both had been allowlisted as not exploitable here.
- ADR-058 (owner decision): keep Echo and upgrade when fixes appear; migrate to `net/http` only if Echo stops shipping security fixes.
- `make vuln` reports both allowlist entries as no longer reported. They are not removed yet: the file is under `scripts/` and needs the owner's go-ahead.
- **Checks run:**
  - `govulncheck ./...`: no vulnerabilities found;
  - `make vuln`: no unaccepted vulnerabilities;
  - `go test` for transport, bootstrap and e2e: pass.

## 2026-11-25 — Runner test waits long enough under load (Phase 20; branch audit/ha)

- `TestTimeoutWithoutProcessGroupKillsTheTree` waited 5 s for the supervisor to record its branch. In the full suite, with every package running in parallel, that wasn't enough, and the test failed once. It now waits up to 20 s, like the file's other bounded waits.
- **Checks run:**
  - the runner F20-07 tests with `-count=3`: pass;
  - full `go test ./...` with PostgreSQL required: pass, with no process left behind.

## 2026-11-25 — CONTRIBUTING: audit rule and HA harness (Phase 20; branch audit/ha)

- The audit rule now matches F20-05: intents and Operation outcomes are audited; system-driven progress is not.
- How to run `test/ha` (`MACHINARCHY_HA=1`, Docker, about 7 minutes, `MACHINARCHY_HA_LOG_DIR`).
- Docs only; no checks run.

## 2026-11-25 — HA verification harness (Phase 20: D-16; branch audit/ha)

- **`test/ha`:** real binaries in a multi-replica topology, all started at once.
  - PostgreSQL in its own Docker container on a named volume, so a restart keeps the data;
  - NATS in operator mode, with a cuttable TCP proxy in front of each Control Manager;
  - 2 API replicas behind a load balancer with failover;
  - 2 Control Managers;
  - 3 agents with host-bound tokens;
  - 6 SSH hosts on 3 test servers.
  
  It runs only with `MACHINARCHY_HA=1` and needs Docker. `MACHINARCHY_HA_LOG_DIR` keeps the process logs of a failed run. `MACHINARCHY_HA_LOAD_KINDS` limits the load mix.
- **Scenarios:** baseline; `SIGKILL` a Control Manager mid-Operation (detached, attached, capability burst); restart PostgreSQL; partition one Control Manager from NATS for 30 s; `SIGTERM` during a 120-host burst; a one-minute load profile. The load profile takes latency from the server's timestamps and samples `pg_stat_activity` and the audit-lock holders.
- **Findings fixed in separate commits:** F20-01 to F20-07 (see their entries).
- **Checks run:** `MACHINARCHY_HA=1 go test -v ./test/ha/` on a laptop (i7-9750H, Docker Desktop): every scenario passes, in 414 s.
  - Kill: detached `Succeeded` with one launch per target; attached `Interrupted`; capability burst `Succeeded` with one request per target.
  - PostgreSQL restart: ready again in 3.2 s.
  - NATS partition: capability Operations in 2.2 s.
  - Burst: all 120 hosts reconciled 5 s after it.
  - Load: 82 Operations per minute.

    | Kind | p50 | p95 |
    |---|---|---|
    | Attached `uptime` (6 hosts) | 690 ms | 910 ms |
    | Capability (3 agents) | 1.0 s | 1.13 s |
    | Detached `sleep 1` (6 hosts) | 7.3 s | 7.5 s (5 s first poll interval) |

  - Without `MACHINARCHY_HA` the package skips (`go test ./test/ha/`: ok).

## 2026-11-25 — Lease owner IDs are logged at startup (Phase 20; branch audit/ha)

- The Operation worker logs `operation worker started` with `owner_id`, and the Control Manager engine logs `control manager engine started` with `instance_id`. These are the `owner_id` values written to `resource_leases` and to outbox claims, so an operator, or the HA harness, can tell which process holds a lease. Before, they were random IDs that appeared nowhere else.
- Checks run: `go build ./...`; the HA harness uses both lines to find the lease holder before killing it.

## 2026-11-25 — Detached-run supervisor always ends and enforces its timeout (Phase 20: F20-07; branch audit/ha)

- **Found during the HA load profile:** the laptop's load average was about 860, with 75 % system CPU. Nineteen detached-run supervisors (`wrapper`) left by earlier test runs had been looping on `ps` and `awk` for up to 4 hours. On a real host, the same supervisor would burn CPU forever.
- **Two defects in `internal/hostaccess/runner/runner.sh` (owner approved editing it):**
  1. **Tree walk never ended.** Without a process group, `signal()` walks the process tree. Its work list always carried a separator, so `[ -n "$todo" ]` never became false, and the loop ran `ps` and `awk` forever. It now stops when `set -- $todo` leaves no pid.
  2. **Timeout not enforced once the directory was gone.** The watchdog marked the timeout with `: >"$d/timedout"`. A failed redirection on the special built-in `:` ends a POSIX shell, so with the state directory removed, the watchdog exited and never signalled the command.
     - The marker is now written with `printf`.
     - Whether the command has its own process group is now kept in a variable instead of re-read from the directory, so the whole group is still signalled.
- **Tests (both fail against the old script):**
  - `TestSupervisorEndsWhenItsDirectoryIsGone`: the command and supervisor still ran 25 s after the timeout.
  - `TestTimeoutWithoutProcessGroupKillsTheTree`: a fake `ps` forces the tree walk; the supervisor never ended.
  - Both run on `sh` and `dash`.
- **Test hygiene:** the runner and detached-worker tests launched commands with a 600 s timeout and left them running when the test ended. Their cleanup now kills every process under the test's temporary home. A full run of both packages leaves no process behind (checked).
- **Checks run:**
  - `go test ./internal/hostaccess/... ./internal/operationworker/`: pass;
  - lint: 0 issues.

## 2026-11-25 — The cause of an unexpected 500 is logged (Phase 20: F20-06; branch audit/ha)

- **Found by the HA load profile:** 62 `POST /api/v1/managed/operations` requests failed with `500 request failed`, each after exactly 25 s (the request deadline). The API logs had only the status line: `httperr.FromError` turned unknown errors into a generic 500 without recording the cause anywhere.
- **Fix:** `FromError` logs an error with the request ID, method, route and the cause. The client still gets no detail; the request ID in the response leads to the log line.
- **Test:** `TestUnexpectedErrorsAreLogged`. Before the fix nothing was logged.
- **Checks run:** `go test ./internal/transport/http/...`: pass. Lint: 0 issues.

## 2026-11-25 — The audit trail records intents and outcomes, not system progress (Phase 20: F20-05; branch audit/ha)

- **Found by the HA load profile:** at about one Operation per second plus the periodic host resync, both Control Managers timed out on `lock audit chain`. Statements hit the statement timeout, agent results were "not stored; redelivered" (adding load), and submissions failed with 500. Each audited write takes the workspace's audit-chain lock until it commits, and system-driven progress was audited:
  - every host reconcile (`resource_host.updated`, every 5 minutes for every host, contrary to SECURITY.md);
  - an Operation starting;
  - every target transition;
  - every detached launch;
  - every capability dispatch.
  
  A larger connection pool made it worse.
- **Owner decision:** audit intents and outcomes only.
- **No longer audited:** a reconcile's status update (`ObserveHost`), Operation start, `UpdateOperationTarget`, `RecordTargetLaunch`, `DispatchCapabilityTarget`. Their state is in the rows.
- **Still audited:**
  - every API or human action;
  - an Operation's creation, cancel request and final outcome;
  - a host presenting a changed key (`resource_host.host_key_changed`);
  - TOFU and owner key trust;
  - host creation, update and deletion.
- **Docs:** `docs/SECURITY.md` audit section now matches the code.
- **Test:** store contract "audit records intents and outcomes" (both engines). Before the change it failed with `[resource_host.created resource_host.updated]` after one reconcile.
- **Checks run:**
  - `go test` with PostgreSQL required for store, service, operationworker, controlmanager and hostaccess: pass;
  - lint: 0 issues.
- **Not yet re-measured:** the load profile after this change is recorded in AUDIT/20.

## 2026-11-25 — A stopping Control Manager waits for its components (Phase 20: F20-04; branch audit/ha)

- **Found by the HA harness:** after a graceful `SIGTERM` to one of two Control Managers during a burst of 120 host creations, 5–8 hosts were never reconciled, not even after 7 minutes.
  - Their outbox events were acknowledged, some still had host leases from the stopped replica, and the stopped replica still held the cluster-wide resync lease (10-minute TTL). The surviving replica therefore skipped its periodic resync.
  - The stopped replica's log showed no drain and no lease release.
- **Root cause:** `bootstrap.combinedWorkers.Start` (the engine, the Operation worker and the agent gateway) returned as soon as the context ended. `ctx.Done()` was ready on every pass of its wait loop, so it counted out the components without waiting for any of them.
  - The process then closed the database and exited while the engine was still draining its queue and before it released its leases.
  - Every graceful stop of a Control Manager or monolith was affected.
- **Fix:** the loop waits for every component's result; the end of the context only triggers the cancellation, once. `runComponents` still bounds the whole wait with the shutdown budget and leaves the database open if a component overruns it.
- **Test:** `TestCombinedWorkersWaitForEveryComponent`, with a component that takes 300 ms to stop. Before the fix, `Start` returned with that component still running.
- **Checks run:** `go test ./internal/bootstrap/`: pass. Lint: 0 issues.

## 2026-11-24 — The first owner is created in one transaction (Phase 20: F20-03; branch audit/ha)

- **Found by the HA harness (intermittent):** replicas starting together on an empty database all run `BootstrapOwner`. The winner created the user as a reader and promoted it to owner in a second transaction. A replica that checked in between saw an existing account that was not an owner, and stopped with `bootstrap username "admin" already exists but is not a workspace owner`. A winner crashing in that window would have left every later start failing the same way.
- **Fix:**
  - `accounts.Store.CreateOwner` writes the user, the owner membership and the audit event in one transaction.
  - `BootstrapOwner` uses it when the store provides it, and otherwise keeps the two-step path (test fakes).
  - `CreateUser` shares the code.
- **Test:** `TestConcurrentBootstrapOwner`: 8 concurrent bootstraps per round, 3 rounds, on PostgreSQL. Before the fix every run had failing replicas; after it, 3 runs (9 rounds) produced exactly one owner and no errors.
- **Checks run:**
  - `go test ./internal/service/` and the store test with PostgreSQL: pass;
  - lint: 0 issues on the changed packages.

## 2026-11-24 — API replicas serve the agent signing keys (Phase 20: F20-02; branch audit/ha)

- **Found by the HA harness:** in a split deployment (API replicas plus Control Managers), `GET /api/v1/agents/controller-key` and every signing-key rotation endpoint (Phase 16) returned 503 from the API replicas. Only processes that run the agent gateway had a key manager, so agents could not be set up and keys could not be rotated through the API. It worked only in the monolith.
- **Fix:**
  - `agentkeys.NewPublicOnly` reads the key list, follows changes (5 s refresh), and stages, activates and discards keys. It never resolves a private seed.
  - Bootstrap builds one in every process without a gateway.
  - Until a gateway has created a key, the endpoints answer 503 and the refresh loop logs nothing.
- **Test:** `TestPublicOnlyManagerServesTheAPI`: an API-side manager stages and activates; the Control Manager follows; the API side made zero seed reads.
- **Checks run:** `go test ./internal/agentkeys/ ./internal/bootstrap/`: pass. Lint: 0 issues.

## 2026-11-24 — Replicas starting together migrate in turn (Phase 20: F20-01; branch audit/ha)

- **Found by the HA harness:** with two API replicas and two Control Managers starting at once on an empty PostgreSQL database, one replica crashed. The error was `migrate postgres database: duplicate key value violates unique constraint "pg_type_typname_nsp_index"`: two processes created the same table at the same moment. Deployments start replicas together on every rollout.
- **Fix:** `store.Migrator.Up` takes the session advisory lock `pg_advisory_lock` on a dedicated connection on PostgreSQL before it reads anything.
  - Each replica waits its turn, then finds the migrations already applied.
  - The lock is released explicitly; the database also releases it if the process crashes and its connection closes.
  - SQLite is unchanged: one process per database.
- **Test:** `TestConcurrentPostgresStartup` starts 4 stores at once on a fresh schema. It failed on every run before the fix; it passed 5 of 5 after.
- **Checks run:**
  - `go test ./internal/store/` with PostgreSQL required: pass;
  - lint: 0 issues.

## 2026-11-24 — Egress policy checks IPv4 inside NAT64, 6to4 and Teredo (Phase 19: S-19; branch audit/data-path)

- `pkg/netpolicy`: `CheckAddr` now decodes the IPv4 address that an IPv6 address carries and checks it under the same policy (metadata addresses, Deny ranges, loopback, link-local, private). The IPv6 address is refused if that IPv4 address would be.
  - NAT64 `64:ff9b::/96` (RFC 6052);
  - 6to4 `2002::/16` (RFC 3056);
  - Teredo `2001::/32` (RFC 4380): both the server and the inverted client address.
- **Before:** for example, `64:ff9b::a9fe:a9fe` (the metadata address 169.254.169.254) and `2002:c0a8:101::1` (192.168.1.1) counted as public IPv6 addresses and were allowed.
- **Tests:**
  - `TestEmbeddedIPv4IsChecked`: 11 denied cases (all allowed before the fix) and 4 allowed ones, including `2001:db8::1`, which is outside the Teredo range.
  - New `FuzzEmbeddedIPv4`: 20 s, no failures.
  - `FuzzParsePrefixes` corpus extended with the NAT64, 6to4 and Teredo prefixes: 10 s, no failures.
- **Checks run:** `go test ./pkg/... ./internal/hostaccess/... ./internal/config/`: pass. Lint: 0 issues.

## 2026-11-24 — Database statement timeout below the request deadline (Phase 19: Q-20; branch audit/data-path)

- **`store.Config.StatementTimeout`:**
  - PostgreSQL: set as the `statement_timeout` runtime parameter of every connection. The DSN is now parsed with `pgx.ParseConfig` and opened with `stdlib.OpenDB`.
  - SQLite: the value becomes the busy timeout.
  - Migrations run `SET LOCAL statement_timeout = 0`; `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT` still bounds them.
- **Bootstrap:** derives the value with `HTTPConfig.StatementTimeout()`: the request deadline minus 5 s, and at least half of it. That is 20 s for the default 25 s, so a slow statement ends in the database before the response is abandoned.
- **Tests:**
  - `TestPostgresStatementTimeout`: every new connection reports `300ms`, and `pg_sleep(3)` fails with SQLSTATE 57014 within 2 s.
  - `TestSQLiteBusyTimeoutFollowsStatementTimeout`.
  - `TestStatementTimeoutStaysBelowTheRequestDeadline`.
  - Before the fix: `statement_timeout = "0"` and busy timeout 5000.
- **Docs:** the `docs/operations.md` Timeouts table gains the statement row. It also replaces the stale "Synchronous agent call" row (`invoke` was removed in Phase 17) with the capability timeout.
- **Checks run:**
  - `go test` with PostgreSQL required for store, bootstrap, config, operationworker and e2e: pass;
  - lint: 0 issues.

## 2026-11-24 — Outbox claims are released within a bound on stop (Phase 19: Q-18; branch audit/data-path)

- **`controlmanager.Engine.dispatchBatch`:** when the dispatcher stops with deliveries claimed, it hands them back through one shared context. That context is detached from the cancelled stop context and cancelled `stopReleaseTimeout` (2 s) after the first release.
  - Before, one path used `context.Background()` with no timeout, so a hung database blocked shutdown forever. The `QueueShuttingDown` path passed the cancelled context, so its release always failed at once.
  - A failed release is logged; the delivery is reclaimed after its lease.
- **Test:** `TestStoppingDispatcherReleasesClaimsWithinABound`, with an outbox whose `Retry` hangs.
  - Before the fix: `dispatchBatch` never returned (test timeout after 3 s).
  - After: 3 claims released within the shared bound, and the first release didn't start cancelled.
  - Also run with `-race -count=3`.
- **Checks run:** `go test ./internal/controlmanager/`: pass. Lint: 0 issues.

## 2026-11-24 — Runtime-config apply rolls back only what it applied (Phase 19: Q-16; branch audit/data-path)

- `runtimeconfig.PreparedApply` documents its contract and gains an optional `Abort`:
  - `Rollback` undoes a `Commit`;
  - `Abort` releases a prepared change that will never be committed.
- **`SnapshotManager.Reload`:**
  - A failed Commit at participant i rolls back i down to 0, newest first, and aborts the participants after i. Before, it rolled back every prepared participant, including ones never committed.
  - A failed Prepare aborts the prepared participants. Before, it rolled them back.
  - The leftover `_ = i` is gone.
- **Tests:**
  - `TestCommitFailureRollsBackOnlyWhatWasApplied` and `TestPrepareFailureAbortsWithoutRollback` check the exact call order. Both failed before the fix (`c.rollback` on a never-committed change; rollbacks after a failed Prepare).
  - `TestApplyIsAllOrNothing` now expects no rollback when nothing was committed.
- **Checks run:** `go test ./internal/runtimeconfig/ ./internal/bootstrap/`: pass. Lint: 0 issues.

## 2026-11-24 — Host resync pages through an index (Phase 19: Q-08; branch audit/data-path)

- **Migration 000010 (both engines):** `idx_managed_hosts_keyset ON managed_hosts(workspace_id, id)`.
- **`ListHostKeys`:** uses the row-value predicate `(workspace_id, id) > (?, ?)` instead of `workspace_id > ? OR (workspace_id = ? AND id > ?)`. The query is exported as `resources.HostKeysQuery` so a test can check its plan.
- **Before:**
  - SQLite: `MULTI-INDEX OR` plus `USE TEMP B-TREE FOR ORDER BY`;
  - PostgreSQL: `Incremental Sort` over a scan that filtered every row.
- **After:**
  - SQLite: `SEARCH managed_hosts USING COVERING INDEX idx_managed_hosts_keyset ((workspace_id,id)>(?,?))`;
  - PostgreSQL: `Index Only Scan using idx_managed_hosts_keyset`, `Index Cond: (ROW(workspace_id, id) > ROW(...))`.
- **Test:** store contract "host resync keyset uses an index" on both engines (PostgreSQL with sorts and sequential scans disabled). It failed before the fix on both.
- **Checks run:**
  - `go test ./internal/store/... ./internal/controlmanager/...` with PostgreSQL required: pass;
  - lint: 0 issues.

## 2026-11-24 — SQLite connection settings survive a reconnect (Phase 19: Q-10; branch audit/data-path)

- `internal/store/sqlite`:
  - `foreign_keys(1)` and `busy_timeout` are now DSN `_pragma` parameters, so the driver applies them to every connection it opens. Before, they were set with `Exec` on whichever connection ran it, and a reopened connection had foreign keys off and no busy timeout.
  - `Config.BusyTimeout`, default 5 s.
  - `Configure` keeps enabling WAL (stored in the file) and now verifies that foreign keys are on.
  - A database path containing `?` or `#` is refused, since the path becomes a DSN.
- **Tests:**
  - `TestPragmasSurviveReconnect` forces a new connection for every query. Without the fix it fails with `foreign_keys=0 busy_timeout=0`.
  - `TestOpenDBRefusesAQueryInThePath`.
- **Checks run:** `go test ./internal/store/sqlite/ ./internal/store/`: pass. `golangci-lint run --new-from-rev=HEAD ./...`: 0 issues.

## 2026-11-24 — Label selectors run in the database (Phase 18: A-12; branch audit/scale)

- **Migration 000009 (SQLite and PostgreSQL):** `managed_host_labels(host_id → managed_hosts ON DELETE CASCADE, workspace_id, label_key, label_value)`.
  - Primary key `(host_id, label_key)`; lookup index `(workspace_id, label_key, label_value, host_id)`.
  - Backfilled from `managed_hosts.labels` (`json_each` / `jsonb_each_text`).
  - The store rewrites the rows only in the transaction of a label change (`UpdateHostMetadata`) or a host insert; status updates don't touch them.
- **Domain:**
  - `Selector.LabelConstraints` turns label requirements into conditions every match satisfies: `=`/`in` become `LabelIn` (`LabelExists` with wildcards), `!=`/`notin` become `LabelNotIn` (nothing with wildcards), plus existence and non-existence.
  - `resource.IsHostBuiltinField`.
  - `HostListFilter` gains `Labels` and `Lookup` (ID or name, ignoring case).
- **Store:** positive conditions use `id IN (SELECT host_id …)` through the lookup index; negative ones use `id NOT IN (…)`.
- **Service:**
  - Host listings with a selector page through the database's candidates and apply the selector exactly. The 5,000-row scan cap is gone.
  - Previews and submissions load only the candidates: every host for `all`, label-filtered hosts that match the selector, and the hosts named in include and exclude. The 10,000-host limit now counts matched hosts, not the whole inventory.
- **Tests:**
  - store contract on both engines: 14 selector shapes produce the same result through SQL candidates as the selector alone; label changes and deletes update the index; workspace isolation; ID or name lookup; paging;
  - migration 9 backfill test (SQLite).
- **Benchmark** `BenchmarkHostSelectors`, laptop (i7-9750H), 10 iterations each:

  | Engine, hosts | Selective list page | Selective preview | `canary,tier!=batch` preview | No label requirement (full scan) |
  |---|---|---|---|---|
  | SQLite, 10k | 16 ms | 13 ms | 10 ms | 0.30 s |
  | SQLite, 50k | 81 ms | 135 ms | 55 ms | 1.31 s |
  | PostgreSQL, 10k | 14 ms | 9 ms | 38 ms | 0.38 s |
  | PostgreSQL, 50k | 54 ms | 57 ms | 150 ms | 1.89 s |

  The selective selector is `tier=db,zone=z9`, 1 % of hosts. Every case finishes well within the 25 s request deadline. Before this change, a preview over an inventory larger than 10,000 hosts failed.
- **Docs:** `docs/operations.md` "Upgrades and schema" (migration 9, selectors at scale).
- **Checks run:**
  - `go test` with PostgreSQL required for store, service, transport, domain, hostaccess and bootstrap: pass;
  - `golangci-lint run --new-from-rev=HEAD ./...`: 0 issues.

## 2026-11-24 — Attached runs fan out to RunSpec.Concurrency (Phase 18: D-10; branch audit/scale)

- **Operation worker:** attached (non-detached) runs used to execute their targets one after another, whatever `RunSpec.Concurrency` said. They now run `Concurrency` targets at a time (1–20); the SSH capacity limiter still caps the total.
  - Before each launch, the worker checks the deadline, cancellation and its own shutdown.
  - After a stop, no new target starts. Running targets finish (cancel closes their sessions), and the Operation is finished only after all of them have returned (`Cancelled`, `TimedOut` or `Interrupted`, as before).
  - The per-target body moved into `runAttachedTarget`, unchanged.
- **Capability targets:** already dispatched all at once (each agent runs on its own host); documented.
- **CLI:**
  - `run --concurrency N` (1–20);
  - the default is 5 with `--wait` (was 1, so attached CLI runs never fanned out) and 20 for detached launches;
  - both are capped by the host count.
- **Tests:**
  - with a fake connector at 300 ms per target: 12 targets at 4 took 930 ms (ideal 900 ms, sequential 3.6 s); 5 at 1 took 1.53 s; 3 at 20 took 310 ms; peak concurrency equalled the limit;
  - cancel mid-run starts no further target and ends `Cancelled`;
  - a worker stop leaves no target `Running` and ends `Interrupted`;
  - CLI `--concurrency` defaults and limits.
- **Checks run:**
  - `go test -race -count=3` for the fan-out and capability worker tests: pass;
  - `go test` for operationworker, hostaccess (real SSH), service, bootstrap, cli and e2e: pass;
  - `golangci-lint run --new-from-rev=HEAD ./...`: 0 issues.

## 2026-11-24 — Execution policy checks arguments (Phase 18: D-11/S-12; branch audit/scale)

- **Policy model (owner decision):** argument templates. Each policy entry is a program followed by one pattern per argument:
  - literals;
  - placeholders `{unit}`, `{word}`, `{int}`, `{path}` and `{any}`, none of which matches an argument starting with `-`;
  - an optional final `*` for any remaining arguments.

  A command must match one of its program's entries. `ExecutionPolicy.Check` takes the whole argv, and the service and the worker (at submit and at run time) call it that way.
- **Breaking:** a bare program name used to allow any arguments; it now allows none. `PROGRAM *` restores the old behaviour for one program. `docs/operations.md` "Execution policy" has the upgrade note and the runtime-config command to change the policy.
- **Refusals:** a refused command now gets HTTP 403 `execution_not_allowed` instead of 500 (guide known problem, G-13C). The message names the program and its allowed entries, never the arguments. The CLI hint explains how an owner adds an entry.
- **Runtime configuration:** entries may contain spaces, and validation errors say what is wrong with an entry.
- **Bootstrap:** seeds the runtime configuration from the normalized entries.
- **Quoting:** `domain.QuoteArgv` remains the only quoting implementation (unified in Phase 5). A new test sends hostile arguments through a real `/bin/sh`.
- **Tests:**
  - template matching with 20 argument-abuse cases (AUDIT/02 S-12);
  - parsing errors;
  - a new fuzz target, `FuzzArgumentTemplates`: about 950k runs in 20 s, no failures;
  - `FuzzQuoteArgv`: 10 s, no failures;
  - service refusal of allowed-program-but-wrong-arguments;
  - the HTTP mapping and the CLI hint.
- **Docs:**
  - operations guide "Execution policy";
  - SECURITY.md;
  - `.env.example`;
  - the guide's lab policy, now quoted because entries contain spaces, plus its known-problem note.
  - The guide's lab policy was checked by sourcing it and matching every command the guide runs.
- **Checks run:**
  - `go build ./...` and `go vet ./...`: clean;
  - `golangci-lint run --new-from-rev=HEAD ./...`: 0 issues;
  - `go test ./internal/... ./cmd/...`: pass.

## 2026-11-24 — Docs for capability Operations (Phase 17; branch audit/capability-ops)

- `docs/operations.md`:
  - "Enrolling a host" covers agent Access Profiles, agent hosts without an endpoint, and `hostId` tokens.
  - New "Capability Operations" section: submission, status mapping, `Lost`, the dispatch error classes, and agent-host `Ready` reasons.
  - The `invoke` note is gone.
- `docs/cli/commands.md`: `create host` without `--endpoint` for agent hosts; `run --capability`.
- `README.md`: the API table drops `/{id}/invoke`.
- Known limitation (documented): an agent host's `Ready` condition updates at the next host resync (5 minutes by default) after its agent enrols. Dispatch does not depend on it.
- Docs only; no checks run for this entry.

## 2026-11-24 — E2E tests run capability Operations (Phase 17; branch audit/capability-ops)

- `test/e2e`: both tests use capability Operations instead of the removed `POST /api/v1/agents/{id}/invoke`. New helpers are in `test/e2e/capability_test.go`.
- `TestAgentEnrolsAndRunsCapabilitiesThroughMachinarchy`:
  - two agent hosts, each enrolled with its own host-bound token;
  - `runtime.info` over both, with per-target output checked;
  - `shell.exec` fails with the agent's code;
  - after revocation, the host's target fails `agent_not_bound`;
  - the second agent stops cleanly.
- `TestControllerSigningKeyRotation`: an Operation submitted just before a controller restart finishes `Succeeded` after it.
- Checks run: `go test -count=1 ./test/e2e/` passes in 15.7 s when run alone. It took 40–80 s when other packages ran at the same time, which is why it is committed separately from the code.

## 2026-11-24 — Agent capabilities run as Operations (Phase 17: A-05, M-7, M-8, M-9; branch audit/capability-ops)

Implements ADR-057.

- **Domain:**
  - `OperationKind=Capability` with `CapabilitySpec{name, input, timeoutSeconds}`: the name is lowercase words joined by dots, the input is a JSON object of at most 16 KiB, and the timeout is 1–3600 s.
  - `Run` stays SSH-only.
  - Access Profile connector `agent`, which takes no username, credential, host-key or execution settings.
- **Migration 000008 (SQLite and PostgreSQL):**
  - the `Capability` operation kind;
  - `agent_enrollment_tokens.host_id`;
  - `agent_host_bindings`;
  - `operation_agent_commands`.
  - SQLite rebuilds `operations` and `operation_targets` together (copy both, then drop): rebuilding only the parent would cascade-delete targets. `TestSQLiteMigration8KeepsOperations` covers it.
- **Host binding:**
  - an enrolment token with `hostId` binds the enrolling agent to that managed host;
  - re-enrolment replaces the binding;
  - revoked agents serve no host;
  - tokens for unknown hosts are refused;
  - binding is audited as `agent.host_bound`.
- **Dispatch (M-9):** the Operation worker routes Capability Operations to agents. One durable command is written per target, in the same transaction that marks the target Running.
- **Relay (M-7):**
  - publishes with `Nats-Msg-Id` = command ID;
  - marks a command published only after the PubAck;
  - retries with backoff;
  - fails a target `agent_command_undelivered` when its command expires unsent.
- **Results (M-8):**
  - stored before the gateway acks them;
  - status mapping: `unknown` → `Interrupted` (never retried), no result by the due time → `Lost` (`no_result`);
  - duplicates are idempotent;
  - a result from the wrong agent is refused.
- **Cancel and restart:** cancelling sends `operation.cancel` to running targets. Capability Operations resume after a controller restart.
- **Ready:** agent hosts report `Ready` from their agent's lease. They are never contacted over SSH.
- **Removed:** `POST /api/v1/agents/{id}/invoke` and its synchronous waiters (A-05).
- **API:** `POST /api/v1/managed/operations` takes exactly one of `run` or `capability`. Each kind requires targets on a matching connector. Readers don't see a capability's input. API docs are regenerated.
- **CLI:**
  - `run --capability NAME [--input JSON]`;
  - `create host` needs `--endpoint` only for SSH hosts.
- **Fix found by the new tests:** the service checked a credential SecretRef even for agent profiles, so agent Access Profiles could not be created.
- **Tests:**
  - store contract (both engines);
  - migration 8;
  - worker flow on a real store with a fake transport: dispatch and relay with a refused first publish, results and duplicates, controller restart, status mapping, `Lost`, undelivered command, cancel, undispatchable targets;
  - domain validation, the reconciler's agent-host conditions, the HTTP handler, and the CLI.
  - The e2e tests move to capability Operations in the next commit; at this commit they still call the removed `invoke`.
- **Checks run:**
  - `go build ./...` and `go vet ./...`: clean;
  - `golangci-lint run --new-from-rev=HEAD ./...`: 0 issues;
  - `go test -race -count=3` on the worker capability tests: pass;
  - `go test ./...` with PostgreSQL required (`MACHINARCHY_REQUIRE_POSTGRES_TESTS=1`), together with the next commit's e2e tests: pass.

## 2026-11-24 — CLI guide step 16 shows the owner's secrets (owner report; branch audit/capability-ops)

- `docs/cli/user-full-guide.md` step 16: `machinarchy --context lab secret list` printed `[]`, which came from a separate fresh lab. A reader following the guide sees `lab-key` and `lab-password` from step 5. The example now prints their names through `jq`.
- Docs only; no checks run.

## 2026-11-24 — Audit Phase 17: ADR-057, agent capabilities as Operations (branch audit/capability-ops)

- `docs/adr/ADR-057-capability-operations.md` records the design and the owner's three decisions:
  - capability work extends `/api/v1/managed/operations` (`OperationKind=Capability`);
  - `POST /api/v1/agents/{id}/invoke` is removed;
  - hosts are bound to agents through a per-host enrolment token.
- The ADR also covers the `agent` Access Profile connector, the PubAck-gated command relay with `Nats-Msg-Id` (M-7), persist-then-ack results with a status mapping where `unknown` is never retried (M-8), `Lost` targets on no result, and restart behaviour.
- Docs only; implementation follows in later commits.

## 2026-11-24 — CLI guide step 15 works in zsh (owner report; branch audit/keys)

- **Bug:** `docs/cli/user-full-guide.md` built `KEYS` as one space-separated string and passed it unquoted (`… $KEYS`). zsh, the macOS default shell, does not split unquoted parameters, so the CLI received a single argument and failed with `unknown flag: --trust SHA256:… --trust …`.
- **Fix:** an array, `KEYS=($(… | jq -r '.spec.accessTarget.trust[] | "--trust", .'))`, passed as `"${KEYS[@]}"`, plus a short note on why. The printed output in the guide is unchanged.

### Verification

- With sample host JSON, bash 3.2 and zsh both pass 4 separate arguments (`--trust`, fingerprint, `--trust`, fingerprint), and `echo "${KEYS[@]}" | cut -c1-80` prints the line the guide shows.

## 2026-11-24 — Docs check after Phases 14–16 (owner request; branch audit/keys)

- **Links:** a script resolved every relative link and `#anchor` in `README.md`, `CONTRIBUTING.md` and `docs/` (77 files, `docs/archive` excluded). Two links pointed at a removed `#quick-start` heading; one was also relative to the wrong README. Both now point at the project README's "Run locally" (`docs/cli/README.md`, `docs/cli/example-cli.md`).
- **Settings:** all 56 `MACHINARCHY_*` settings read by `internal/config` appear in `README.md`, `.env.example`, `docs/operations.md` or `docs/runbook.md`. The reverse check found only two placeholder shell variables in `docs/SECURITY.md` curl examples (not settings).
- **Stale references:** none left for `NEXT_PUBLIC_KEY`, `make run-cli --`, `StaticKeyProvider` or a required signing-key file.
- **`machinarchy secret rewrap` help** (`internal/cli/commands/management.go`) still described secrets only ("Rewrap stored DEKs under the active external key"). It now says it moves secrets and Operation data, repeats until `done`, and keeps the old key until older backups expire; the flag texts and the confirmation prompt are updated too. The OpenAPI summary of `POST /api/v1/secrets/rewrap` is updated likewise; spec regenerated.
- `docs/cli/user-full-guide.md`: "A session lasts 24 hours" now names the setting (the default `MACHINARCHY_SESSION_TTL`).

### Verification

- The link check reported 0 problems after the fix. `go build ./...`; `go test ./internal/cli/... ./internal/transport/http/v1/...` passed; `secret rewrap --help` shows the new text; golangci-lint `--new-from-rev` 0 issues.

## 2026-11-24 — Back to `make run-cli ARGS="…"` only (owner decision; branch audit/keys)

- `mk/build.mk`: removed the `make run-cli -- …` support (`2b0050f`, `2f10e27`). `run-cli` is again `$(call run_with_env,./cmd/machinarchy)` with `ARGS`, byte-identical to before. Why: the `--` form relied on reading make's own command line through `ps`, lost quoting, ran make targets named like CLI words, and let `NAME=…` words change make's own settings. `ARGS` has none of these problems.
- Docs (`README.md`, `docs/cli/README.md`, `docs/cli/user-full-guide.md`, `docs/development/getting-started.md`, `docs/development/local-environment.md`, `docs/examples/example.md`) use `ARGS="…"` again. The notes on `.env`/`ENV_FILE` (the cause of the earlier lab login failure) and the troubleshooting entry stay.

### Verification

- `git diff 2b0050f~1 -- mk/build.mk` is empty: the Makefile is as before the `--` change.
- Make 3.81, scratch CLI context on a closed port: `ARGS="create host … --label tier=web --label auth=key"` and `ARGS='run --host ssh-key --yes -- sh -c "echo hi"'` both parsed and reached the API (connection refused); `make help` shows the `ARGS` usage.

## 2026-11-24 — `make run-cli -- …` passes arguments containing `=` (owner report; branch audit/keys)

- **Bug:** `make run-cli -- create host … --label tier=web --label auth=key` failed with `label "--label" must be KEY=VALUE`. Make takes any word containing `=` as a make variable, so those words never reached the CLI.
- **`mk/build.mk` fix:** `run-cli` now has its own recipe. With arguments after `--` (and no `ARGS` on the command line), the recipe reads make's own command line (`ps -o command= -p $PPID`) and passes everything after the first ` -- `, in order. Words containing `=` arrive, and a later `--` (`run … -- uptime`) is kept. Globbing is off (`set -f`) and nothing is `eval`ed. Without `ps` it falls back to the goals, as before. `ARGS="…"` is unchanged and still the way to pass quoted arguments.
- **Docs:** the `=` caveat is removed from `README.md`, `docs/cli/README.md`, `docs/cli/user-full-guide.md`, `docs/development/getting-started.md` and `docs/development/local-environment.md`. What remains: quoting is lost after `--`, and a word that is also a make target runs it.

### Verification

- Make 3.81, scratch CLI context on a closed port, so reaching the network proves the arguments parsed:
  - the reported command → "list access profiles: cannot reach the API server" (before: the label error);
  - `get hosts -l tier=web` → reached the API;
  - `run --host ssh-key --yes -- uptime` → reached target preview;
  - `ARGS="config current-context"` → `t`;
  - `ARGS=` together with `--` words is refused.

## 2026-11-24 — Docs: `make run-cli -- …` and the `.env` behaviour of `make run-*` (owner request; branch audit/keys)

- `docs/cli/user-full-guide.md`:
  - step 1 note: every `machinarchy …` command also runs as `make run-cli -- …`, with the `=`/quoting limits;
  - step 2 note: use `make run-monolit ENV_FILE="$LAB/server.env"`, because plain `make run-monolit` loads the repository's `.env`, and step 3's login then fails with `Invalid credentials`.
- `docs/cli/troubleshooting.md`: new "Login fails with `Invalid credentials`": the wrong `.env`; the bootstrap password applying only to an empty database; 429 backoff.
- `docs/cli/README.md`, `README.md`, `docs/development/local-environment.md`, `docs/examples/example.md`: the `--` form, `ARGS` for arguments with `=` or quotes, and that the `run-*` targets override exported settings (variables `.env` does not set, such as `MACHINARCHY_CONFIG`, are inherited).

### Verification

- With `MACHINARCHY_CONFIG` exported, `make run-cli -- config set-cluster lab --server http://127.0.0.1:8080` wrote to that file, so the guide's lab-only CLI config works through make. Neither `.env` nor `.env.example` sets `MACHINARCHY_CONFIG`.

## 2026-11-24 — `make run-cli -- <arguments>` (owner request; branch audit/keys)

- `mk/build.mk`: when `run-cli` is the first goal, the words after it become `ARGS`, and make treats them as goals that do nothing (`.DEFAULT`, silent, so an argument that is an existing file prints nothing). Giving both `ARGS=` and words is refused.
- Make limits, documented in `mk/build.mk` and `docs/development/getting-started.md`: a word containing `=` becomes a make variable, quoting is lost, and a word that is also a make target runs it. `ARGS="..."` still works for those.
- `docs/development/getting-started.md` also notes that the `run-*` targets load `.env` and ignore exported shell settings (use `ENV_FILE=` or `bin/`). This is what caused a failed lab login: `make run-monolit` used the repo's `.env` database instead of `$LAB/server.env`.

### Verification

- Make 3.81 (macOS):
  - `make run-cli -- --config <scratch> config set-cluster lab --server http://127.0.0.1:8080` → `Cluster "lab" configured.`, and `config get-contexts` lists it;
  - the `ARGS="…"` form works;
  - both forms together is refused with a clear error;
  - a CLI error passes through (exit status 2);
  - `make -n build-cli` is unchanged, and `make help` shows the new usage.

## 2026-11-24 — Audit Phase 16.7: ADR-056 and the root-key rotation drill (branch audit/keys)

- `docs/adr/ADR-056-key-providers-built-in-default.md` and its README row: one root of trust behind the provider interface; `local` by default; KMS providers optional (AUDIT/10 K1–K4); signing key and Operation data in the same envelope.
- **Drill run once**, real binaries and the repository's SSH lab:
  - **v1:** secret, profile and host created (the host verified over SSH); a command ran; everything stored as `local:v1`.
  - **v2 with v1 in the keyring:** old output read; a new command ran; one rewrap round answered `done: true` with 1 secret and 2 Operation values moved.
  - **v2 only:** old output read and a new command ran (the SSH key decrypted).
  - 0 server ERROR lines. Details in AUDIT/16 §3.

## 2026-11-24 — Audit Phase 16.5: Operation data carries key IDs and AAD; one rewrap covers secrets and Operation data (S-07) (branch audit/keys)

- **Gap closed:** Operation specs, per-host output and detached live progress were `pkg/crypto.Encrypt` under one key derived from the encryption secret, with no key ID and no AAD. Rotating the secret made every old Operation unreadable, and a value could be copied between rows.
- **`internal/store/resources/sealed.go` (`DataCipher`):** each value gets a fresh data key, wrapped by the key provider; stored as `{"v":2,"k":"<key ID>","w":…,"c":…}`. The AAD binds column, workspace, Operation and host. Values written before keep opening through legacy keys derived from the current secret and every keyring secret.
- **The store and the Secret Store share one provider:** bootstrap builds it with `secrets.NewLocalProvider` (new helper) before `store.Open`; `store.Config` gains `Keys` and `PreviousSecrets`; tests that pass only `EncryptionSecret` get the same local provider.
- **`RewrapOperationData`:** batches per column; updates only if the value is unchanged since read; also reseals legacy values; counts what remains. `POST /api/v1/secrets/rewrap` (and the CLI) now returns `operationData {rewrapped, remaining}` and `done` (all kinds finished); a failure answers 503 and the old key must stay. OpenAPI regenerated.
- Docs: `docs/operations.md` "Key management" (what is sealed, the root-key rotation drill, backups, the future KMS switch), runbook.

### Verification

- Store contract "operation data keys" on **SQLite and PostgreSQL 16**:
  - spec, output and progress are stored with `local:bootstrap-v1` and no plaintext;
  - a spec copied to another Operation does not open;
  - a legacy spec and output (old format) read;
  - after a root-key rotation, rewrap in batches of 1 moves all 6 values (including the legacy ones) to `local:v2`;
  - with only the new secret, the Operation, the legacy output and the live progress all read.
- `TestRewrapCoversOperationData`: `done` stays false until Operation data is finished; a failure is 503.
- `TestKeyPrefixesMatchSealedText`: the rewrap's prefix match equals the stored text for key IDs JSON escapes (`<`, `>`, `&`, quotes, `%`, `_`). A lint fix had briefly switched to `strconv.Quote`, which escapes differently and would have reported "done" with values left on the old key; caught before commit.
- Existing store, worker, host-access, control-manager, service and bootstrap tests pass on both engines with the new format.

## 2026-11-19 — Audit Phase 16.3/16.4: controller signing key in the Secret Store; rotation as owner actions (branch audit/keys)

- **Migration `000007_agent_signing_keys`** (SQLite and PostgreSQL): public key, state (`next`/`active`/`retired`), origin (`generated`/`imported`), who and when; the private seed is referenced by Secret Store ID and version. Partial unique indexes allow one active and one next key, also across replicas.
- **Secret Store system secrets**: new purpose `agent-signing-key`, created and read only through `CreateSystem`/`ResolveSystem`. Owner rotate and delete of such a secret, owner create with that purpose, and workload resolution are all refused. Same envelope and key provider as every secret.
- **`internal/agentkeys.Manager`**:
  - `Ensure` imports `MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE` at the first start, so enrolled agents keep working, or generates a key. Later a different file is ignored with a warning.
  - `Stage`/`Activate`/`Discard` are the owner actions.
  - `Refresh` every 5 s, so every replica follows an activation.
  - `Signer` hands the gateway a fixed snapshot per message (`SealWith` reads `Public` then `Sign`).
  - A seed that does not match its recorded public key is refused.
- **Owner API** (owner session, audited `agent.signing_key_created/_activated/_discarded`): `GET /api/v1/agents/signing-keys`, `POST …/next`, `POST …/next/activate`, `DELETE …/next`. Responses carry public data only. `/controller-key` reads the manager live. Authorization matrix and OpenAPI updated.
- **Config**: the key file is optional (import only); `MACHINARCHY_AGENT_GATEWAY_NEXT_PUBLIC_KEY` (added earlier today, never released) is removed in favour of the owner actions.
- Docs: `docs/operations.md` "Agent gateway" and "Rotating the controller signing key" (4 steps), `docs/runbook.md`, `.env.example`.

### Verification

- `test/e2e` `TestControllerSigningKeyRotation`, real binaries in NATS operator mode:
  - the first start imports the key file (`/controller-key` equals the file's key);
  - stage → both announced → the agent pins both → 3 commands;
  - activate with no restart → 3 commands and a lease renewal;
  - a restart **without** the key file keeps the new key, and a command succeeds;
  - the key list shows active + retired/imported;
  - the agent stays up and its log has no discard, signature or ERROR line.
- `internal/agentkeys` (race detector): import once then ignore a different file; generate without a file; 4 concurrent replicas end with one key; stage/activate/discard with another replica switching only after its refresh; a snapshot keeps its key; a tampered seed is refused.
- Store contract "agent signing keys" on **SQLite and PostgreSQL 16**: one active and one next at most, activation retires, discard, `created_by` from the actor, 5 audit events.
- `TestSystemSecretsAreOnlyForTheController`; `TestSigningKeyEndpoints` (409s, 201/200, no secret reference in the list, 503 without a gateway); authorization matrix with the 4 routes as owner-only; migration count 7.
- `test/e2e`: the monolith and agent binaries are built once per run and shared; the two tests run in parallel (each has its own NATS, ports, database and work directory); child processes are started with a context that ends 2 s before the test deadline. Before this, a test killed by `-timeout` left its monolith and agent running: 11 orphans from earlier runs were found and stopped.
- Pre-commit hook: it runs `go test -timeout=30s` per staged package. The e2e package needs about 37 s at load average 70–100 (each test about 30 s), so the hook fails on any commit that stages `test/e2e`. The hook was not changed (owner rule). With normal timeouts every check passes: gofmt, `go vet ./...`, `go test ./internal/... -count=1`, and e2e in 37.3 s.
- Known gap: if replicas race at the very first start, or a key row fails after its secret was written, the losing seed stays as an unused system secret (encrypted, never resolved).

## 2026-11-19 — Audit Phase 16.1/16.2/16.6: key providers wrap and unwrap; built-in local provider; provider contract suite (branch audit/keys)

- **Interface** (`internal/secrets/keyprovider.go`): `KeyProvider` no longer returns root-key bytes, which no KMS can do. It has `Name`, `CurrentKeyID`, `Owns`, `Wrap(keyID, dataKey, aad)`, `Unwrap`, `Capabilities` (optional `Ed25519Sign`). The Secret Store builds the same `dek:` AAD as before and passes it in, so stored data is byte-compatible.
- **`LocalProvider`** (the former `StaticKeyProvider`, kept as a deprecated alias): today's AES-256-GCM wrapping under root keys derived from `MACHINARCHY_ENCRYPTION_SECRET[_FILE]` and the keyring. New key IDs are `local:<id>`; bare IDs written before keep working. `Owns` means "holds this key", so two instances can share a keyring.
- **`Keyring`**: the current provider plus earlier ones; Unwrap routes by owner. This is what a later provider switch (local → a KMS) uses.
- **Rewrap** accepts the bare key ID operators know and processes both stored spellings (`kek-a` and `local:kek-a`); `Remaining` counts both. An unconfigured old key still returns `ErrKeyUnavailable` (HTTP 503), as before.
- **Contract suite** `internal/secrets/providertest`: key IDs name the provider, wrap/unwrap, changed AAD/ciphertext/key ID fail, wrap only under the current key, rotation keeps old data until the old key is retired, concurrent use, keyring routing. `LocalProvider` passes it; every future provider must.
- **`MACHINARCHY_KMS_PROVIDER`** (`--kms-provider`): `local` (default); any other value fails startup with "not available in this build".
- `MACHINARCHY_ENCRYPTION_KEY_ID` is now at most 122 characters and may not contain `:`: it is stored as `local:<id>` in a `VARCHAR(128)` column on PostgreSQL, and `:` separates provider from key. A deployment with a longer ID or a `:` gets a clear startup error. Keyring (previous) IDs are unchanged.
- Docs: operations settings, runbook, `.env.example`.

### Verification

- `TestLocalProviderContract` (7 cases); `TestLocalProviderReadsBareKeyIDs`.
- `TestSecretsStoredBeforeProvidersStillWork`: a secret written in the old format (bare key ID in the stored row and the AAD) resolves with the local provider, rewraps by the bare ID to `local:kek-b`, and resolves after the old key is removed.
- Existing `TestSecretLifecycle` (rotation, rewrap, wrong key) and `TestSecretAPIIsWriteOnly` (rewrap from an unknown key is 503) pass unchanged.
- `TestKMSProvider` (default, explicit, unavailable provider, key-ID bounds); bootstrap tests.
- Store contract "secret store key providers" on **SQLite and PostgreSQL 16**: create under a 128-character `local:` key ID, resolve, rewrap to the next key, resolve with only the next key. No earlier test ran the Secret Store on PostgreSQL.
- `TestSecretKEKRewrapResumesInBoundedBatches` (store): the rewrapped row's key ID is now `local:kek-v2` (expected change); its custom raw-key provider was replaced by `LocalProvider`.
- Cached `go test ./...` passes; golangci-lint `--new-from-rev`: 0 issues.
- The contract first failed on keyring routing: `Owns` matched any `local:` ID, so two local instances claimed each other's keys. Fixed before commit.

## 2026-11-19 — Audit Phase 16: gateway signs through crypto.Signer and announces the next key (branch audit/keys)

- `internal/agentgateway`: `Config.Signer crypto.Signer` replaces the raw `SigningKey`; messages are sealed with `agentv1.SealWith`, which checks each signature before sending. A KMS-held key can plug in through the same interface (K-phases).
- `GET /api/v1/agents/controller-key` returns `publicKey`, `nextPublicKey` (during a rotation) and `publicKeys`, the exact value agents pin. Existing clients reading `publicKey` keep working. OpenAPI regenerated.
- New `MACHINARCHY_AGENT_GATEWAY_NEXT_PUBLIC_KEY`; startup refuses a next key equal to the current one and logs both.
- `docs/operations.md` "Rotating the controller signing key", `.env.example`.
- Phase 16 re-planned with the owner (AUDIT/10): built-in default provider first, KMS providers as optional K-phases. A Vault Transit signer written earlier the same day is parked on the local branch `wip/vault-signer` (`4e3ed7f`) for K1; nothing from it is on `audit/keys`.

### Verification

- `TestControllerSigningKeyRotation` (`test/e2e`, real binaries, NATS operator mode): the controller signs with A and announces B; the agent pins both; 3 commands succeed; the controller restarts signing with B; the same agent process renews its lease and runs 4 more commands; its log has no discard, signature or ERROR line.
- `TestControllerKeyListsTheNextKeyDuringARotation`, `TestAgentGatewayNextPublicKey`; gateway tests with the signer.
- Cached `go test` of touched packages; e2e package passes (one hook run failed in the e2e package under load and passed on the next two runs).

## 2026-11-19 — Audit Phase 14: SSH call timeouts follow their settings (branch audit/sessions)

- The Control Manager's SSH connector used a fixed 30 s per call, so raising runtime configuration `reconciliation.timeoutSeconds` above 30 had no effect on host checks. The connector now uses that setting (default 30 s, unchanged).
- The Operation worker's connector used a literal 15 min; it now uses `domain.MaxRunTimeout` (900 s, the same value), so the two cannot drift apart.

### Verification

- `go build ./...`, `go vet`, and the cached `go test ./...` pass; golangci-lint `--new-from-rev`: 0 issues. No dedicated test: the value is passed straight through to the existing connector constructor.

## 2026-11-19 — Audit Phase 14: client address behind proxies, token-bucket rate limits, HTTP settings from config (S-10) (branch audit/sessions)

- **Trusted proxies.** New `MACHINARCHY_TRUSTED_PROXIES` (IPs or CIDRs; `0.0.0.0/0`-style "trust everyone" is refused).
  - Empty (default): the TCP peer is the client, as before.
  - Set: `X-Forwarded-For` is read only from a listed proxy, from the right, stopping at the first address that is not a listed proxy. Echo's default trust of loopback, link-local and private ranges is turned off. A client therefore cannot choose its address by sending the header.
  - Before, every client behind a load balancer shared the balancer's address, so one client's burst or failed logins (S-09 network limit) blocked everyone.
- **Rate limiter is a plain token bucket per client network** (`domain.ClientKey`: IPv4 address, IPv6 /64).
  - Removed the escalating bans (1 min doubling to 2 h, extended by every request while banned). A refused request gets 429 with `Retry-After` = seconds until the next token and costs no token, so a client that slows down is served at once.
  - Limits are per replica; documented.
- **HTTP settings come from configuration** (env, flags, JSON file), in a new `config.HTTPConfig`:
  - `MACHINARCHY_CORS_ALLOWED_ORIGINS` (the server read `CORS_ALLOWED_ORIGINS` itself with `os.Getenv`, so it was missing from flags and the config file; the old name still works, and production still requires origins where the API is served);
  - `MACHINARCHY_RATE_LIMIT_RPS`, `_BURST` (were hardcoded 20 and 30);
  - `MACHINARCHY_HTTP_MAX_BODY_BYTES` (was hardcoded 1 MiB);
  - `MACHINARCHY_HTTP_REQUEST_TIMEOUT` (was the constant 25 s); the listener's write timeout is now derived from it (+5 s), so the deadline always ends first (Q-20).
- Docs: `docs/operations.md` ("Behind a reverse proxy", "Rate limits", settings, timeouts), README, `.env.example`, `docs/SECURITY.md` and the govulncheck allowlist comment (GO-2026-6872 still does not apply: Echo's limiter is unused and our extractor trusts only listed proxies).

### Verification

- `TestClientIPExtractor`: no proxies ignores the header; a forged header from an untrusted peer is ignored; a client cannot prepend its own address; chains of proxies; private and loopback ranges not trusted unless listed; IPv6.
- `TestRateLimiterIsATokenBucketPerClientNetwork`: burst, 429 with `Retry-After: 2` that does not grow while hammering, other clients unaffected, one IPv6 /64 shares a bucket and another /64 does not.
- `TestLimitsUseTheClientBehindATrustedProxy` (wired server): through one proxy, client A's network login limit and client B's rate limit do not affect other clients; changing `X-Forwarded-For` from an untrusted peer does not escape the limit.
- `TestLoadHTTPSettings` (defaults, the old CORS name, every setting, bounds) and `TestAllowedOrigins`.
- `go test ./...` (cached) passes; golangci-lint `--new-from-rev`: 0 issues. govulncheck traces for GO-2026-6872/6875 are unchanged in kind (package-wide symbols).

## 2026-11-19 — Audit Phase 14: failed-login throttling and constant-time login (S-09) (branch audit/sessions)

- **Throttling shared in the database.** Migration `000006_login_failures` (SQLite and PostgreSQL) counts failures per account and per client network with one atomic upsert each, so every replica enforces the same limits and concurrent failures are never lost.
  - Per account: after `MACHINARCHY_LOGIN_FREE_FAILURES` (5) failures in `MACHINARCHY_LOGIN_FAILURE_WINDOW` (15m), each attempt waits 1 s, doubling up to `MACHINARCHY_LOGIN_MAX_BACKOFF` (15m). No lockout, so an attacker cannot lock an owner out.
  - Per network: `MACHINARCHY_LOGIN_IP_MAX_FAILURES` (20) failures across accounts block the network until the window ends; IPv6 clients count per /64 (`domain.ClientKey`).
  - Refused attempts get 429 with `Retry-After`. A success resets the account. The start of backoff is audited once per window (`auth.login_throttled`, outcome `denied`).
  - A wrong current password on `POST /api/v1/me/password` counts as a failed login.
- **Login no longer reveals which accounts exist.** An unknown user is compared against a dummy bcrypt hash, so it costs the same time, and is throttled under its name like a real account. Before: an unknown username answered in about 0.5 µs, a real one in about 470 ms.
- Docs: `docs/operations.md` (Login sessions, settings), `docs/runbook.md` ("A user cannot log in (429)"), README, `.env.example`.

### Verification

- `internal/domain`: policy bounds, the backoff curve, `ClientKey` (IPv4, IPv4-mapped, IPv6 /64, junk).
- `TestLoginTimingDoesNotRevealAccounts` fails on the previous code and passes now.
- Store contract "login throttling" on **SQLite and PostgreSQL 16**: counting, the window reset, account and network blocks, the audit once per window, reset, and 20 concurrent failures all counted.
- End to end (`TestLoginThrottlingEndToEnd`): 429 with `Retry-After: 1` for the right password during backoff, success after it, the network limit across accounts including unknown ones, another network unaffected, one audit event.
- Config: `TestLoadSessionAndLoginSettings`.
- `go test ./...` (cached) passes; golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 14: revocable sessions, key rotation, password change (S-08) (branch audit/sessions)

- **Server-side sessions.** Migration `000005_user_sessions` (SQLite and PostgreSQL; times stored as Unix nanoseconds).
  - Every signup and login records a session; the JWT carries its ID (`sid`).
  - `JWTAuth` accepts a session token only while its session is active. The check is one query that also returns the user's current role, replacing the membership lookup each request already made.
  - A user keeps at most 50 active sessions (the oldest is revoked past that), and long-ended rows are pruned on the next login.
- **Logout really logs out.** `POST /api/auth/logout` revokes the session of the token sent (bearer or cookie), so a copied token stops working at once. Before this, logout only cleared the cookie.
- **New self-service endpoints** (login sessions only; API tokens get 403; listed in the authorization matrix as `humans`):
  - `GET /api/v1/sessions`;
  - `DELETE /api/v1/sessions/{id}`;
  - `DELETE /api/v1/sessions` (log out everywhere);
  - `POST /api/v1/me/password`, which checks the current password, enforces 12–72 bytes, requires the new password to differ, and revokes every session atomically with the change.
  - Audited: `auth.session_revoked`, `auth.sessions_revoked`, `user.password_changed`.
- **Signing keyring with `kid`** (new `internal/sessionkey`).
  - Tokens are signed with `MACHINARCHY_OPERATOR_TOKEN` and name it by a derived key ID; `MACHINARCHY_SESSION_PREVIOUS_KEYS` lists earlier values, still accepted during a rotation.
  - Token validation lives in one place (`Keyring.Parse`) and is shared by the middleware and logout.
- New `MACHINARCHY_SESSION_TTL` (default 24h, 5m–168h) replaces the hardcoded 24 h in both the service and the middleware. Bootstrap resolves the effective value once for both: a zero-value config used to give the middleware a lifetime of 0, which rejected every token.
- **Upgrade note:** tokens issued before this release have no session ID, so users log in again once.
- Docs: `docs/operations.md` "Login sessions" (actions, rotation procedure, upgrade note) and the settings; README; `.env.example`; OpenAPI regenerated.

### Verification

- Unit tests:
  - `internal/service`: logout, revoke, log out everywhere, the current flag, API tokens refused, and every password-change rule;
  - `internal/transport/http/middleware`: no `sid`, a revoked session, no `kid`, an unknown `kid`, the previous key accepted, and the previous key's `kid` with the current secret refused;
  - the auth handler: logout passes the bearer or cookie token, and never an API token.
- Store contract "login sessions" on **SQLite and PostgreSQL 16**. It covers:
  - the role from an active session;
  - another user's, unknown, expired and malformed IDs;
  - revoking once, audited;
  - the 50-session cap;
  - log out everywhere;
  - password change atomic with revocation;
  - a multi-byte user agent cut without breaking UTF-8.
- End to end through the wired server (`internal/bootstrap/sessions_test.go`):
  - a copied token is refused after logout;
  - revoke by ID, and log out everywhere;
  - password change (wrong current gives 403, a short new one 400, every session ends, the old password fails and the new one works);
  - **key rotation across restarts** (the previous key is accepted while listed and refused once dropped).
- The authorization matrix covers the 4 new routes.
- `go test ./...` (cached) passes; golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 13C: the guide uses the repository's SSH test servers (branch audit/docs-guide)

- `docs/cli/user-full-guide.md` rewritten on the existing fixtures, at the owner's request: `make ssh-servers-up` and `deployments/testing/ssh-servers.docker-compose.yml`, instead of ad-hoc `docker run` containers.
  - Hosts `ssh-key` (2222, key login, `tofu`), `ssh-password` (2221) and `ssh-hostcheck` (2223), both password login.
  - The password hosts show that Machinarchy never trusts keys on first contact for a password login: they wait for `trust host --all-pending`.
  - `Lost` is shown with `make ssh-servers-restart SSH_SERVICE=ssh-key`.
  - The changed-key case is a host pinned to another server's keys, so the fixtures' persisted host keys in `data/.ssh/` are never touched.
  - Cleanup is `make ssh-servers-down`, which keeps the lab's keys.
- Every command was run again for real against the fixtures, and the outputs were replaced. Absolute paths are shortened and cut lines are marked `…`. The lab's credentials are piped from `data/.ssh/` into write-only secrets, never printed.
- The run left only empty runner directories (`.local/state/machinarchy/ops`) in the fixtures' bind-mounted homes; those were removed with `rmdir`.

### Verification

- The full lab script ran end to end on the fixtures with no timeouts; the server log had no warnings or errors.

## 2026-11-19 — Audit Phase 13C: full CLI user guide (branch audit/docs-guide)

- DOC-GUIDE: new `docs/cli/user-full-guide.md`, a step-by-step lab with three SSH servers (OpenSSH containers `web-1`, `web-2`, `db-1` on ports 2221–2223). It covers:
  1. prerequisites and a lab-only CLI config;
  2. the SSH lab;
  3. server settings, each explained;
  4. login;
  5. CLI contexts;
  6. a write-only secret;
  7. Access Profiles with `tofu` and `approve`;
  8. hosts with labels;
  9. host-key trust (automatic, and `trust host`);
  10. attached runs;
  11. detached runs with `logs --follow` and `--stream stderr`;
  12. labels and selectors;
  13. cancel;
  14. long runs and `Lost`;
  15. a reinstalled host (`HostKeyChanged`, `trust host --replace`);
  16. history;
  17. an operator API token and a second context;
  18. troubleshooting, cleanup, and a cheat sheet.
- **Every command was run for real** on 2026-11-19 against that lab, with the make-built monolith and CLI (`ff666e1`), and the outputs are pasted from the run. The run surfaced three product problems; the guide documents them as known problems and AUDIT/13C records them.
- Linked from `docs/cli/README.md`, the main README (which also points at `docs/api`) and `docs/api/README.md`.

### Verification

- The lab script ran every step twice end to end (the second run is the guide's source); the server log had no warnings or errors.
- The API-token step ran against a separate fresh server.
- Link targets in the guide checked: `operations.md` and `runbook.md` anchors, `commands.md`, `docs/api/README.md`.

## 2026-11-19 — Audit Phase 13C: API reference moved to docs/api (branch audit/docs-guide)

- DOC-API: the generated OpenAPI files moved from `docs/swagger.{json,yaml}` to `docs/api/swagger.{json,yaml}` (with `git mv`). Updated everything that refers to them:
  - `make api-docs` now writes to `docs/api`;
  - `docs/embed.go` embeds `api/swagger.json`; the server still serves it at `/openapi.json`, and the reference UI at `/scalar`, when `MACHINARCHY_API_DOCS_ENABLED` is on;
  - the Dockerfile copies the new path, and `.dockerignore` allows it;
  - the spec test messages, and `docs/architecture.md`.
- New `docs/api/README.md`: how the files are generated and served.
- Regenerating also picked up one comment changed in Phase 13B and not yet in the spec (`TargetOutput.live`).

### Verification

- `make api-docs` writes only to `docs/api/`; no file is left at the old path.
- `go build ./...`: pass.
- `go test ./internal/transport/http/v1/` (`TestOpenAPISpecCoversEveryRoute` against the embedded spec) and `./internal/bootstrap/` (the authorization matrix, which reads every route from `/openapi.json`): pass.
- The container image build was not run (no Docker build in this phase); the changed `COPY` lines were checked by reading them.

## 2026-11-19 — Audit Phase 13B: detached tests poll at a sane pace (branch audit/detached-ssh)

- Each detached status poll runs the runner script on the "host", which in these tests is the machine itself: about 20 short processes per target. At 150 ms over 50 separate hosts, the restart test launched thousands of processes per second, and under `-race -count=3` it ran 157–199 s instead of about 15 s.
- The tests now poll at 300 ms (`fastPolls`), and the 50-target restart test at 1–2 s, like the PostgreSQL test. Production polls every 5–30 s, and each host runs only its own targets' scripts.

### Verification

- `go test -timeout 30s ./internal/operationworker/`: pass in 21.8 s (it was about 35 s).
- The full race suite could not be judged here: with no test running, this machine showed 471 runnable processes and a load average above 800 (Spotlight indexing, Chrome, macOS services). Timeouts across unrelated packages in the last full runs match that.

## 2026-11-19 — Audit Phase 13B: consistent Operation reads; full-suite stability (branch audit/detached-ssh)

- **Pre-existing bug, fixed:** `Store.GetOperation` read the Operation row and its target rows with two separate queries. A reader could combine an Operation still `Queued` with a target a worker had already started, and fail validation ("queued Operation targets must be pending"). That is a spurious error for any API reader. Detached runs move targets right after the start, which made it visible in the full suite. It now reads both in one read-only transaction (`REPEATABLE READ` on PostgreSQL; a deferred transaction, a WAL snapshot, on SQLite).
- **Older test race, fixed:** `TestManagedHostAndOperationEndToEnd` cancelled the `hold` command as soon as its target was `Running`. The attached worker marks it Running before the SSH session opens, so under load the cancel could win and the exec never happened ("remote exec count=2, want 3"). The test now also waits for the exec to reach the server.
- The contract fixture now keeps idle PostgreSQL connections (`MaxIdleConns: 8`, T-13B-01 for the fixture). The PostgreSQL contract run of the new read test went from 86–299 s to about 30 s.
- Detached integration tests: at most 4 environments run at once, and the wait limits rise to 90 s. Under the full shuffled race suite, ten parallel tests spawning real shells starved other packages; the authorization matrix's bootstrap hit its deadline.

### Verification

- New contract subtest "operation reads are consistent" (SQLite and PostgreSQL): 4 readers call `GetOperation` while a writer starts 40 Operations and moves their targets.
  - It **fails on the old code** on SQLite in 2 of 2 runs and on PostgreSQL in 1 of 2 runs;
  - it passes with the fix on both engines in 2 of 2 runs.
- `TestManagedHostAndOperationEndToEnd`: `-race -count=3` pass.
- `go test -timeout 30s ./internal/operationworker/` (the hook's limit): pass twice.
- golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 13B: migrations get their own deadline (branch audit/detached-ssh)

- `store.Open` ran the ping, the SQLite pragmas **and every migration** under the connect timeout (5 s by default). Migration `000004` rewrites `operation_targets` on SQLite, which takes time proportional to the stored output: an 834 MB database with 100,000 targets took **3 minutes** on a laptop. **The first start after an upgrade would have failed.**
  - It showed up as SQLite stores timing out during migrations in the full shuffled race run.
  - Fix: migrations now run under `store.Config.MigrationTimeout` (default 10 min), set by the new `MACHINARCHY_DATABASE_MIGRATION_TIMEOUT` (`--database-migration-timeout`). The connect timeout still covers connecting and session setup.
- `docs/operations.md` (Upgrades): the new setting, and the rewrite and its cost on SQLite. `.env.example`: the setting.
- Removed the unused `resource.SanitizeOutput` (deadcode).

### Verification

- `TestLoadDatabaseMigrationTimeout`: default, override, and invalid values.
- Migration 000004 timed by hand with `sqlite3` on an 834 MB version-3 database: 179.5 s, and all 100,000 rows kept.
- `go test ./internal/config/ ./internal/store/ ./internal/bootstrap/`: pass. golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 13B: benchmark, live run, docs (branch audit/detached-ssh)

- **Benchmark** (`TestBenchmark200TargetsFiveMinutes`, opt-in with `MACHINARCHY_BENCH_DETACHED=1`): 200 targets × a 5-minute command, 4 workers, production poll intervals.
  - All 200 launched in 27 s; the Operation succeeded after **5 min 49 s**. Run attached and one at a time, the same work would take about 16.7 h.
  - 4,657 polls, 0 unreachable, 0 lost.
- **Live run** against real OpenSSH (`linuxserver/openssh-server`: setsid available, no systemd), with the make-built monolith and CLI:
  - `run` detaches and `logs --follow` streams the output as it arrives;
  - a monolith restart mid-run: the command survived, finished `Succeeded` and ran exactly once;
  - cancel gives `Cancelled` with exit 143 and no process left;
  - a host restart gives `Lost` / `supervisor_lost`;
  - no state directories are left on the host;
  - the server log has no warnings or errors.
- Fixes found by the live run:
  - `logs --follow` returned at once while the target was still Pending: the output endpoint now reports `live` until the target is final;
  - `sshclient` no longer logs `WARN failed to close SSH session: EOF`. After `Run`, the server has normally closed the channel already, and that warning would have appeared on every detached poll.
- Docs:
  - `docs/operations.md`: new "Detached execution" section (how it runs, supervisors, timeouts and cancel, Lost, restarts, output, limitations), the metrics and alerts, and the timeouts table;
  - `docs/runbook.md`: "A detached target is Lost" and the launch failure classes.

### Verification

- `go test ./pkg/sshclient/ ./internal/domain/resource/`: pass, including a new check that a Pending target reads as live.
- The live run above.

## 2026-11-19 — Audit Phase 13B: runner on a real systemd host (branch audit/detached-ssh)

- New `test/systemd/`:
  - a Debian image with systemd as PID 1 and OpenSSH (`Dockerfile`; the user `deploy` has lingering, `nolinger` does not);
  - `systemd_test.go` (build tag `systemd`), which drives the runner over real SSH in a privileged container;
  - `run.sh`, which builds the image and runs it.
  - It is not part of `go test ./...`.
- What it proves:
  - root runs under the system manager: the command's cgroup is `machinarchy-op-1-t-1.service`;
  - a lingering user runs under `user@1000.service` (`scope=user`);
  - a user without lingering falls back to setsid;
  - **cancel under systemd also kills a process that escaped with `setsid`** (KillMode=control-group); in setsid mode that process survives, the documented limitation;
  - the host-side timeout works under systemd;
  - a stopped unit (what a reboot does) is reported `lost`;
  - no unit is left active.

### Verification

- `test/systemd/run.sh`: all 8 subtests pass (Debian bookworm with systemd 252, Docker Desktop, cgroup v2). golangci-lint `--build-tags systemd`: 0 issues. `shellcheck`: clean.

## 2026-11-19 — Audit Phase 13B: two workers on PostgreSQL; single-row credential authorization (branch audit/detached-ssh)

- New `TestTwoWorkersOnPostgresRunEachCommandOnce`: two workers with production-style leases share 50 detached targets, one is stopped mid-way, and every command still runs exactly once. It exercises the Operation lease for launches and the per-host lease for polls.
- New `internal/testutil/pgtest`: a fresh schema per test on `MACHINARCHY_TEST_POSTGRES_URL`; the test is skipped without it, or fails when `MACHINARCHY_REQUIRE_POSTGRES_TESTS` is set.
- `secrets.ProfileAuthorizer`: when the reader implements `resource.OperationTargetReader` (the store and `bootstrap.runtimeProfileBindings` do), operation-worker credential checks read one target row (`GetOperationTarget`) instead of loading and decrypting the whole Operation. Every detached poll resolves a credential, so this matters at scale. The rules are unchanged: active Operation, same Host generation, same captured profile revision.
- Detached integration tests can show worker logs with `MACHINARCHY_TEST_WORKER_LOGS=1`.

### Found while doing it

- `store.Config` with `MaxIdleConns` 0 keeps no idle PostgreSQL connections, so every query opens and authenticates a new connection: about 56 ms each here, against 8 ms pooled. Production sets 5 idle by default (`MACHINARCHY_DATABASE_MAX_IDLE_CONNS`), but tests that build `store.Config` directly (the contract fixture among them) pay it. This is why the PostgreSQL contract suite takes about 87 s. Recorded in AUDIT/13B; not changed here.
- Polling cost on PostgreSQL is roughly 10 queries plus one SSH session per host per poll (host lease, credential resolution, progress). Fine at the 5–30 s production intervals; the 150 ms test interval saturated a laptop, so the PostgreSQL test polls at 1–2 s.

### Verification

- `TestTwoWorkersOnPostgresRunEachCommandOnce`: pass in 33 s on PostgreSQL 16, running in a tmpfs container with `fsync=off`. Docker Desktop's disk made checkpoints take 50–74 s.
- `TestProfileAuthorizerSingleRowTargetRead`: a changed Host, an uncaptured revision and a finished Operation are all refused, and the full Operation is never read.
- `go test ./internal/secrets/ ./internal/operationworker/`: pass. golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 13B: follow output by offset; CLI run --detach and logs (branch audit/detached-ssh)

- The output endpoint takes `from` (a stream byte offset) and returns `from` and `next`, computed from the capture's real byte positions (`StreamCapture.Slice`). A part of the stream that was not kept is reported as one `[… N bytes omitted …]` line, so a follower never repeats or misses bytes.
- A detached target now keeps its final capture after it ends (encrypted, at most 15 KiB head plus 15 KiB tail per stream), so output stays readable by offset afterwards; the poller stores the last chunk before recording the result. Domain validation allows a capture on any launched target.
- CLI:
  - `run` without `--wait` is detached, with launch concurrency up to 20; `--wait` stays attached unless `--timeout` is over 900 s or `--detach` is given;
  - new `logs operation ID [--host] [--stream stdout|stderr] [--follow]`, which prints every target with a header when no host is given;
  - `api.TargetResult` gains `stdout`, `stderr`, byte counts and `truncated`, and `get operation` shows the first line of stdout, stderr or output. Before this, every result stored with separate streams showed an empty OUTPUT column.
- Docs: `docs/cli/README.md`. OpenAPI regenerated.

### Verification

- `TestOutputOfByOffset`: follow reads, a read across the omitted part, a read at the end, attached and legacy results.
- `TestDetachedRunReportsOutputAndCleansUp` now also reads the final output from an offset.
- CLI tests:
  - `run` detaches without `--wait`, stays attached with `--wait`, and detaches with `--timeout 3600` or `--detach`;
  - `logs --follow` prints the whole stream exactly once;
  - stderr by host ID, all-target headers, and usage and not-found errors;
  - `TestTargetOutputRequest` (path escaping and query);
  - the command-tree test lists `logs operation`.
- `go test ./internal/cli/... ./internal/domain/... ./internal/service/ ./internal/operationworker/ ./internal/store/`: pass. golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 13B: target output endpoint (branch audit/detached-ssh)

- `GET /api/v1/managed/operations/{id}/targets/{hostId}/output?stream=stdout|stderr` returns `resource.TargetOutput`:
  - live while a detached command runs, final afterwards;
  - `text`, `bytes` (the full size), `truncated` (a 15 KiB head and tail are kept) and `live`;
  - escape sequences are stripped.
  - Access: only callers allowed to execute runs (AUDIT S-04); readers get 403. Listed in the authorization matrix as `writers`.
- The live capture is never part of the Operation JSON (`OperationTarget.Live` is `json:"-"`; the store encodes it separately). Readers instead see `progress` (stream sizes, last contact, poll count, cancel reason, no output). `redactOperation` also drops the capture.
- `RunSpec.detach` is accepted by the submit endpoint, with timeouts up to 24 h when set.
- OpenAPI regenerated (`make api-docs`).

### Verification

- New tests:
  - `TestDetachedSubmissionAndOutputAccess`: an attached 2 h run is refused and a detached one accepted; an operator reads output, a reader gets 403; a bad stream gives 400 and an unknown target 404;
  - `TestOperationJSONOmitsLiveOutput`;
  - `TestOutputOfRunningAndFinishedTargets`.
- `go test ./internal/bootstrap/` (authorization matrix, including the new route), `./internal/service/` and `./internal/transport/...`: pass. golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 13B: detached launcher and poller (branch audit/detached-ssh)

- Launcher (`internal/operationworker/detached.go`):
  - a detached Operation launches its targets `RunSpec.Concurrency` at a time; a worker slot is held only for the launch;
  - each target gets a launch handle, with its deadline set to the earlier of launch time plus the timeout and the Operation deadline;
  - a session that failed before anything could start fails the target with a `launch_*` class;
  - a connection lost during the launch records an unconfirmed handle for the poller to resolve;
  - a launch already sent is not cut off by worker shutdown or cancel; it finishes and the poller cancels the command if needed;
  - restart: a detached Operation is never marked Interrupted; Pending targets are resumed.
- Poller (`internal/operationworker/poller.go`), started with the worker when the store and connector support detached runs:
  - one status session per host (per profile revision and state root, up to 4 targets each); on PostgreSQL a per-host lease keeps two workers from polling the same host;
  - the interval grows from 5 s to 30 s with the target's age;
  - output is captured as head and tail; an exited target is finished only after all its output has been read;
  - cancel and timeout are sent by the poller; a timeout is enforced past the deadline plus a grace if the host watchdog did not act;
  - `Lost` when the supervisor is gone, the state directory vanished, or the host stays unreachable past the deadline (or 5 min after a cancel);
  - an unconfirmed launch the host knows about is adopted (`mode: adopted`); one proven never to have started is relaunched, up to 3 attempts;
  - a finished target's directory is cleaned up before its result is recorded, because the credential authorizer only serves active Operations; the Operation finishes once every target is terminal.
- Runner: a launch now records the launching shell's pid. A directory without `meta` whose launcher died is reclaimed (`busy` if the launcher is still alive), and status reports it `missing` instead of `lost`.
- Metrics: `operationworker_detached_launches_total{outcome}`, `_running_targets`, `_polls_total{outcome}`, `_lost_targets_total`, `_poll_duration_seconds`.

### Verification

- New `internal/operationworker/detached_test.go`: real SQLite store, secret resolution and SSH connector, against an SSH server running commands in a real shell. Tests:
  - live output while running, the final result with newlines and byte counts, and no state left on the host;
  - **a restart with 50 targets loses none, and each command runs exactly once**, even when the worker stops mid-launch (39 Pending and 11 Running at the stop);
  - cancel stops whole process trees;
  - timeout enforced on the host, and by the poller;
  - a killed supervisor gives `Lost`;
  - an unreachable host gives `Lost`;
  - an unconfirmed launch is adopted, or retried and then failed;
  - a profile with `supervisor: attached` refuses detached runs.
- `go test -race -count=2 -shuffle=on` on `operationworker`, `hostaccess/...` and `domain/...`: pass. golangci-lint `--new-from-rev`: 0 issues. `shellcheck`: clean.
- Test duration: the integration tests run in parallel; `operationworker` takes about 22 s and `hostaccess/runner` about 7.5 s, within the pre-commit hook's 30 s per package. The runner tests' fake `systemd-run`, `systemctl` and `loginctl` are now one shared script reached through symlinks, because macOS scans every new executable on its first run (about 3 s each).
- Problems found and fixed while writing these tests:
  - a stopping worker failed targets as `host_snapshot_stale`;
  - a cleanup after the last result was refused by the authorizer;
  - a half-made launch directory was adopted as a running command.

## 2026-11-19 — Audit Phase 13B: detached-execution model and persistence (branch audit/detached-ssh)

- Domain (`internal/domain/resource/detached.go`, `operation.go`, `access_profile.go`):
  - `RunSpec.Detach`: timeouts up to 24 h when detached, 900 s otherwise;
  - the terminal target state `Lost`;
  - `LaunchHandle` (mode, unit, pid, state root, endpoint, launch time, deadline; an empty mode means an unconfirmed launch);
  - `LiveOutput` with a `StreamCapture` per stream, which keeps a 15 KiB head and a 15 KiB tail, handles repeated chunks and gaps, and renders with an omission marker;
  - `TargetResult` gains `stdoutBytes`, `stderrBytes` and `truncated`;
  - Access Profiles gain `execution` (`supervisor` auto/systemd/setsid/attached, `stateRoot`, `maxOutputFileBytes`).
- Output keeps newlines and tabs: `sanitizeOutput` still removes other control characters (so no terminal escapes), replaces invalid UTF-8 and never splits a rune. Before this, stored stdout and stderr had every newline replaced by a space.
- Migration `000004_detached_targets`:
  - SQLite rebuilds `operation_targets` to allow `Lost`; PostgreSQL swaps the CHECK constraint;
  - both add `launch` (plain JSON) and `live` (encrypted) plus a partial index.
  - Checked by hand that the SQLite rebuild keeps existing rows (`integrity_check` ok).
- Store (`operation_detached.go`), all single-row writes:
  - `RecordTargetLaunch` (audited, fenced like target updates);
  - `UpdateTargetLive` (encrypted, not audited, because it is progress);
  - `ListDetachedTargets`.
  - `GetOperation` returns the launch and live data; a terminal write clears the live data.

### Verification

- New domain tests: capture fits, gap, unread bytes, output budget, sanitizer, timeout bounds, live output only while running, execution settings.
- New contract subtest "detached targets" passes on SQLite and PostgreSQL 16. It covers launch only on an active Operation, re-recording, encrypted progress, listing, the `Lost` round-trip with byte counts, and terminal targets refusing launch and progress.
- The migration-count contract now expects 4.
- `go test ./internal/...`: pass. golangci-lint `--new-from-rev`: 0 issues.

## 2026-11-19 — Audit Phase 13B: detached-execution runner (branch audit/detached-ssh)

- New `internal/hostaccess/runner`: the POSIX `sh` runner of AUDIT/10b §1.2 (`runner.sh`, embedded), plus Go command builders and strict reply parsers.
- Actions:
  - `launch`: an idempotent `mkdir` lock; a retry adopts the running process;
  - `status`: running, exited, lost, missing; output deltas with head and skip-ahead chunks;
  - `cancel`: TERM to the process group or tree, KILL after 10 s;
  - `cleanup`;
  - a `sweep` of directories older than the retention period, run on launch.
- Supervisor: `systemd-run` (system, or `--user` with lingering) when usable, otherwise `setsid`/`nohup`. A host-side watchdog enforces the timeout in both modes, and systemd adds `RuntimeMaxSec` and `KillMode=control-group`.
- Safety:
  - the command reaches the host only through `domain.QuoteArgv`;
  - identifiers and the state root are checked in Go and again by the script;
  - state is owner-only (`umask 077`);
  - protocol lines are prefixed, so output from shell start-up files is ignored.
- Not wired into execution yet.

### Verification

- `go test -race -count=3 ./internal/hostaccess/runner/`: pass with `/bin/sh` (bash 3.2) and `dash`. The tests cover:
  - idempotent launch;
  - verbatim arguments;
  - incremental output and skip-ahead;
  - cancel kills the whole tree;
  - host-side timeout;
  - a dead supervisor gives `lost`;
  - cleanup leaves running targets;
  - a fake `systemd-run` (arguments, fallback, and a forced `systemd` mode that is refused);
  - crafted IDs and roots refused by Go and by the script;
  - parser rejection cases.
- `shellcheck -s sh -S warning`: clean for the runner and the wrapper. golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 13A: host-key change audit and metric (branch audit/host-keys)

- AUDIT/10b §2.2 asks for an audit event and a metric on a key change. Both were missing.
- Audit:
  - `internal/store/resources/store.go`: `ObserveHost` audits the transition into `HostKeyChanged` as `resource_host.host_key_changed` (`domain.AuditResourceHostKeyChanged`), with `presented` and `trusted` fingerprints, once per transition; other observations stay `resource_host.updated`.
  - `resource.ReadyReason` helper.
- Metric:
  - `internal/controlmanager/host_controller.go`: `HostController.RegisterMetrics` exports `machinarchy_controlmanager_host_key_events_total{event}` (`pending_approval`, `changed`, `tofu_pinned`), counted per transition;
  - registered in `bootstrap.Runtime`.
- Docs: `docs/operations.md` (metric and suggested alert), `docs/runbook.md` (`HostKeyChanged`).

### Verification

- `TestChangedHostKeyIsNeverAccepted` waits for two further controller retries, then expects exactly one `host_key_changed` audit row naming both keys and a counter of 1. It fails when the transition guard is removed (mutation run; file restored).
- `TestTOFUPinsEveryHostKeyThenVerifies` checks `tofu_pinned` = 1.
- `go test -race -count=2` on the host-key tests: pass.

## 2026-11-18 — Audit Phase 13A: host-key store contract on both engines (branch audit/host-keys)

- `internal/store/resource_contract_test.go`: new contract subtest "host-key observations and trust". It runs on SQLite and PostgreSQL and covers:
  - migration 000003: `observed_host_keys` round-trips including `lastSeenAt`, and an observation without keys keeps the stored ones;
  - `TrustHostKeys`: a stale revision and a change without replace are refused; trust bumps the generation; every trust writes one `resource_host.host_key_trusted` audit row and one `host.spec-changed` outbox event with change `host-keys-trusted`.

### Verification

- `go test -race -run TestManagedResourceContract ./internal/store/` on SQLite, and with `MACHINARCHY_TEST_POSTGRES_URL` set (postgres:16-alpine container, `MACHINARCHY_REQUIRE_POSTGRES_TESTS=1`): pass on both engines.
- `./internal/store/...`, `./internal/service/...` and `./internal/hostaccess/...` on PostgreSQL: pass.

## 2026-11-18 — Audit Phase 13A: complete host-key scans, rate-limited rescans (branch audit/host-keys)

- `pkg/sshclient/hostkeys.go`: `ScanHostKeys` used to skip a key type whose connection failed and return the rest. Seen live: an `approve` scan offered 2 of 3 keys. It now retries a failed type once, after 500 ms, and if it still fails the whole scan fails. A refused or policy-denied target is not retried.
- `internal/hostaccess/reconciler.go`: the reconciler reuses a Host's last scan for `DefaultHostKeyRescanInterval` (10 min, `WithHostKeyRescanInterval`) while the Host is pending approval or `HostKeyChanged`. A new generation, or a cached scan that still shows a trusted key (it predates the change), forces a rescan.
  - Why: seen live, OpenSSH 9.8+ `PerSourcePenalties` ("noauth") blocked the controller's address after it rescanned a pending Host on every retry. The block then broke the verify after approval.
- `ObservedHostKey.LastSeenAt` (domain and CLI): only a fresh scan sets it, so reuse cannot extend its own window.
- `docs/operations.md`: the scan is all or nothing; why scans are rate limited and what to do on `srclimit_penalise`.

### Verification

- New tests:
  - `TestScanHostKeysRetriesADroppedConnection` and `TestScanHostKeysNeverReturnsAPartialSet` (a dialer drops scan connections);
  - `TestPendingHostReusesARecentScan` (5 reconciles give 1 scan; after the interval there is a 2nd, after a spec change a 3rd);
  - `TestChangedKeyRescansOnceThenReuses`.
- `go test -race` on `internal/hostaccess`, `internal/domain/...`, `pkg/sshclient`, `internal/controlmanager` and `internal/cli/...`: pass. `golangci-lint --new-from-rev=HEAD`: 0 issues.

## 2026-11-18 — Audit Phase 13A: an event no longer waits behind a delayed retry (branch audit/host-keys)

- `internal/controlmanager/queue.go`: `Add` for a key that already had a delayed requeue (`AddAfter`, e.g. the Host controller's connector retry) was coalesced into the delayed entry. The outbox event was acknowledged, but the reconcile waited out the whole delay. An immediate `Add` now replaces the pending delay. Found live: an owner's host-key approval sat at `HostKeyPendingApproval` until the retry interval; this affected any spec change to a Host that was not Ready.

### Verification

- `TestResourceQueueAddOverridesDelayedRetry`: fails without the fix and passes with it. `go test -race -count=3 ./internal/controlmanager/`: pass.

## 2026-11-18 — Audit Phase 13A: endpoint changes clear trust; host-key docs (branch audit/host-keys)

- `internal/service/managed_resources.go`: changing a bound Host's endpoint (owner only, AUDIT S-02) clears its trusted keys unless new trust is sent with the change, so the new endpoint is scanned again under the profile's policy.
- `docs/operations.md`: new "SSH host keys" section (policies, the deployment default, the safety rules) and the setting. `docs/runbook.md`: `HostKeyPendingApproval`, `HostKeyChanged`, `HostKeyNotTrusted`. `README.md` and `.env.example`: the setting.

### Verification

- `TestEndpointChangeClearsHostKeyTrust` (an operator move is refused; an owner move clears trust; explicit new trust is kept), `TestOperatorCannotRedirectOwnerCredential` and `TestManagedResourceFlow`: pass. golangci-lint on `internal/service`: 0 issues.

## 2026-11-18 — Audit Phase 13A: host-key approval API and CLI (branch audit/host-keys)

- `POST /api/v1/managed/hosts/{id}/trust` `{generation, fingerprints, replace}` (owner only, through the service). It is in the OpenAPI spec and in the authorization matrix, which flagged the route as missing before its entry was added.
- CLI:
  - `machinarchy trust host NAME-OR-ID [--replace] [--fingerprint …]` and `--all-pending [--selector …]`;
  - it always prints the hosts and fingerprints to be trusted before asking for confirmation (also with `--yes`), and sends exactly those fingerprints with the generation it displayed;
  - it refuses to touch a host that already trusts keys without `--replace`, and refuses a host with no observed keys.
  - The CLI's `HostStatus` gains `observedHostKeys`.
- `docs/cli/README.md`: the commands.

### Verification

- `go test ./internal/cli/...`: pass. New subtests:
  - no change without confirmation, with the keys shown anyway;
  - trust sends the observed keys at the displayed generation;
  - `--replace` is required to change keys, and `--fingerprint` overrides them;
  - a host with no observed keys is refused;
  - `--all-pending` with a selector only approves pending matching hosts;
  - 3 usage errors;
  - the command tree test lists `trust host`.
- `TestRouteAuthorizationMatrix` and the route-coverage test pass. golangci-lint: only the 2 pre-existing issues.

## 2026-11-18 — Audit Phase 13A: automatic SSH host-key trust (branch audit/host-keys)

**Behaviour change:** a Host bound to an Access Profile no longer needs a hand-entered fingerprint. Its keys are trusted according to the profile's `hostKeyPolicy`: `tofu` pins them on first contact; `approve` (the production default) waits for an owner; `ca` trusts the profile's host certificate authorities; `pinned` is the old behaviour.

- **Domain** (`internal/domain/resource/hostkeys.go`, new):
  - `HostKeyPolicy`, and `AccessProfileSpec.HostKeyPolicy` plus `HostCertificateAuthorities` (validated: `tofu` requires private-key authentication; `ca` needs 1–8 keys). `EffectiveHostKeyPolicy` turns `tofu` into `approve` for password profiles, so an impostor on first contact never receives a password.
  - `HostStatus.ObservedHostKeys`.
  - `Host.TrustHostKeys` (1–8 distinct `SHA256:` fingerprints; it refuses to replace existing trust unless asked).
  - `HostObservation`.
- **Store:**
  - migration `000003` adds `managed_hosts.observed_host_keys`;
  - `ObserveHost` records observed keys;
  - new `TrustHostKeys`, which bumps the generation, emits a spec-changed event and audits `resource_host.host_key_trusted` with the fingerprints, the source (`tofu` or `owner`) and any replaced keys.
- **Reconciler** (`internal/hostaccess`):
  - no trust: scan before authenticating, then pin (`tofu`) or report `HostKeyPendingApproval` with the fingerprints (`approve`); `pinned` never scans;
  - a trusted key no longer presented gives `HostKeyChanged`, naming the presented and trusted keys, with no authentication attempted and nothing replaced.
  - The connector verifies against the whole fingerprint list and the profile's CAs, and refuses to authenticate with no trust at all. `WithDefaultHostKeyPolicy` sets the default.
- **Controller:** under TOFU it pins first; the spec-changed event then reconciles again with the pinned keys.
- **Service:** owner-only `TrustHostKeys`. It requires the exact fingerprints the owner reviewed (approving "whatever is observed now" could trust a key that changed in between) and the spec generation the owner saw (status writes do not conflict with it). CA keys are parsed when a profile is created or updated.
- **Config:** `MACHINARCHY_SSH_HOST_KEY_POLICY` (`--ssh-host-key-policy`): `tofu` in development and `approve` in production by default; `pinned` is allowed; `ca` is per profile only.

### Verification

- `internal/hostaccess/host_keys_test.go` (new), the real controller loop over SQLite, the Secret Store and SSH test servers:
  - TOFU pins every presented key (Ed25519 and ECDSA), then verifies, and audits `source=tofu`;
  - approve: a password profile under a `tofu` default waits with **0 authentication attempts**; operators are refused; approval needs the named fingerprints and the current spec generation, and succeeds after a status write lands in between;
  - a changed key gives `HostKeyChanged` with **0 authentication attempts**; trust is unchanged, approval without replace is refused, and an explicit replace works;
  - `pinned` makes **0 connections**;
  - `ca` verifies a certified host with no fingerprint;
  - profile validation.
- `TestLoadSSHHostKeyPolicy` (5 cases).
- `go test -race -count=3 -shuffle=on` on `hostaccess`, `controlmanager`, `service`, `store` and `sshclient`: pass. golangci-lint: only the 2 pre-existing issues.

## 2026-11-18 — Audit Phase 13A: SSH host-key scanning and multi-key verification (branch audit/host-keys)

- `pkg/sshclient/hostkeys.go` (new):
  - `ScanHostKeys` returns a host's keys, one per algorithm family (Ed25519, ECDSA, RSA). Each handshake stops right after the server proves its host key, **before authentication**, and the egress policy applies.
  - The host-key check accepts any fingerprint in `DialParams.TrustedFingerprints` (plus the old `ExpectedFingerprint`). When `HostCertAuthorities` is set, it also accepts host certificates signed by those CAs for the dialed host name. Any rejection is reported as `ErrHostKeyUnknown` with the presented fingerprint.
  - `ParseHostCertificateAuthorities` reads CA keys in authorized_keys format and refuses certificates.
- `pkg/sshclient/client.go`: uses the new check. The connection is now closed when setting the handshake deadline fails (it leaked before).
- `internal/testutil/sshtest`: options for an extra ECDSA host key and for a host certificate signed by a test CA; `Server.Fingerprints`.

### Verification

- `go test -race -count=3 ./pkg/sshclient/`: pass. New tests:
  - the scan returns every key and makes 0 authentication attempts;
  - the scan of a denied target is refused and never reaches the server;
  - a fingerprint list is accepted, and an unrelated one is refused with no authentication attempt;
  - a certificate from the trusted CA is accepted, while one from another CA and an uncertified host are refused; a pinned fingerprint still works next to a CA;
  - CA parsing.
- golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 13: stable SSH and policy tests (Q-25, Q-15) (branch audit/tests-2)

- **Q-25, corrected diagnosis.** AUDIT/03 said encrypted SSH keys are decrypted "on every production connection". That is wrong: the connector never sets `DialParams.Passphrase`, so production keys are never passphrase-decrypted (the Secret Store already encrypts them at rest). The intermittent failure came only from the passphrase subtests in `pkg/sshclient`. There, bcrypt-pbkdf takes about 0.1 s normally and 1.3 s under `-race` (measured), far more under shuffled parallel runs, against a 5 s budget. Those subtests now get a 60 s budget, documented in the test. No signer cache was added: it would keep decrypted private keys in memory for no production benefit.
- **Q-15:** four sleeps that stood in for synchronisation now check the real condition:
  - `controlmanager/engine_test.go`: instead of sleeping 50 ms, it asserts that a key re-added while processing is not runnable (`queue.Len() == 0`), which is the guarantee itself;
  - `sshclient/dial_policy_test.go` and `netpolicy/policy_test.go`: instead of sleeping 50 ms, a sentinel connection proves no denied dial reached the listener (accepts are ordered);
  - `sshclient/client_integration_test.go`: cancellation now waits until the server holds the connection, and the time is measured from cancellation.
  The remaining sleeps in tests are poll intervals of deadline-bounded waits, or simulated durations.

### Verification

- `go test -race -count=8 -shuffle=on ./pkg/sshclient/`: pass. `go test -race -count=5 -shuffle=on` on `pkg/sshclient`, `pkg/netpolicy` and `internal/controlmanager`: pass. golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 13: managed-resource use cases end to end (branch audit/tests-2)

- `internal/service/managed_flow_test.go` (new): the managed-resource service on real SQLite stores and a real Secret Store, with owner, operator and reader members. It covers:
  - Access Profiles: owner-only create, update and delete; a profile pointing at a missing secret is refused; readers see only the secret reference;
  - Hosts: create needs `inventory:write`; selector listing and an invalid selector; labels need the right revision and `inventory:write`;
  - Operations:
    - preview, then submit refused while execution is disabled, for readers, for a stale reviewed-target hash, for a rule matching nothing, for a rule that includes an unbound host, and for a program outside the allowlist;
    - a successful submit;
    - listing;
    - cancel (readers refused, a repeat cancel is idempotent);
  - deletion: revision checks; deleting a profile still used by a host gives `ErrConflict`, and it works once unused.

### Verification

- `go test -race -cover ./internal/service/`: **81.2%** (28.9% at the start of the phase). golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 13: runtime configuration tests (branch audit/tests-2)

- `internal/runtimeconfig/service_test.go` (new, on a real SQLite repository):
  - publish and rollback by an owner, applied to the live snapshot;
  - refused for operators, readers and owner API tokens, and for stale revisions, restart-only changes and invalid configurations;
  - get, list, status and checksum;
  - **apply is all-or-nothing on prepare**: a participant that refuses leaves the snapshot unchanged, rolls back the others, and records `apply_failed`; the revision applies once every participant accepts it;
  - snapshots are copies;
  - the watcher applies a revision published by another process and stops cleanly on cancellation.
- `internal/transport/http/v1/configuration/handler_test.go` (new): every endpoint and status code against the real service, including strict decoding (unknown fields and trailing JSON are refused).
- Not covered on purpose: a commit failure rolls back every participant, including ones never committed (AUDIT/03 Q-16). That is a known bug scheduled for Phase 19, so no test locks it in.

### Verification

- `go test -race -cover`: `runtimeconfig` 13.3% → **78.2%**; `v1/configuration` 0% → **91.6%**. golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 13: API token, secret and environment tests (branch audit/tests-2)

- `internal/service/api_token_service_test.go` (new):
  - tokens are `mch_pat_` plus a random value, and only their SHA-256 reaches the store;
  - the name is trimmed, the default lifetime is 30 days, and an explicit lifetime is honoured;
  - only owners can issue, list or revoke, and only `operator` or `reader` roles are accepted;
  - name and lifetime bounds are enforced;
  - list and revoke are scoped to the caller's user and workspace.
- `internal/transport/http/v1/secret/handler_test.go` (new), on a real SQLite secrets service:
  - **no response from any endpoint carries secret material**;
  - rotation needs `expectedVersion` (409 when stale);
  - delete retires the secret, keeping its metadata;
  - rewrap from an unknown key gives 503;
  - the service itself refuses operators, readers and owner API tokens (403), not only the router.
- `internal/transport/http/v1/tokens/handler_test.go` (new): the role is normalised; the stored hash is never returned; every error maps to its status, and causes are not leaked.
- `internal/transport/http/v1/environments/handler_test.go` (new): **every call uses the caller's workspace even when the body names another one**; every error status.

### Verification

- `go test -cover`: `v1/secret` 0% → **93.4%**; `v1/tokens` 0% → **100%**; `v1/environments` 0% → **100%**. golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 13: login and session tests (branch audit/tests-2)

- `internal/service/auth_service_test.go` (new):
  - signup normalises the username and email, stores only a bcrypt hash, enforces the 12–72 byte password bounds, and refuses duplicates in any case;
  - login works by username or email in any case;
  - a wrong password and an unknown account give the same `ErrInvalidCredentials`, while a store failure does not;
  - session JWTs are HS256 with issuer `machinarchy`, carry the user and workspace claims, use the configured lifetime (24h when 0), and fail to verify with another secret;
  - `VerifySession`, and no session for a user without a workspace.
- `internal/transport/http/v1/auth/handler_test.go`:
  - the session cookie is HttpOnly, SameSite=Lax and `Path=/`, with `Secure` following production mode;
  - no cookie on any failure, and a store error is not leaked;
  - signup follows the runtime setting over the static one, with 409, 400 and 403 cases;
  - logout expires the cookie; `GET /me` cases.

### Verification

- `go test -cover`: `v1/auth` 12.1% → **93.1%**; `service` 28.9% → 38.5%. golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 13: route authorization matrix (branch audit/tests-2)

- `internal/bootstrap/authz_matrix_test.go` (new): `TestRouteAuthorizationMatrix` builds the fully wired API server (`Runtime.NewAPIServer`: real SQLite stores, services, JWT and role middleware).
  - It creates an owner, an operator and a reader, plus reader and operator API tokens, through the API, and real resources so path IDs exist.
  - It calls every route documented in `/openapi.json` as each of the 6 principals: 401 for anonymous, 403 for a forbidden role, and anything else for an allowed one.
  - A documented route missing from the matrix, or a matrix entry that is not documented, fails the test.
- `internal/transport/http/server.go`: `Server.Handler()`, a test seam that returns the wired handler.

### Verification

- The test passes (59 routes × 6 principals).
- Mutation checks, reverted afterwards:
  - letting readers through the environments write group fails the test with 6 errors;
  - removing the owner check from `ManagedResourceService.CreateAccessProfile` fails it with 4 errors.
  - Removing `RequireHuman` from `/tokens` was **not** detected, because API tokens cannot hold the owner role that `tokens:manage` requires, so that check is redundant there. This is recorded rather than changed.
- golangci-lint on the changed packages: 0 issues.

## 2026-11-18 — Audit Phase 12: end-to-end test in NATS operator mode (branch audit/agent-authz)

- `test/e2e/agent_test.go`: the real monolith and the real agent now run against NATS in operator mode (`natstest`).
  - The gateway uses a controller user with `ControllerPermissions`, plus the account signing key; there is no shared enrolment token.
  - The owner issues a per-host token through `POST /api/v1/agents/enrollment-tokens`, bound to the machine's hostname.
  - The agent starts with the bootstrap credential.
  - New checks: a second agent with the same token is refused and exits 78; the token list shows the agent that used it and never the secret; the agent stored its NATS user JWT.
  - The earlier checks (signed calls, renewal, revocation with exit 78, metrics, SIGTERM) all now run over per-agent credentials.

### Verification

- `MACHINARCHY_E2E_REQUIRED=1 go test -race ./test/e2e/`: pass (20.3 s), against agent `996e8a3`.

## 2026-11-18 — Audit Phase 12: NATS operator-mode setup generator (branch audit/agent-authz)

- `deployments/nats/generate` (new, `go run ./deployments/nats/generate -out DIR`): creates the operator, the system account, the `MACHINARCHY` account with JetStream and a signing key, and two users:
  - `controller`, with `agentgateway.ControllerPermissions` and allow-responses;
  - `bootstrap`, with `agentv1.BootstrapPermissions`.
  It also writes `nats-server.conf` (memory resolver, TLS block to enable) and env snippets. All files are 0600, and it refuses to overwrite. Written in Go instead of an `nsc` script so it is tested; `nsc` was not available here (AUDIT M-10).
- `internal/agentgateway/natsjwt.go`: `ControllerPermissions()`, the single definition of the gateway's NATS reach. `natstest.ControllerCredentials` now takes permissions, so the gateway tests run with exactly those, not an unrestricted user.
- `docs/operations.md`: "NATS in operator mode", with the generated files and a permission table for `nsc` users.

### Verification

- `go test -race ./deployments/nats/generate/`: `TestGeneratedSetup` loads the generated config with `server.ProcessConfigFile`, starts it, and checks:
  - the controller can create the command stream and answer registrations;
  - bootstrap can send a registration request, but cannot read registrations or use the JetStream API;
  - the controller cannot read the default inbox;
  - the files are 0600, and a second run refuses to overwrite.
- `TestGatewayIssuesScopedNATSCredentials` passes with the restricted controller user.
- golangci-lint: only the 2 pre-existing issues. The first run found 4 unchecked `PublicKey` errors and a G302 on the directory chmod (now 0700 with a justified `#nosec`); both were fixed before committing.

## 2026-11-18 — Audit Phase 12: protocol contract test (branch audit/agent-authz)

- `internal/agentgateway/contract_test.go` (new): `TestProtocolGoldenFixtures` finds the protocol module (`go list -m`), and verifies every golden fixture in `agentv1/testdata` with the published test keys (controller seed 0x01, agent seed 0x02). Each fixture must also fail with the other party's key. It fails on a fixture it does not know, and on an expected fixture that is missing (AUDIT M-11).

### Verification

- `go test ./internal/agentgateway/ -run TestProtocolGoldenFixtures`: pass, against agent `fb5f243` (4 fixtures). golangci-lint: 0 issues.

## 2026-11-18 — Audit Phase 12: per-host, single-use agent enrolment tokens (branch audit/agent-authz)

**Behaviour change:** the shared `MACHINARCHY_AGENT_GATEWAY_ENROLLMENT_TOKEN_FILE` is now optional and refused in production. Hosts enrol with owner-issued tokens.

- Migration `000002_agent_enrollment_tokens` (both dialects): stores the token hash, an optional hostname, the issuer, the expiry, and the usage and revocation fields.
- `internal/agentgateway/enrollment.go` (new):
  - `NewEnrollmentToken`: `mae_` plus 32 random bytes, SHA-256 hash only, 1h default lifetime (1m–24h), optional hostname normalised to lower case without a trailing dot;
  - the `Enrollment` and `TokenStore` types;
  - `ErrEnrollmentRejected`.
- `Store.RegisterAgent` now takes the enrolment (AUDIT M-4):
  - agents are looked up by public key only (before: `request_id OR public_key`);
  - a retry of the same request needs no new token;
  - anything else consumes a valid token in the same transaction (the UPDATE re-checks `used_at`, so two registrations cannot share one token);
  - the `agent.registered` audit event records `enrollment` and `token_id`.
- The gateway hashes the presented token for the store, and accepts the shared token only if configured.
- `internal/store/agents`: the token store (create, list, revoke unused), with audit events `agent.enrollment_token_issued` and `agent.enrollment_token_revoked`.
- API (owner and human only), with views that never include the secret or its hash:
  - `POST /api/v1/agents/enrollment-tokens` (returns the secret once);
  - `GET /api/v1/agents/enrollment-tokens`;
  - `DELETE /api/v1/agents/enrollment-tokens/{id}`.
- OpenAPI regenerated. Docs: "Enrolling a host" in `docs/operations.md`, the runbook row, the README route list.

### Verification

- `go test -race ./internal/agentgateway/` (`TestPerHostEnrollmentTokens`, `TestNoSharedTokenAcceptsOnlyIssuedTokens`, `TestNewEnrollmentToken`), `./internal/transport/http/v1/agents/` (new `TestEnrollmentTokenEndpoints`) and `./internal/config/`: pass.
- Store contract `agents` (rewritten: single use, retry, hostname binding, expiry, revocation, no enrolment, shared token, audit details): pass on SQLite and on **PostgreSQL 16**. `migrations are idempotent` now expects 2 migrations.
- `make api-docs`; the route-coverage test passes. golangci-lint `./internal/...`: only the 2 pre-existing issues. gosec flagged the name `tokenColumns` as a hardcoded credential (false positive); it was renamed.

## 2026-11-18 — Audit Phase 12: per-agent NATS credentials from the gateway (branch audit/agent-authz)

**Behaviour change:** in production, the agent gateway now requires `MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT` and `_NATS_ACCOUNT_SIGNING_KEY_FILE` (NATS operator mode).

- `internal/agentgateway/natsjwt.go` (new): `NATSIssuer`. Each agent gets a NATS user JWT whose subject is its Ed25519 identity key as a user nkey and whose permissions are `agentv1.AgentPermissions(agentID)`. It is signed with an account signing key, with a lifetime of 1h by default (5m–24h, at least twice the heartbeat) (AUDIT M-10).
- `internal/agentgateway/gateway.go`: register and renew responses carry the JWT when an issuer is configured. A revoked or unknown agent gets none. The gateway uses the `_INBOX_CONTROLLER` inbox prefix, so enrolling agents cannot read its replies.
- `internal/config/config.go`: `MACHINARCHY_AGENT_GATEWAY_NATS_ACCOUNT`, `_NATS_ACCOUNT_SIGNING_KEY_FILE` (0600, must be an account seed) and `_AGENT_JWT_TTL`. Both keys go together, and production requires them. `internal/bootstrap/agents.go` wires the issuer and logs whether it is on.
- `internal/testutil/natstest` (new): embedded NATS in operator mode (operator, system account, JetStream account with a signing key) for tests.
- `go.mod`: `nats-io/jwt/v2` and `nkeys` become direct requirements (they were already in the graph; same versions).
- `docs/operations.md`, `.env.example`: the three settings.

### Verification

- `go test -race ./internal/agentgateway/ ./internal/config/`: pass.
  - New `TestGatewayIssuesScopedNATSCredentials` (operator-mode NATS). The JWT subject is the agent key, the issuer account and permissions are exactly as specified, and the expiry is about the lifetime. With the JWT, the agent renews over its own connection and binds its own consumer, but cannot subscribe to registrations. A revoked agent gets no JWT.
  - New `TestNATSIssuerValidation` (6 cases), plus 9 new config cases and a production case.
- `MACHINARCHY_E2E_REQUIRED=1 go test -race ./test/e2e/`: pass, in development mode without JWT issuing, against agent `996e8a3`.
- golangci-lint on the changed packages: 0 issues.

## 2026-11-18 — Audit Phase 11: document invoke results (branch audit/http-hardening)

- `internal/transport/http/v1/agents/handler.go`: the OpenAPI description of `POST /api/v1/agents/{id}/invoke` now says that 200 means the agent answered and the body's `status` must be checked. `rejected` and `failed` are agent answers and return 200; 503 and 504 mean there was no answer. 504 is now listed. Behaviour is unchanged (decision for AUDIT/09 F9-05: keep 200, document it).
- `docs/swagger.json` and `docs/swagger.yaml` regenerated with swag v1.16.4; only the invoke entry changed.

### Verification

- `make api-docs`; `go test ./internal/transport/http/v1/` (route-coverage test): pass. golangci-lint on the agents handler: 0 issues.

## 2026-11-18 — Audit Phase 11: remove unreachable code (branch audit/http-hardening)

Removed everything `deadcode -test ./...` reported as unreachable from any program or test (AUDIT/09 F9-04 and §1.3):
- `Runtime.Metrics` (`internal/bootstrap/runtime.go`), never called;
- the `Gateway.nc` field (`internal/agentgateway/gateway.go`), written but never read;
- `SnapshotManager.Check` (`internal/runtimeconfig/config.go`), never called;
- `eventing.Command`, `CommandMetadata` and `HostSpecUpdateCommand` (`internal/eventing/contracts.go`), used only by their own test, which is removed too. Host spec changes go through `ManagedResourceService` and the outbox events.

### Verification

- `deadcode -test ./...` (x/tools v0.52.0): no findings in machinarchy (before: 4).
- `go test -race` for `eventing`, `bootstrap`, `agentgateway` and `runtimeconfig`: pass. golangci-lint on those packages: 0 issues.

## 2026-11-18 — Audit Phase 11: CLI refuses tokens over plain HTTP (branch audit/http-hardening)

**Behaviour change:** a CLI context whose server is `http://` on a non-loopback host now fails with a usage error until the cluster is re-added with `--insecure-http`.

- `internal/cli/config/config.go`: `checkTransport` and `IsLoopbackHost`. `Resolve` and `SetCluster` refuse plain `http://` to anything but `localhost`, `*.localhost` or a loopback IP. `Cluster.InsecureHTTP` (`insecure-http` in the config file) is the per-cluster opt-in. It does not apply to a server overridden by flag or environment (AUDIT S-18).
- `internal/cli/commands/config.go`: `config set-cluster --insecure-http`.
- Tests that used `http://*.example` servers for precedence checks now use `https://`; `docs/cli/README.md` documents the rule.

### Verification

- `go test ./internal/cli/...`: pass. New tests: `TestPlainHTTPTokenTransport` (10 cases, including an override bypass attempt and a `localhost.example.test` look-alike), `TestSetClusterRequiresOptInForRemoteHTTP`, and two command-table cases. With the guard disabled, both new config tests fail.
- golangci-lint `./internal/cli/...`: only the 2 pre-existing issues (`client_test.go` unused parameter, `APIError` stutter).

## 2026-11-18 — Audit Phase 11: API docs and metrics off the public listener (branch audit/http-hardening)

**Behaviour change:** in production, `/openapi.json`, `/scalar` and `/scalar/init.js` are no longer served unless `MACHINARCHY_API_DOCS_ENABLED=true`.

- `internal/config/config.go`: new `MACHINARCHY_API_DOCS_ENABLED` (`--api-docs-enabled`; default `true` in development, `false` in production) and `MACHINARCHY_METRICS_LISTEN_ADDR` (`--metrics-listen-addr`; must be host:port on a different port from the API).
- `internal/transport/http/server.go`: `registerOperationalRoutes` serves health always, `/metrics` only when there is no separate metrics listener, and the docs only when enabled. `useMetricsListener` binds a second listener that serves `/metrics` and nothing else. It is bound before readiness is signalled and shut down within the same budget as the API listener (AUDIT S-17).
- `docs/operations.md`, `README.md`, `.env.example`: the two settings.

### Verification

- `go test -race ./internal/transport/http/ ./internal/config/`: pass. New tests: `TestOperationalRoutesFollowConfiguration` (4 combinations), `TestMetricsListenerServesOnlyMetrics` (serves metrics, 404 for anything else, closed after shutdown) and `TestLoadOperationalEndpoints` (8 cases).
- golangci-lint on the changed packages: 0 issues. The first commit attempt had 2 (an unclosed response body in a test, and an unchecked `SplitHostPort`); both were fixed before amending.
- Manual: a production monolith on SQLite with `MACHINARCHY_METRICS_LISTEN_ADDR=127.0.0.1:19090`:
  - the API port answered `/healthz/ready` 200, and `/metrics`, `/openapi.json` and `/scalar` 404;
  - `/api/v1/me` returned 401 with HSTS, `no-store` and the deny-all CSP;
  - the metrics port served `/metrics` 200 and `/healthz/live` 404;
  - SIGTERM: exit 0, and both ports closed.

## 2026-11-18 — Audit Phase 11: security headers and API reference policy (branch audit/http-hardening)

- `internal/transport/http/middleware/headers.go` (new): `SecurityHeaders` sets `nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, same-origin COOP and CORP, and a deny-all CSP on every response. HSTS is added in production only. `/api` responses add `Cache-Control: no-store`. It is used by the API server and by the operations server (AUDIT S-16).
- `internal/transport/http/scalar.go`: the reference page has its own CSP (scripts only from this origin and the pinned `@scalar/api-reference@1.75.0` file, no inline scripts). The init code moved to `/scalar/init.js`, and Scalar's telemetry and web fonts (`fonts.scalar.com`) are off (AUDIT S-11). SRI is not added: computing the hash needs the file, and fetching it was out of scope.
- `docs/operations.md`: new "Security headers" section.

### Verification

- `go test ./internal/transport/http/ ./internal/transport/http/middleware/`: pass (new `TestSecurityHeaders`, `TestSecurityHeadersCanBeOverriddenByHandler`, `TestScalarReferencePolicy`).
- golangci-lint on `internal/transport/http/...`: 0 issues.
- Manual: a development monolith served `/scalar` in the browser pane. The reference rendered the spec, and the console showed no CSP violations once the web fonts were disabled. Before that, only the 14 font loads from `fonts.scalar.com` were blocked.

## 2026-11-18 — Audit follow-up: e2e requires exit 78 from a revoked agent (branch audit/followup)

- `test/e2e/agent_test.go`: after revocation the test now waits for the agent to exit by itself and requires exit status 78 (machinarchy-agent `5ec5beb`, AUDIT/09 F9-02). Before, it accepted any exit, and usually stopped the agent with SIGTERM before it noticed. **CI's `MACHINARCHY_AGENT_REF` must point at an agent revision that includes `5ec5beb`.**
- `docs/runbook.md`: the revoked-agent row mentions exit 78 and the restart policy.

Verification: `MACHINARCHY_E2E_REQUIRED=1 go test -race -count=2 ./test/e2e/` passes with the current agent; against agent `a7aa03c` it fails with "revoked agent exited with exit status 1, want exit status 78".

## 2026-11-18 — Audit follow-up: govulncheck gate with reviewed allowlist (branch audit/followup)

- `scripts/security/govulncheck.sh` (new): runs `govulncheck -format json` and fails (exit 3) on any vulnerability the code calls, unless `scripts/security/govulncheck-allowlist.txt` has an unexpired entry for it and no fixed version exists. It notes allowlist entries that no longer match.
- `scripts/security/govulncheck-allowlist.txt` (new): accepts GO-2026-6875 and GO-2026-6872 (Echo v4.16.4, no fix; not exploitable here, AUDIT/02 S-22) until 2027-02-16.
- `make vuln` and the CI `security` job use the script. Before, CI ran plain `govulncheck ./...`, which exits 3 on these two advisories, and `orchestrate-release` needs `security`, so every release was blocked (AUDIT/09 F9-01).
- `docs/SECURITY.md` explains how to accept an advisory; `.github/WORKFLOWS.md` and `README.md` updated.

### Verification

- `scripts/security/govulncheck.sh` against the real module: exit 0, both advisories reported as accepted.
- Failure paths: empty allowlist → exit 3 for both; an expired entry → exit 3, and a stale entry is noted; a fake report with a fixed version → exit 3 ("upgrade the module").
- `shellcheck` clean. `make vuln`: exit 0; with `GOVULNCHECK_ALLOWLIST=/dev/null` it fails. `ci.yml` parses as YAML.
- Not verified: the workflow on GitHub (nothing pushed).

## 2026-11-18 — Audit Phase 8: tests, CI/CD and operations (branch audit/ops; recorded late)

This entry was missing when Phase 8 was committed; it is added here and summarizes those commits (`99b32db`..`d632af4`).

- **Agent gateway** (`internal/agentgateway`, `internal/store/agents`, `agents` table in both baselines, `/api/v1/agents` routes, `MACHINARCHY_AGENT_GATEWAY_*` settings): controller side of `protocol/agentv1`, imported from `../machinarchy-agent/protocol` through `replace`. Runs in the Control Manager and monolith roles. Synchronous capability calls only; no Operation integration.
- **Fixes found by new tests:** `globMatch` with `*` in values (fuzz); per-host timeouts recorded as `TimedOut`/`timeout`; secret rotation keeps the stored name; a revoked agent re-enrolling gets `enrollment_rejected`; the image's `/data` is `0700`.
- **Tests:** agent end-to-end test (`test/e2e`), 7 fuzz targets, operation worker, secrets, JWT middleware and gateway tests.
- **Runtime:** Control Manager, operation worker and gateway Prometheus metrics; 25 s API request deadline; `healthcheck` subcommand in the server binaries.
- **Build and CI:** digest-pinned multi-stage images with healthchecks and allowlist `.dockerignore`; reproducible ldflags builds; `ci.yml` rewritten (verify, security, images, release) with the agent repository checked out alongside.
- **Docs:** README, `docs/operations.md`, new `docs/runbook.md`, `.env.example`.

Verification (run at the time and repeated in AUDIT/09 on a clean clone): build, vet, `go test -race ./...` (33 packages, including the end-to-end test) and PostgreSQL 16 contract suites pass; lint has the 2 pre-existing issues; gosec 0; coverage 48.4%. CI never ran on GitHub.

## 2026-11-18 — Audit Phase 7: cleanup

**Recreate existing databases.** The schema is now one baseline per dialect; older databases are refused at startup.

- The legacy host, run, fleet, job and metrics-history stack is deleted (API, services, stores, tables). The managed API is complete (list/delete/labels, Access Profile reads, operation lists, target preview bound by a hash) and the CLI uses it: `get hosts|profiles|operations`, `create|delete|label host`, `run`, `cancel operation`.
- One store implementation per area for SQLite and PostgreSQL (`store/accounts`, `store/resources`, `store/management`, helpers in `store/sqlx`); PostgreSQL uses pgx.
- One error format, `{"error", "code"}`, and one list format, `{"items", "nextCursor"}`. The OpenAPI spec covers every route and a test keeps it that way.
- Destructive CLI commands ask for confirmation (`--yes`, `--no-input`).
- `make smoke` drives the CLI against a fresh monolith. ADRs are merged into `docs/adr` (ADR-055 records the managed-only model); phase documents moved to `docs/archive`.

## 2026-11-17 — Makefile refactor

### Changes in this update

- Restructured the developer Makefile into five topic files: `mk/config.mk`, `mk/build.mk`, `mk/checks.mk`, `mk/containers.mk` and `mk/help.mk`. These replace `go.mk`, `quality.mk`, `test.mk`, `security.mk`, `compose.mk` and `ssh.mk`. Removed the stale `mk/README.md`.
- **Fixed `make build` and `build-release`.** They no longer build the deleted `cmd/agent`. Removed `build-agent` and `run-agent`.
- Version metadata (`VERSION`, `COMMIT`, `BUILD_TIME`) is computed once per invocation and can be overridden.
- Go linker flags moved to `GO_LDFLAGS`, so an exported C `LDFLAGS` can no longer leak into Go builds.
- `build-release` uses target-specific variables instead of a recursive `make`.
- Shared helpers (`go_build`, `run_with_env`, `require_tool`) replace repeated recipes.
- **`run-*` targets take extra arguments through `ARGS="..."`.** The previous trick that turned extra command-line words into no-op targets is gone: it could silently trigger real targets such as `build`. The env file is now sourced by absolute path.
- Added `tidy-check` (`go mod verify` + `go mod tidy -diff`) and included it in `verify` and `verify-full`.
- `lint` no longer re-runs `fmt-check`; golangci-lint already enforces gofmt.
- `verify-full` uses `test-race` instead of running the suite twice.
- `help` now shows usage and common variables.
- Updated `docs/development/getting-started.md`.

### Verification

- All 57 targets shared with the previous Makefile were dry-run (`make -n`) and diffed against it. 34 are identical. The differences in the rest are the intended ones listed above.
- Ran successfully: `make -j4 build`; `make build-release VERSION=1.0.0` (binary reports 1.0.0 and was built with `-trimpath`); `make build-cli VERSION=9.9.9-test`; `make run-cli ARGS=version`; `make vet tidy-check`; `make test` (29 packages ok); `make clean`.
- `make verify`, `make shellcheck` and `make vuln` run correctly but exit non-zero on findings that predate this change: 4 golangci-lint issues, shellcheck errors in `scripts/dev/setup-local.sh` and `scripts/usecases/run.sh`, and the Echo advisories GO-2026-6875/6872. These are tracked in `AUDIT/00` and `AUDIT/02`.
- Tested with GNU Make 3.81, the macOS default.

## 2026-11-14 — CLI foundation and API client (Phase 2)

### Changes in this update

- Added `internal/cli/clierr`: classified CLI errors with stable exit codes (0 ok, 1 failure, 2 usage/config/input, 3 auth, 4 API/network/timeout, 6 not found, 7 conflict, 130 interrupted; 5 reserved for wait deadlines) and remediation hints.
- Reworked `internal/cli/api/client.go` around one request path: bearer authentication, `Accept`/`User-Agent` headers applied in a single place; configurable per-request timeout (`--request-timeout`, default 30s); caller-context cancellation; response bodies always closed; bounded success and error bodies; escaped path segments preserved (an identifier containing `/` can no longer change the route; dot and empty segments are rejected); redirects are no longer followed so the token cannot be replayed elsewhere; 202/204 empty bodies handled; token validated before use. Resource methods and the `Client`/`ManagementClient` interfaces are unchanged.
- Added `api.APIError` (status, sanitised message, request ID, `Retry-After`, structured fields) with status-to-exit-code mapping and hints; transport failures now report the cause without repeating the request URL.
- `internal/cli/config`: the YAML document is parsed directly (Viper now only resolves flag/environment overrides), so context, cluster and user names keep their exact case and dots; config errors are classified and carry hints; added request-timeout, quiet, no-headers and no-input settings, an explicit-output accessor, `LoadSettings` (no file read), `ValidateToken`, size-bounded reads, and a stderr warning (never fatal) when a config file containing tokens is readable by other users. `--yes` is never read from the environment or config file. Undocumented top-level preference keys in the YAML file (`output`, `server`, ...) are no longer honoured; the documented format is unchanged.
- `internal/cli/output`: added a shared `Printer` (table, JSON, YAML, `--no-headers`, `--quiet`); `PrintHosts`/`PrintHost` remain and produce identical output.
- `internal/cli/factory.go`: `Printer`, `OutputFormat` (per-command default), `Confirm`/`RequireConfirmation` (never prompts without a terminal or with `--no-input`), config warnings on stderr.
- `internal/cli/root.go`, `run.go`, `cmd/machinarchy/main.go`: added global flags `--server`, `--request-timeout`, `--quiet/-q`, `--no-headers`, `--no-input`, `--yes/-y`; `--output` now defaults to "per command" instead of a fixed `table` (existing behaviour preserved); global settings are validated before any command runs; duplicate or reserved command names panic at registration; `help`, `completion`, `version` and group help no longer read the config file; command groups are strict: an unknown subcommand (for example `secret lst`) now exits 2 instead of printing help and exiting 0; `cli.Run` owns error presentation (`Error:` / `Hint:`), maps errors to exit codes, and Ctrl-C now exits 130 (previously 0).
- Commands: `get hosts` uses the shared printer and classified errors (host/environment not found = 6, ambiguous = 2); `config` and `runtime-config`/`secret` input errors are usage errors (2); `writeJSON` tolerates an empty body; added `machinarchy version`.
- Tests: new unit tests for clierr, the API client (headers, serialization, error classification, redirects, cancellation, timeouts, body closure, size limits, path escaping), config (names, precedence, permissions, errors), output, factory/confirmation, root/exit codes, command registration/help/compatibility, `get hosts`, `config` end to end, and management commands against a real HTTP test server; plus an ADR-035 guard test that fails if CLI code imports application, database or transport packages or uses `net/http` outside `internal/cli/api`.
- Docs: `docs/cli/configuration.md`, `commands.md`, `troubleshooting.md` updated (global flags, precedence, environment variables, exit codes, command groups, `version`, config-file security). Corrected the documented default config path to `.machinarchy/config.yaml` to match the code.

### Validation

- **Not compiled and not run.** The authoring environment had no Go toolchain and no network access, so `go build`, `go vet`, `gofmt`, `golangci-lint` and `go test` were NOT executed. All code and tests were checked by reading and by a delimiter-balance script only; compile and test failures are possible and must be checked with `go build ./... && go test ./internal/cli/... ./cmd/...` before merging.
- Behaviour that depends on Cobra or Viper internals (group typo handling, flag/environment precedence, `help` skipping the config file) was reasoned from their documented behaviour, not observed.

## 2026-11-12 — Refresh implemented API and CLI use cases

### Changes in this update

- Rewrote `docs/examples/example-usecases.md` against the current API, CLI, managed Host/Access Profile/Operation, legacy Host/Run, runtime configuration, and Secret Store implementations. Clarified the distinct legacy and managed workflows, corrected endpoint and response semantics, and documented current limitations instead of planned functionality.

### Validation

- Cross-checked documented routes, payload fields, CLI commands, authorization requirements, and lifecycle behavior against handlers, services, runtime composition, and CLI command registrations.
- `bash -n` over all 26 shell examples and `git diff --check` — passed.
- `GOCACHE=/tmp/machinarchy-doc-gocache go test -count=1 ./internal/cli/...` and `GOCACHE=/tmp/machinarchy-doc-gocache go run ./cmd/machinarchy --help` — passed. No live API calls or full application tests were run; the examples require a configured Machinarchy service and credentials.

## 2026-11-12 — Phase H managed Host access and Operations

### Changes in this update

- Completed the managed Host Access Profile path from approved ADR-054: workspace-bound immutable profile revisions, SQLite/PostgreSQL migrations, binding-aware Secret Store authorization, Host-owned endpoint/trust, and durable profile-change notifications that fan out reconciliation.
- Added the connector-neutral HostConnector and Go SSH adapter with pinned host-key verification, version-pinned SecretRef resolution, bounded connections, context deadlines, argv quoting, separate bounded stdout/stderr capture, safe error classes, and cancellation cleanup. Wired managed Host reconciliation into Control Manager and canonical managed Host/Profile/Operation HTTP application routes.
- Added a separate bounded Operation worker with durable outbox scheduling and level scans, authorization/policy checks, cancellation, encrypted persisted results, PostgreSQL lease fencing, and restart recovery that marks uncertain executions Interrupted rather than replaying commands. Optimistic conflicts during cancellation, target updates, and finalization reload and retry; Host deletion cancels active Operations and waits for terminal state before removal.
- Changed SSH egress defaults to deny private/loopback ranges and all TCP ports unless explicitly configured. Added bootstrap and hot-reloadable runtime port allowlists; updated legacy test fixtures to opt in where they intentionally use private LAN addresses and ephemeral test ports. Updated architecture, security, environment-example, ADR-054, and Phase H documentation.

### Validation

- `GOCACHE=/tmp/machinarchy-go-cache go test -count=1 -timeout 90s ./internal/domain/resource ./internal/secrets ./internal/hostaccess ./internal/operationworker ./internal/controlmanager ./internal/store ./internal/service ./internal/bootstrap ./internal/transport/http/v1/managedresource ./pkg/netpolicy ./pkg/sshclient` — passed.
- `GOCACHE=/tmp/machinarchy-go-cache go test -count=1 -run '^TestManagedHostAndOperationEndToEnd$' -v -timeout 30s ./internal/hostaccess` with local-listener permission — passed, covering registration, persistence/outbox, SSH reconciliation, Operation execution/result, cancellation, restart recovery, and Host deletion.
- `GOCACHE=/tmp/machinarchy-go-cache go test -race -count=3 -run '^TestManagedHostAndOperationEndToEnd$' -timeout 2m ./internal/hostaccess` with local-listener permission — passed, including long-running command and cancellation conflict coverage.
- `GOCACHE=/tmp/machinarchy-go-cache go test -count=1 -timeout 2m ./...` with local-listener permission — passed. The same command without that permission failed only at the existing HTTP listener bind test because this sandbox disallows socket binding.
- `git diff --check` — passed. PostgreSQL integration was not run: `MACHINARCHY_TEST_POSTGRES_URL` is unset and Docker daemon access is denied. Lint checks were not run, per the current instruction to stop focusing on linters.

### Known limitations

- PostgreSQL migration, transaction, and multi-manager lease behavior still require integration validation against a live PostgreSQL service. Deployments must mirror application CIDR/port policy in an independent egress firewall. Encrypted private-key passphrases and automatic retry of uncertain remote commands are unsupported. Existing legacy Host and Run records are preserved and are not automatically migrated into managed Host resources.

## 2026-11-12 — Phase H.2 Access Profile domain and persistence foundation

### Changes in this update

- Added workspace-owned Access Profile domain/revision types, optimistic head update and repository contract; added SQLite/PostgreSQL migration 000011 for profile heads/revisions and Host lookup indexing.
- Added transactional profile create/revision, audit and outbox event persistence, workspace-bound Host profile validation, tombstone deletion checks, and a binding-aware Secret Store authorizer for Control Manager and Operation worker contexts.
- Added SQLite resource contract coverage for immutable revisions, stale update conflict, Host reference lookup, cross-workspace assignment rejection, referenced-profile deletion conflict, and profile outbox events.

### Validation

- `GOCACHE=/tmp/machinarchy-go-cache go test -count=1 -timeout 60s ./internal/store -run '^TestManagedResourceContract/sqlite/Access_Profile_revision_isolation_and_outbox$'` — passed.
- Initial broader focused run exposed the outbox schema requirement that subject generation be positive; profile events now use their revision as generation. PostgreSQL integration was skipped because `MACHINARCHY_TEST_POSTGRES_URL` is unset. Full H.2 validation remains incomplete.

## 2026-11-12 — Phase H scoped Secret Store resolution boundary

### Changes in this update

- Replaced purpose-only secret resolution with a typed workload/resource request and required an injected authorization port before any secret lookup or decryption.
- Configured bootstrap with a deny-all resolver until the subsequent Access Profile milestone supplies a binding-aware authorizer; updated Secret Store tests to use explicit authorization fixtures.
- Added a narrow `.gitignore` exception so the `internal/secrets` source package and this change appear in repository status/reviews.

### Validation

- `gofmt`, `git diff --check`, `GOCACHE=/tmp/machinarchy-go-cache go test -count=1 -timeout 60s ./internal/store/management ./internal/bootstrap` — passed. Lint checks were not run, consistent with the current work-session instruction to stop focusing on linters.

## 2026-11-12 — Proposed Phase H Access Profile ADR

### Changes in this update

- Added proposed ADR-054 covering workspace-scoped reusable Access Profiles, immutable revisions, Host/Operation binding, scoped Secret Store authorization required by ADR-038, deletion/disable behavior, outbox fan-out, and SQLite/PostgreSQL persistence implications.
- The ADR is explicitly proposed and requires owner approval; no implementation or migrations were changed.

### Validation

- Reviewed existing Host/Operation models, Secret Store contracts, ADR-028, ADR-038, and Phase 2/7 architecture documents. No tests were run because this update contains no code changes.

## 2026-11-12 — Phase G bounded KEK rewrapping

### Changes in this update

- Added migration 000010 to version secret value AAD while retaining the original AAD key ID for legacy ciphertext.
- Added resumable, owner-authorized batch rewrapping of stored DEKs to the active external KEK. Rewrapping leaves secret ciphertext and immutable version identifiers unchanged; each successful update is audited without key material or plaintext.
- Exposed rewrapping through the Secret API and CLI and documented the staged keyring/restart/rewrap/removal procedure.

### Validation

- `gofmt` and focused `go test -count=1 -timeout 60s ./internal/store/management ./internal/runtimeconfig ./internal/transport/http/v1/secret ./internal/cli/api ./internal/cli/commands` — passed, including bounded-batch resume, authorization, and legacy ciphertext compatibility.
- `go test -count=1 -timeout 2m ./...` — failed at `internal/transport/http/TestOperationsServerStartsAndShutsDown` waiting for its listener; other reported packages passed. PostgreSQL integration remains unavailable because no test URL is configured and Docker is unavailable. Lint checks were not run as directed.

## 2026-11-12 — Phase G runtime retry and key handling hardening

### Changes in this update

- Bounded configuration notification polling to one second and added capped exponential retry backoff after database or apply failures, avoiding rapid repeated reload attempts while preserving periodic recovery checks.
- Wipe temporary KEK copies after Secret Store use without modifying key-provider-owned buffers; added regression coverage for key ownership and retry backoff bounds.

### Validation

- `gofmt`, `git diff --check`, `go test -count=1 -timeout 60s ./internal/runtimeconfig ./internal/store/management`, focused API/CLI/bootstrap/config package tests — passed.
- `go test -count=1 -timeout 2m ./...` — failed at the existing `internal/transport/http/TestOperationsServerStartsAndShutsDown` listener test; the other reported packages passed. No HTTP code was changed in this update.
- PostgreSQL integration validation — blocked: `MACHINARCHY_TEST_POSTGRES_URL` is unset and the Docker daemon is unavailable. Lint checks were not run as directed for this work session.

## 2026-11-12 — Phase G configuration/secrets and bootstrap lifecycle verification

### Changes in this update

- Implemented global typed runtime configuration revisions, compare-and-swap updates, history/rollback, SQL outbox hints, process application status, atomic snapshots, periodic checks, and safe hot-reload of logging, SSH target policy, operation admission policy, and signup behavior. Restart-only worker/pool settings are reported as restart-required and rejected when changed at runtime.
- Added external bootstrap key/keyring file loading, encrypted versioned Secret Store records using per-version DEKs and AES-GCM authenticated data, owner/human authorization, metadata/audit endpoints, rotation, retirement, and CLI management through the API. Plaintext is write-only at the API and CLI.
- Fixed bootstrap lifecycle validation so non-cancellable contexts are rejected before component startup; lifecycle tests use explicit cancellation contexts.

### Validation

- Bootstrap regression test and full bootstrap package tests — passed.
- `go test -count=1 -timeout 2m ./...` — failed only at `internal/transport/http/TestOperationsServerStartsAndShutsDown` because its listener did not bind in this environment; all other listed packages passed.
- PostgreSQL test script — blocked because Docker cannot connect to the local daemon. PostgreSQL behavior remains unverified.
- `golangci-lint run` — not completed successfully; Go module cache writes under `/Users/mleus/go/pkg/mod/cache` are denied and package loading fails. No dependency files or lint rules were changed.
- Full Phase G docs/changelog completion is recorded here; configuration examples and user-facing documentation updated separately in this change.

Project change history maintained alongside the code. Entries are newest first. Each entry distinguishes changes made in that update from the implementation baseline and records only validation that was actually performed.

## 2026-11-11 — Phase F event infrastructure and control loop

### Changes in this update

- Added versioned command/event envelopes, transactional Host outbox records, per-consumer delivery claims, retry/quarantine state, retention, and PostgreSQL resource fencing/resync leases. SQLite remains the single-Control-Manager profile; PostgreSQL coordination uses database-backed claims and leases.
- Replaced the Control Manager's new resource path with an outbox dispatcher, deduplicating bounded resource-key queue, bounded workers, retries with jitter and global rate limiting, startup/periodic resynchronization, latest-state controller reads, and graceful drain/cancellation. Imperative Operation execution remains separate.
- Added a default Host controller that handles logical deletion and records `ConnectorUnavailable` for managed Hosts until a connector is wired. Existing legacy API/NATS Host flows are not dual-written to the canonical resource store and therefore are not reconciled by this path.
- Added migration 000008 for SQLite and PostgreSQL, cross-engine outbox/coordination contracts, lifecycle and failure tests, and Phase F execution/sequence documentation. No NATS or Kafka dependency was introduced.

### Validation

- `gofmt`, `git diff --check`, focused Phase F package tests, `go test -race ./internal/controlmanager ./internal/eventing ./internal/store ./internal/bootstrap ./internal/config`, and `go vet ./...` — passed.
- `go test ./...` — all listed packages passed except `internal/transport/http/TestOperationsServerStartsAndShutsDown`, which failed waiting for its listener to bind; no HTTP code was changed in this phase.
- PostgreSQL integration tests were skipped because `MACHINARCHY_TEST_POSTGRES_URL` was not configured. Benchmarks and security checks were not run.

### Known limitations

- The initial Host controller does not perform remote convergence; it reports unavailable connector capability and retries. The legacy API Host model is not migrated to or synchronized with canonical resource records. Multi-replica PostgreSQL coordination is implemented but was not integration-tested against a live PostgreSQL instance.

## 2026-11-11 — Phase E domain and persistence foundation

### Changes in this update

- Added connector-neutral managed Host and Operation domain types with UUID identity, desired/observed state, generation/revision semantics, conditions, validation, and lifecycle transitions. Kept the existing SSH-shaped Host and Run APIs intact.
- Added shared resource repository ports and SQLite/PostgreSQL persistence adapters, transactional audit writes, optimistic revision checks, encrypted Operation specifications and target output, target snapshots/results, workspace-safe environment references, indexes, and migration 000007 for each engine.
- Added domain and cross-engine repository contract tests for resource creation/read/update/deletion, generation and status updates, concurrent stale-write rejection, Operation lifecycle/encryption, rollback, and migrations. The canonical tables are additive; legacy `hosts` and `runs` data are not migrated or redirected, and event/outbox publishing remains out of scope.

### Validation

- `gofmt` — passed for changed Go files.
- `GOCACHE=/tmp/machinarchy-go-cache go test ./internal/domain/resource ./internal/store` — passed. SQLite migration and repository contracts ran; PostgreSQL contract tests were skipped because `MACHINARCHY_TEST_POSTGRES_URL` was not configured.
- `GOCACHE=/tmp/machinarchy-go-cache go test -race ./internal/domain/resource ./internal/store`, `go vet ./...`, and `git diff --check` — passed.
- `GOCACHE=/tmp/machinarchy-go-cache go test ./...` — all other packages passed, but `internal/transport/http/TestOperationsServerStartsAndShutsDown` failed waiting for its listener to bind. The same isolated test failed; no HTTP code was changed. Benchmarks and security checks were not run.

## 2026-11-11 — Phase D repository foundation and runtime composition

### Changes in this update

- Centralized API, Control Manager, and all-in-one process construction in `internal/bootstrap`; command entry points now load config, create signal contexts, and select a runtime role. All-in-one composes the existing API and worker components over one runtime.
- Added shared structured logger/telemetry initialization, listener-ready startup, bounded HTTP/worker shutdown, startup-context propagation, and propagation of runtime cleanup failures. Added broker URL validation with a setting-specific error.
- Updated runtime architecture documentation and added lifecycle/configuration tests. The Agent remains an explicit placeholder; no Agent runtime was added. No domain, API behavior, persistence schema, broker behavior, or security policy was changed.

### Validation

- `gofmt` and `git diff --check` — passed.
- `go test ./...` — passed.
- `go test -race ./internal/bootstrap ./internal/config ./internal/transport/http` — passed.
- `go vet ./...` — passed.
- `go build ./cmd/api ./cmd/controlmanager ./cmd/monolit ./cmd/machinarchy ./cmd/agent` — passed.
- `go run ./cmd/machinarchy --help` — passed. Runtime lifecycle tests cover API, Control Manager, and all-in-one component topologies; an external DB/NATS-backed process launch was not run.
- No PostgreSQL-specific integration startup, benchmark, or security test was run.

## 2026-11-11 — Phase C engineering roadmap and backlog

### Changes in this update

- Added `docs/architecture/phase-c-implementation-roadmap.md` with ten milestone outcomes, a 40-item GitHub-ready backlog, dependencies, acceptance/testing/documentation criteria, priority matrix, critical paths, deferred capabilities, and Definition of Done.
- Recorded approval-metadata reconciliation and product/security decision gates without introducing new architecture decisions. No source code, tests, migrations, or deployment files were changed.
- Phase D has not started and remains gated on owner approval.

### Validation

- `git diff --check` — passed. No tests, builds, benchmarks, or security checks were run because this update is documentation only.

## 2026-11-11 — Phase B repository gap analysis

### Changes in this update

- Added `docs/architecture/phase-b-repository-gap-analysis.md`, mapping the current repository to the approved architecture baseline, classifying implementation gaps and actions, recording risks and potential breaking changes, preserving existing test contracts, and ordering future implementation work.
- No source code, tests, configuration, or package layout were changed. No tests, builds, benchmarks, or security checks were run. The Go package listing could not be completed because the sandbox denied writes to the Go cache; dependency-cycle status remains unverified.
- Phase C is not started and remains gated on owner approval.

### Validation

- `git diff --check` — passed. No tests, builds, benchmarks, or security checks were run.

## 2026-11-11 — Implementation architecture baseline proposal

### Changes in this update

- Consolidated approved Phase 1–11 architecture decisions, ADR precedence, Phase 12 integration status, initial implementation scope, mandatory engineering/security/database/testing requirements, production-only conditions, deferred/rejected capabilities, known implementation gaps, and remaining owner decisions into `docs/architecture/implementation-baseline.md`.
- Read the supplied implementation execution prompt and repository guidance. No source code, migrations, deployment files, or tests were changed.
- The baseline is proposed for owner approval; Phase B remains gated on that approval.

### Validation

- `git diff --check` and whitespace checks of the baseline and changelog passed. No tests or implementation checks were run because this update is documentation only.

## 2026-11-11 — Phase 12 architecture validation and final blueprint

### Changes in this update

- Recorded approval to proceed from Phase 11 on its proposed deployment/scaling baseline.
- Added the integrated architecture review, package/dependency model, 16 end-to-end failure/recovery traces, cross-phase conflict register, architecture classifications, staged implementation roadmap, complete ADR index, acceptance checklist, and ADR-053. Amended ADR-007 and older Phase 1/3 text to align broker timing with the accepted ADR-018/Phase 4 and Phase 11 decisions. No source code, schema, manifests, or runtime behavior changed.
- The blueprint remains owner-approval pending. It recommends persist-first Host registration with asynchronous reachability, Control Manager ownership of durable Operation workers, and optional/deferred JetStream; these are target contracts, not implemented behavior.

### Validation

- `git diff --check` and documentation whitespace checks passed. No tests, architecture automation, load tests, or recovery exercises were run because this update is documentation only.

## 2026-11-11 — Phase 11 deployment, scalability and future evolution proposal

### Changes in this update

- Recorded approval to proceed from Phase 10 on its observability, reliability, and SRE design baseline.
- Added all-in-one, standalone API/Control Manager, and PostgreSQL multi-replica topologies; SQLite/PostgreSQL deployment boundaries; DB-backed lease/fencing requirements; JetStream adoption criteria; future Agent enrollment/heartbeat lifecycle; optional container/Kubernetes guidance; upgrade compatibility; and explicit 100/1,000/10,000 Host planning assumptions with no benchmark claims. Added ADRs 047–052. No code, deployment manifests, migrations, Agents, or coordination mechanisms were implemented.

### Validation

- `git diff --check` and documentation whitespace checks passed. No tests, load tests, benchmarks, or restore exercises were run because this update is documentation only.

## 2026-11-11 — Phase 10 observability, reliability and SRE proposal

### Changes in this update

- Recorded approval to proceed from Phase 9 on its security architecture baseline, including production deny-by-default SSH egress.
- Added observability architecture, current telemetry assessment, metrics catalog, logging/tracing conventions, health/readiness model, proposed SLOs, failure behavior, shutdown/drain sequence, backup/recovery procedures, operational requirements, and ADRs 042–046. No source code, dashboards, alerts, telemetry instruments, or operational procedures were implemented.

### Validation

- `git diff --check` and documentation whitespace checks passed. No tests, benchmarks, restore exercises, or security checks were run because this update is documentation only.

## 2026-11-11 — Phase 9 security architecture review

### Changes in this update

- Recorded approval to proceed from Phase 8 on its proposed API, CLI, and application interaction baseline.
- Added the privileged-control-plane threat model, trust boundaries, authentication and resource authorization requirements, secret/key handling, SSH and egress controls, API and configuration protections, audit model, attack scenarios, risk priorities, and security acceptance criteria. Added ADRs 036–041. No source code, runtime security controls, or tests changed.
- Challenged the earlier private-network-allowed default: production SSH egress should deny by default and require explicit destination and port policy plus independent network enforcement. Existing Phase 6 choices (shared SQLite/PostgreSQL database, global configuration, database-backed encrypted secrets, API/CLI management) remain intact.

### Validation

- `git diff --check` and documentation whitespace checks passed. No tests, penetration tests, or implementation checks were run because this update is documentation only.

## 2026-11-11 — Phase 8 API, CLI and application interaction proposal

### Changes in this update

- Recorded approval to proceed from Phase 7 on the recommended Host connector and execution defaults.
- Added API/runtime boundaries, endpoint inventory, resource and Operation lifecycle semantics, configuration/secret interfaces, validation/error/pagination contracts, authorization, CLI hierarchy and exit codes, interaction diagrams, and four draft ADRs. No HTTP handler, CLI command, or API schema was implemented.

### Validation

- `git diff --check` and whitespace checks of the new design documents passed. No tests or implementation checks were run because this update contains documentation only.

## 2026-11-11 — Phase 7 host access and execution architecture proposal

### Changes in this update

- Recorded approval to proceed from Phase 6 on the confirmed configuration/secrets constraints and recommended defaults.
- Added capability-oriented Host connector boundaries, Go SSH lifecycle and trust model, Secret Store resolution, bounded connections and command execution, network restrictions, Agent integration boundary, failure taxonomy, current implementation assessment, and four ADRs. These defaults were accepted when Phase 8 was authorized. No implementation or package changes were made.

### Validation

- `git diff --check` and whitespace checks of the new design documents passed. No tests or implementation checks were run because this update contains documentation only.

## 2026-11-11 — Phase 6 configuration and secrets management proposal

### Changes in this update

- Recorded approval to proceed from Phase 5 on its recommended persistence defaults.
- Added bootstrap/runtime configuration ownership, revision and snapshot propagation, hot-reload classifications, a database-backed envelope-encrypted Secret Store, API/CLI contracts, failure/security handling, Go package boundaries, and five ADRs. The user-confirmed global scope, shared database, external key, event-plus-poll propagation, and API/CLI constraints are preserved. These constraints and recommended defaults were accepted when Phase 7 was authorized. No source code, runtime config subsystem, or migration changed.

### Validation

- `git diff --check` and whitespace checks of the new design documents passed. No tests or schema validation were run because this update contains documentation only.

## 2026-11-11 — Phase 5 persistence and data architecture proposal

### Changes in this update

- Recorded approval to proceed from Phase 4 on its recommended event defaults, including the transactional outbox, durable consumer deduplication where needed, and deferral of NATS/Kafka until justified. Phase 5’s recommended persistence defaults were accepted when Phase 6 was authorized.
- Added the persistence boundaries, logical schema, transaction and concurrency contracts, migration/startup strategy, SQLite/PostgreSQL comparison, recovery/backup guidance, current-state observations, and four draft ADRs. No source code, package layout, repository implementation, or migration changed.

### Validation

- `git diff --check` passed. No tests or schema validation were run because this update contains documentation only.

## 2026-11-11 — Phase 4 event-driven architecture proposal

### Changes in this update

- Recorded approval to proceed from Phase 3 on its recommended initial topology, resync interval, and bounded Host worker count.
- Added the event taxonomy, envelope/versioning contract, transactional outbox and consumer strategy, delivery guarantees, retry/retention policy, database behavior, and future broker criteria. Added three ADRs, including deferral of NATS adoption. These defaults were approved when Phase 5 was authorized. No code or package layout changed.

### Validation

- Not run: this documentation-only messaging proposal was not checked with automated tooling.

## 2026-11-11 — Phase 3 hybrid control loop proposal

### Changes in this update

- Recorded approval to proceed from Phase 2 on the recommended domain baseline.
- Added a level-triggered, edge-driven controller manager design covering resource-key workqueues, deduplication, bounded workers, retries, recovery, resynchronization, shutdown, replica coordination, failure handling, metrics, and Kubernetes pattern comparison. Added three ADRs. These defaults are approved design assumptions, not implementation. No code or package layout changed.

### Validation

- Not run: this documentation-only controller proposal was not checked with automated tooling.

## 2026-11-11 — Phase 2 domain model proposal

### Changes in this update

- Recorded approval to proceed from Phase 1 on its recommended modular-monolith baseline; the Phase 1 defaults remain the working assumptions for this design.
- Added a domain/resource lifecycle model for Host, Operation, conditions, generations, revisions, concurrency, deletion, and domain events, plus four ADRs. These are approved design decisions, not implementation changes.

### Validation

- Not run: this documentation-only domain proposal was not checked with automated tooling.

## 2026-11-11 — Phase 1 target architecture proposal

### Changes in this update

- Added a proposed target architecture covering component ownership, runtime composition, deployment modes, package boundaries, dependency direction, and a distributed evolution path.
- Added ADRs for modular-monolith boundaries, Control Manager and operation-worker ownership, persistence/messaging, and configuration/secrets. These Phase 1 decisions were accepted when approval to proceed to Phase 2 was given; no implementation or package reorganization was performed.

### Validation

- Not run: this documentation-only architecture proposal was not checked with automated tooling.

## 2026-10-29 — Command execution foundation: structured, pinned, audited runs

### Changes in this update

- New permission `runs:execute` (owners and operators; readers cannot start or cancel runs). Execution is disabled by default: `MACHINARCHY_EXECUTION_ENABLED` and a required `MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS` list (`*` must be explicit; enabling without a list stops startup).
- A command is an argument list (`domain.ValidateArgv`, `QuoteArgv`): the program must be a plain name or path, arguments are bounded and free of control characters, and every element is single-quoted when sent, so the remote shell sees one word per argument. There is no shell string.
- `POST /api/v1/runs` validates policy and shape before touching the inventory, resolves the target rule once (at most 200 hosts), pins it as host IDs, optionally verifies a preview's `targetsHash` (409 with the new hash if the hosts differ), supports `dryRun`, and returns 202 with the run. Previews now include `targetsHash`.
- `GET /api/v1/runs`, `GET /api/v1/runs/{id}`, `POST /api/v1/runs/{id}/cancel`. Arguments and per-host output are returned only to callers with `runs:execute`.
- Migration 6 (`runs`, `run_hosts`); the arguments are stored encrypted with the installation key; run-store methods write `run.created`, `run.cancel_requested`, `run.finished`, and `run.interrupted` audit events transactionally (arguments and output never included).
- `service.RunManager`: background executor with a per-run worker pool, per-host timeouts, SSH capacity waiting, sanitized and truncated output (terminal escapes and control characters removed, 64 KiB per host), exit-code reporting (`sshclient.ExitStatus`), refusal to contact a host whose address or port changed since submission, heartbeats, cancellation through the heartbeat, recovery of abandoned runs at startup and periodically, a limit on concurrently executing runs, and orderly shutdown (runs in flight are interrupted and recorded before the database closes). Commands are never retried.
- Removed the unwired fleet-execution placeholder and its result types.
- Tests: argv validation and quoting (including a POSIX-style round-trip of hostile arguments), execution policy, targets hash, status aggregation, output sanitization; run service behavior with in-memory fakes (policy before inventory, validation, dry run, preview binding, results and attribution, mixed outcomes and timeouts, concurrency bound, cancellation, shutdown, moved or deleted hosts, active-run limit, SSH capacity queueing, redaction, authorization, recovery); real-SSH-server runs (quoting reaches the remote shell intact, exit codes, wrong host key never sees credentials or the command, timeouts, forbidden addresses, twelve hosts); store contract tests on SQLite and PostgreSQL (lifecycle, encryption at rest, listing, recovery, audit contents); handler guards and error mapping; configuration parsing.
- Docs: new command-execution section in the security assessment, ADR 0004, architecture, ROADMAP, usage guide (preview, run, watch, cancel), operations guide, README, and `.env.example`.

### Known limitations

- No CLI `exec` command, scripts, file transfer, approval step, agent execution, submission idempotency keys, or retention and export of output. Output is stored unencrypted. Runs execute in the API process, so a crash interrupts them (the next recovery sweep records it). The program allow list cannot judge arguments; do not allow interpreters or `ssh`.
- Swagger files were not updated for the run endpoints; run `make api-docs`.

### Validation

- Not run: Go and Docker were unavailable. Static checks only. Run `gofmt -w`, `make vet test`, and `make test-postgres`. The most timing-sensitive tests are the cancellation, shutdown, recovery, and real-SSH timeout cases; watch them under `-race`.

## 2026-10-29 — Append-only, hash-chained audit trail

### Changes in this update

- Added migration 5 (`audit_events`) for SQLite and PostgreSQL: one row per audited change with actor (user, username, API token, request ID, entry point), action, target, outcome, a small set of non-secret details, and the previous and own SHA-256 hash. Triggers abort UPDATE and DELETE.
- The stores now write the event in the same transaction as the change: account creation (self-registration is attributed to the new account, bootstrap to `bootstrap`), member role changes (not when the role is unchanged), host create, update, and delete, label patches, and API token create and revoke. Failed or no-op operations write nothing. `DeleteHost`, `CreateAPIToken`, `RevokeAPIToken`, and `UpdateWorkspaceMemberRole` are now transactional so they can read what they record and write it atomically.
- Events of a workspace form a hash chain (length-prefixed fields plus the exact timestamp text). Appends are serialized per workspace (single SQLite connection; transaction-scoped advisory lock in PostgreSQL) so the chain cannot fork. `domain.AuditChainVerifier` walks it and reports the first modified, removed, or reordered event.
- New `AuditActor` middleware attaches the authenticated principal and request ID to the request context after authentication; stores read it with `domain.AuditActorFrom`.
- New owner-only endpoints (new `audit:read` permission; human sessions only, API tokens refused): `GET /api/v1/audit/events` (newest first; `action`, `before_id`, `limit` up to 500) and `GET /api/v1/audit/verify` (valid flag, event count, head hash, first invalid event and reason).
- Tests: hash coverage of every field, unambiguous encoding, detail sanitization, filter normalization, actor context, and the verifier (intact, modified, removed, reordered, forged-with-recomputed-hash, truncated, empty); store contract cases on SQLite and PostgreSQL for the full trail (every audited action, actors, request IDs, details, no secrets in any event, failures leaving nothing, paging and filtering, workspace isolation), append-only enforcement, tamper detection by modification and by removal (triggers disabled to simulate a privileged attacker), and concurrent appends keeping one valid chain; service permission matrix; handler guards and error mapping; actor middleware; bootstrap attribution.
- Docs: new audit sections in the security assessment, architecture, ADR 0003, ROADMAP, and an upgrade note in the operations guide (including recording the head hash outside the database).

### Known limitations

- Denied requests, failed logins, reads, bulk-import summaries, and automatic host status changes are not recorded. No retention, archival, or export. A database administrator can disable the triggers and rewrite the chain; removal of the newest events is only detectable by comparing a head hash recorded elsewhere. New mutating store methods must write an event themselves.
- Swagger files were not updated for the two audit endpoints; run `make api-docs` (the handler annotations are in place).

### Validation

- Not run: Go and Docker were unavailable. Static checks only (identifier resolution, interface and fake signatures, call arity, unused variables and imports, printf formats, missing imports). Run `gofmt -w`, `make vet test`, and `make test-postgres`; the PostgreSQL triggers, advisory lock, and `ALTER TABLE ... DISABLE TRIGGER` in the tamper tests are the most likely places to need adjustment.

## 2026-10-29 — Verification pass (static review without a Go toolchain)

### Problems found and fixed

- Two test fakes (`targetFakeEnvs`, `listFakeEnvs`) implemented `ListEnvironments` with the wrong return type (`[]domain.Environment` instead of `[]*domain.Environment`), which would not compile.
- `internal/transport/http/v1/router.go` had an unsorted import group (gofmt reorders imports, so the CI formatting check would have failed), and `pkg/netpolicy/policy.go` ended with extra blank lines.
- CORS did not allow `PATCH`, so browser clients could not call `PATCH /api/v1/hosts/{id}/labels` (preflight would be refused). Added `PATCH` and a preflight regression test (`middleware/cors_test.go`).
- The embedded OpenAPI spec (`docs/swagger.json`, served at runtime) lacked the members, bulk registration, fleet preview, and label patch endpoints, the `selector` query parameter, and the 409 responses. Added them by hand and regenerated `swagger.yaml` from the same data; every `$ref` resolves. Run `make api-docs` when the Swaggo CLI is available so the generator becomes the source of truth again (the handler annotations are in place).
- Stale documentation: roadmap, architecture, and usage docs still described a private workspace per account. Corrected them, added ADR 0003 (shared workspace, bootstrap owner, owner-managed roles, last-owner protection, pre-flight migrations) and marked the superseded parts of ADR 0002, and added an "Upgrading" section to `docs/operations.md` covering the first-owner setting, the duplicate-host migration check, the SSH target policy, and label rules.

### Checks performed (static only)

- Qualified identifiers resolve to real declarations across all module packages; no duplicate top-level declarations; struct-literal field names exist; store and service interfaces are satisfied by both stores and by every fake, and fakes that embed an interface override its methods with matching signatures; call arity for module functions; every method called on the store interfaces exists; field access through `SSH`/`AuthType` chains; capitalized and lowercase unqualified identifiers resolve; no unused imports or unused variables (scope-aware); import groups sorted; indentation and end-of-file newlines; 923 printf-style calls have matching verb and argument counts and `%w` appears only in `Errorf`; no non-constant format strings; the shell script and workflow YAML parse; the OpenAPI JSON parses and all references resolve; environment variable names agree across code, `.env.example`, and docs. The checkers were validated by injecting known errors into a scratch copy and confirming each was reported.
- Assertions in the integration tests were compared against the store and client implementations (not-found and conflict error types, status guards, token semantics, DSN handling for the PostgreSQL schema isolation, literal status/connection values in raw INSERTs, column widths).

### Not verified

- Nothing was compiled, vetted, formatted, or executed: Go and Docker were unavailable. Heuristic checks cannot find type errors in expressions, missing returns, or gofmt alignment differences (column alignment of struct and map literals and comments); expect `gofmt -w` to touch the new files. Run `make fmt`, then `make vet test` and `make test-postgres` before merging.

## 2026-10-29 — Fleet targeting: labels, selectors, include/exclude rules, and target preview

### Changes in this update

- Labels are now validated: keys of 1-63 characters from letters, digits, `.`, `_`, `-`, `/` (starting and ending alphanumeric), values up to 63 characters (may be empty), at most 50 labels per host, and the built-in field names `id`, `name`, `hostname`, `address`, `status`, `environment`, and `connection` are reserved. Validation applies in `Host.SSHValidate` and at the API boundary for create, update, and each bulk record. Existing stored labels are not rewritten.
- Replaced the old `domain.HostSelector` (which matched every host when empty) with a parsed `domain.Selector`: comma-separated AND requirements `key=value`, `key!=value`, `key in (a,b)`, `key notin (a,b)`, `key`, and `!key`, with `*` and `?` wildcards, case-insensitive built-in fields (`name`, `hostname`, `address`, `status`, `connection`, `environment`, `id`), case-sensitive labels, and caps on length (2048), requirements (20), set size (50), and value length. There are no regular expressions; wildcard matching is non-backtracking. An empty or malformed selector is a parse error.
- Added `domain.TargetRule` and `domain.ResolveTargets`: a selector or an include list or an explicit `all`, minus an exclude list that always wins; entries are host IDs or names; unknown include/exclude entries are reported; results are sorted deterministically. A rule with nothing to select, `all` combined with a selector or include list, oversized lists, and blank entries are rejected.
- Added `POST /api/v1/fleet/targets/preview` (inventory read permission): returns the exact total, up to 500 credential-free host views, the hosts removed by the exclude list, and unknown entries. Nothing is contacted.
- Added `GET /api/v1/hosts?selector=...` filtering (an empty or invalid selector returns 400, never everything).
- Added `PATCH /api/v1/hosts/{id}/labels` (`{"set": {...}, "remove": [...]}`) backed by the new `HostStore.PatchHostLabels`, which merges atomically (a single-connection transaction in SQLite, `SELECT ... FOR UPDATE` in PostgreSQL), leaves credentials and connection settings untouched, enforces the label limit on the merged result, and is workspace-scoped.
- The unwired fleet placeholder now takes a `TargetRule`, resolves it with the shared resolver, and still reports `ErrExecutionNotImplemented`; `NewFleetService` also takes the environment store.
- Tests: selector parsing (accepted and rejected forms), matching semantics, wildcard matching (including a pathological pattern), rule resolution (selector/include/exclude/all, IDs vs names, unknown entries, determinism, never-default-to-all), label validation and patch rules, target service (workspace scoping, authorization, no credentials in output, truncation), fleet and host handler behavior, and store contract cases for label patches (merge, remove, limits, isolation, concurrent patches) on SQLite and PostgreSQL.
- Docs: ROADMAP.md (Phase 4 status), architecture.md, SECURITY.md (new fleet-targeting section).

### Known limitations

- No execution yet; selectors are evaluated at request time, so execution must re-resolve or pin the previewed host IDs. No OR or grouping in selectors. No bulk relabeling by selector. Label changes are not audited. Swagger files were not regenerated; run `make api-docs`.
- Existing databases may hold labels that no longer satisfy the new rules; they keep working for reads and selectors and can be removed with a patch, but a full host update (`PUT`) that resends them is rejected until they are fixed.

### Validation

- Not run: Go was unavailable in the authoring environment, so nothing was compiled, vetted, formatted, or tested. Run `make fmt vet test` and `make test-postgres` before merging.

## 2026-10-28 — SSH integration tests against an in-process server

### Changes in this update

- Added `internal/testutil/sshtest`, a loopback-only SSH server for tests: generated ed25519 host key, password and public-key authentication, `exec` requests with configurable output and exit status, counters (accepted and open connections, credential attempts, execs), and two deliberately broken modes (accepts TCP but never answers; answers with HTTP instead of SSH).
- Added `pkg/sshclient/client_integration_test.go` covering the real client: success with a pinned key; mismatched and missing fingerprints (the server's actual key is reported and, crucially, no credential is ever sent to the unverified host); wrong password, wrong user, and a server that offers no password auth; unencrypted and passphrase-protected key auth, a wrong passphrase failing before any connection, and an untrusted key; connection refused; a hung host honoring the deadline; cancellation during the handshake; a non-SSH service; connection release after 20 sequential and 8 concurrent connections; command output, non-zero exit status, the 1 MiB output cap, no command execution on a host-key mismatch, blank-command rejection, and a deadline stopping a running command.
- Added `internal/service/host_ssh_integration_test.go`: `RegisterHost` and bulk registration against real servers (success stored as active; wrong key, wrong password, refused, and hung hosts stored nothing and were isolated from each other; the default policy never dials loopback).
- Fix found while writing the tests: when the handshake read timed out a moment before the context reported its deadline, `pkg/sshclient` returned an opaque "negotiate SSH connection" error. It now returns `context.DeadlineExceeded` when the context deadline has passed and `domain.ErrConnectionTimeout` otherwise.
- Updated `docs/ROADMAP.md`.

### Known limitations

- The new tests have not been run. Timing-based cases (hung host, deadline during a command) use generous bounds but should be watched for flakiness under `-race` on slow CI runners.
- The server does not implement shells, ptys, port forwarding, or SFTP.

### Validation

- Not run: Go was unavailable in the authoring environment, so nothing was compiled, vetted, formatted, or tested. Run `make fmt vet test` (and `go test -race ./pkg/sshclient/... ./internal/service/...`) before merging.

## 2026-10-28 — Store contract tests for SQLite and PostgreSQL, and CI

### Changes in this update

- Replaced the SQLite-only member and host-uniqueness tests with one shared contract suite (`internal/store/contract_test.go`) that runs every case against each available engine: signup defaults and uniqueness (including accounts without an email), member roles and last-owner protection, concurrent owner demotion, host lifecycle and workspace isolation (including credential decryption round-trip and status guards), host uniqueness and update collisions, environments, API tokens (expiry, revocation, role capping), migration idempotence, and the migration-4 pre-flight.
- SQLite always runs. PostgreSQL runs when `MACHINARCHY_TEST_POSTGRES_URL` is set; each test gets its own schema (via `search_path`) that is dropped afterwards. `MACHINARCHY_REQUIRE_POSTGRES_TESTS=1` turns a missing URL into a failure instead of a skip.
- Added `.github/workflows/ci.yml`: gofmt check, `go build`, `go vet`, and `go test -race ./...` with a PostgreSQL 16 service (PostgreSQL tests required), plus a Docker image build.
- Added `make test-postgres` and `scripts/db/test-postgres.sh` to run the suite against a throwaway Docker container, and documented both in `CONTRIBUTING.md`.
- Updated `docs/ROADMAP.md`, `docs/SECURITY.md`, and `README.md` to say the PostgreSQL suite exists but has not yet been observed passing.

### Known limitations

- Not run: the PostgreSQL half of the suite has never been executed, so it may expose real PostgreSQL bugs or incorrect test assumptions; fix what it reports rather than loosening tests.
- CI does not run `golangci-lint` (no configuration exists in the repository) and does not regenerate Swagger files.
- Email uniqueness is case-insensitive in SQLite but case-sensitive in PostgreSQL; the suite does not assert either, so confirm the service normalizes emails before relying on it.

### Validation

- Not run: Go and Docker were unavailable in the authoring environment, so nothing was compiled, vetted, formatted, or tested. Run `make fmt vet test` and `make test-postgres` (or push and let CI run) before merging.

## 2026-10-28 — Host uniqueness enforced by the database

### Changes in this update

- Added migration `000004_host_uniqueness` for SQLite and PostgreSQL: unique indexes on `(workspace_id, name)` (case-insensitive) and `(workspace_id, ip_address, port)` (case-insensitive address). The previous schema had no uniqueness constraint, so duplicate detection in bulk import was a read-then-write check that concurrent requests could beat.
- Added a migrator pre-flight hook (`internal/store/preflight.go`). Before applying migration 4 it scans for existing conflicts and, if any exist, refuses to start with a message listing each workspace, the conflicting name or address:port, and the host IDs. Nothing is renamed, merged, or deleted automatically; resolve the duplicates and restart. A fresh database or one without duplicates migrates normally.
- Stores now map unique violations on create and update to the new `domain.ErrHostAlreadyExists`. `POST /api/v1/hosts` and `PUT /api/v1/hosts/{id}` return 409 Conflict; bulk registration reports a record that loses a race as `duplicate` (with no database error text) and leaves the others unaffected.
- Tests: database-enforced duplicates (name, address:port, case, per-workspace independence, no partial rows), update collisions and self-update, the pre-flight conflict report and recovery after resolving duplicates, bulk insert-time duplicates, and handler status mapping.
- Updated `docs/ROADMAP.md` and `docs/architecture.md`.

### Upgrade note

- Databases that already contain two hosts with the same name (ignoring ASCII case) or the same address:port in one workspace will fail to start until the duplicates are renamed or deleted. The error lists the host IDs.
- Case-insensitivity is ASCII-only in SQLite; the application-level duplicate check folds Unicode case, so it can be slightly stricter than the SQLite index.

### Known limitations

- The migration pre-flight and PostgreSQL indexes have no PostgreSQL integration test. Host deletion is unaffected.

### Validation

- Not run: Go was unavailable in the authoring environment, so nothing was compiled, vetted, formatted, or tested. Run `make fmt vet test` (ideally with `-race`) before merging.

## 2026-10-28 — Owner-only member role administration

### Changes in this update

- Added `GET /api/v1/members` and `PUT /api/v1/members/{id}/role` (body `{"role": "owner|operator|reader"}`). Both require a human owner session (new `members:manage` permission plus the existing human-session guard, repeated in `service.MemberService`), so API tokens cannot use them. The workspace comes from the authenticated principal.
- `UserStore.UpdateWorkspaceMemberRole` now refuses to demote the last owner with the new `domain.ErrLastOwner`, atomically with the update: one guarded statement in SQLite, and a transaction that locks owner rows in PostgreSQL. Changing a role within a workspace the member does not belong to returns `ErrUserNotFound`.
- Added `UserStore.ListWorkspaceMembers` (bounded to 1000, ordered by user ID) for both engines.
- Role changes are written to the structured log as `audit` events (actor, target, previous and new role); unchanged roles are a no-op.
- Tests: member service permission matrix and behavior, handler error mapping and route guards (operator, reader, API token), SQLite listing, last-owner protection, cross-workspace refusal, and a concurrent-demotion test.
- Docs: SECURITY.md (new member-administration section and corrected workspace statements left stale by the single-workspace change), ROADMAP.md, architecture.md, and README.md.

### Known limitations

- No invitations, member removal, or workspace switching. Audit records are log-only. No confirmation or step-up check when promoting an owner. The PostgreSQL implementation has no integration test. Swagger files were not regenerated; run `make api-docs`.

### Validation

- Not run: Go was unavailable in the authoring environment, so nothing was compiled, vetted, formatted, or tested. Run `make fmt vet test` (ideally with `-race`) before merging.

## 2026-10-28 — SSH target address policy and DNS-rebinding-safe dialing

### Changes in this update

- Added `pkg/netpolicy`: a destination policy (always-denied unspecified/multicast/broadcast/zoned/cloud-metadata addresses; denied-by-default loopback and link-local; configurable private ranges; explicit allow and deny CIDRs) and a `DialContext` that resolves a hostname once, requires every answer to be permitted, and dials the validated IP.
- `pkg/sshclient` now dials through the policy; with no dialer supplied it uses `netpolicy.Default()`, so the policy cannot be skipped. Policy denials surface as `domain.ErrTargetNotAllowed`.
- Host registration (single and bulk) rejects forbidden literal IPs before spending SSH capacity; the host and metrics services accept `service.WithTargetPolicy`, wired from configuration in the API runtime. Single and bulk responses report a fixed, non-revealing denial message.
- New settings: `MACHINARCHY_SSH_ALLOW_PRIVATE` (default true), `MACHINARCHY_SSH_ALLOW_LOOPBACK` (default false), `MACHINARCHY_SSH_ALLOWED_CIDRS`, `MACHINARCHY_SSH_DENIED_CIDRS`.
- Behavior change: loopback and link-local targets are now refused by default. Development setups that register hosts on 127.0.0.1 must set `MACHINARCHY_SSH_ALLOW_LOOPBACK=true`.
- Updated `.env.example`, `docs/SECURITY.md`, `docs/architecture.md`, and `docs/ROADMAP.md`.

### Known limitations

- Not a substitute for network-layer egress controls; no port restrictions; `PUT /api/v1/hosts/{id}` does not re-check the address until the next dial.

### Validation

- Not run: Go was unavailable in the authoring environment, so nothing was compiled, vetted, formatted, or tested. Run `make fmt vet test` (ideally with `-race`) before merging.

## 2026-10-28 — Single shared workspace, bootstrap owner, and hardened bulk host registration

### Changes in this update

- Replaced the per-signup workspace logic with one shared workspace: `CreateUser` (SQLite and PostgreSQL) now inserts the user and a `reader` membership in `domain.DefaultWorkspaceID` and creates no workspace rows. This also fixes the PostgreSQL path that stored the `owner` role while returning `reader`.
- Removed the hardcoded `admin`/default-password seeding and the user-label table/queries. The first owner is now created only from `MACHINARCHY_BOOTSTRAP_ADMIN_*` configuration via `service.BootstrapOwner`, only while the workspace has no owner, with an explicit error if the username already exists as a non-owner. A startup warning is logged when no owner exists.
- Added `UserStore.UpdateWorkspaceMemberRole` and `CountWorkspaceOwners` for both engines. No migration changes: the earlier in-place edit of SQLite migration `000002` was reverted.
- Reworked `POST /api/v1/hosts/bulk`: it now accepts `Payload` records (credentials and fingerprint can be supplied), sets the workspace from the authenticated principal, validates environments per record, supports `validate_only`, detects duplicates (name or address:port, in the inventory and in the batch), uses a bounded worker pool, preserves request order, reports every record, and returns sanitized errors.
- Made the unwired fleet placeholder safe: it now reports `ErrExecutionNotImplemented` instead of success, takes the caller's workspace, and no longer records the command in trace attributes.
- Restored the workspace-isolation and API-token integration test (adapted to a second workspace created directly) and added tests for bulk registration, bootstrap owner, shared-workspace signups, and bootstrap config.
- Updated `.env.example` (bootstrap variables and `MACHINARCHY_BROKER_URL`), `docs/architecture.md`, and `docs/ROADMAP.md`.

### Known limitations

- Existing databases keep their per-account workspaces; only new signups join workspace 1. There is still no API to promote members.
- Duplicate detection is read-then-write; the schema has no uniqueness constraint for hosts.
- `docs/swagger.json` and `docs/swagger.yaml` were not regenerated; run `make api-docs`.

### Validation

- Not run: Go was unavailable in the authoring environment, so nothing was compiled, vetted, formatted, or tested. Run `gofmt`/`make fmt`, `make vet`, `make test`, and `make api-docs` before merging.

## 2026-10-27 — Roadmap: build artifact checksums

### Changes in this update

- Added planned SHA-256 checksum generation after successful Go binary builds, with unambiguous artifact names and consumer verification instructions as acceptance criteria.

### Validation

- `git diff --check` — passed.
- No tests run; this update changes roadmap documentation only.

## 2026-10-27 — Roadmap: shared installation RBAC and future workspaces

### Changes in this update

- Recorded the near-term direction of one shared tenant per installation, with environments for grouping and installation-wide reader, operator/writer, and owner/admin roles.
- Kept the currently shipped private-workspace-per-account behavior clearly marked as current, and added a planned follow-up for trusted account provisioning, role assignment, and an explicit migration that never silently merges existing workspaces.
- Preserved organization workspaces, membership management, and possible environment-level access policies as a later multi-tenant feature.

### Validation

- `git diff --check` — passed.
- No tests run; this update changes roadmap documentation only.

## 2026-10-26 — Git hook and setup script alignment

### Changes in this update

- Updated `scripts/dev/setup-local.sh` to match Machinarchy: require Go 1.27+, create `.env` securely from the repository template, and configure the checked-in hooks. Removed unrelated frontend/assets setup and automatic `go mod tidy`/dependency download behavior.
- Made setup preserve an existing non-default `core.hooksPath` by stopping for review instead of silently replacing it.
- Updated the commit-message hook to validate conventional breaking-change syntax and reject invalid invocation; refreshed the Git-hook documentation to reference current paths and behavior.

### Validation

- `bash -n scripts/dev/setup-local.sh .githooks/pre-commit .githooks/commit-msg` — passed.
- `git diff --check` — passed.
- `shellcheck` — not run; executable is not installed.
- Setup and pre-commit hooks were not executed; setup changes clone-local Git configuration and creates `.env`, while pre-commit runs the repository test suite.

## 2026-10-26 — Workspace and API-token use-case examples

### Changes in this update

- Expanded the use-case and development examples with workspace limitations, owner-managed API-token issuance, reader/operator guidance, token lifecycle and CLI credential use.
- Marked all `Principal` fields as excluded from JSON serialization and added a regression test to prevent accidental disclosure of request identity metadata.
- Reviewed the new authorization and workspace-related structs: API-token hashes and workspace ownership fields are excluded from JSON; issued tokens expose plaintext only in the one-time create response. No other serialization changes were needed.

### Validation

- `gofmt` — run on changed Go files.
- Focused `go test` for domain, middleware, API-token service, token, host, and environment packages — passed.
- `git diff --check` — passed.
- Full repository tests, benchmarks, race detection, and lint — not run.

## 2026-10-26 — Workspace RBAC and scoped API tokens

### Changes in this update

- Added workspace ownership and owner/operator/reader permission contracts. JWT requests reload current membership; API-token requests resolve a workspace-bound identity whose effective role cannot exceed its current membership.
- Added migration 000003 for SQLite and PostgreSQL. Legacy hosts, environments, jobs, and metrics history move to workspace 1; the earliest existing account owns it, and later accounts receive empty workspaces. Environment-name uniqueness is now workspace-local.
- Scoped host, environment, job, and metrics-history storage and API paths. Host-to-environment and job-to-host relationships are checked within the caller's workspace.
- Added API token create/list/revoke endpoints. Tokens are high-entropy bearer secrets, returned once, stored as SHA-256 hashes, default to 30 days, cap at 365 days, and are checked for membership, expiry, and revocation on each request. Token administration requires a human owner session.
- Updated the roadmap, security and architecture documentation, README, ADR 0002, and generated Swagger/Scalar contract with role semantics, token usage, legacy migration behavior, and remaining member-management limitations.
- Added role tests, middleware permission/bearer tests, and SQLite fresh-install plus legacy-upgrade isolation tests.

### Validation

- `gofmt` — run on changed Go files.
- `make api-docs` — passed.
- `go test ./...` — passed, including SQLite migration and workspace-isolation tests.
- `go vet ./...` — passed.
- `git diff --check` — passed after the final documentation update.
- PostgreSQL integration tests, benchmarks, race detection, and `golangci-lint` — not run. No PostgreSQL test server was configured.

## 2026-10-26 — Security baseline and production signup guard

### Changes in this update

- Added the authoritative product roadmap, a threat assessment, and an architecture decision record based on the inspected repository and official Salt, Ansible, and Terraform references.
- Added `MACHINARCHY_SIGNUP_ENABLED`; it defaults on in development and off in production. The signup handler returns HTTP 403 when disabled. Documented that this limits account creation but does not provide resource-level authorization.
- Regenerated the OpenAPI contract to include the signup-disabled response.
- Replaced the obsolete history handler test that imported a removed metrics package with table-driven tests using the current metrics service boundary, unblocking repository-wide tests.
- Recorded the next security milestone: workspace membership and authorization enforced across inventory, job, and history paths, with a deterministic migration plan for existing rows.

### Validation

- `gofmt` — run on changed Go files.
- `make api-docs` — passed.
- `go test ./...` — passed.
- `go vet ./...` — passed.
- `git diff --check` — passed after the final documentation update.
- `golangci-lint` — not run; executable is not installed.
- No benchmark, database integration, or end-to-end authorization/security test was run.

## 2026-10-26 — Initialize project change log

### Repository baseline at `f3bb16e`

The initial tracked project snapshot includes:

- Go API, control-manager, combined monolith, and Machinarchy CLI entry points.
- Echo HTTP API, authentication, environment and host management, SSH host registration with expected host-key verification, and SQLite/PostgreSQL storage adapters.
- NATS JetStream event plumbing, health and metrics endpoints, OpenTelemetry setup, and structured server logging.
- CLI context configuration and host listing. The CLI does not currently register hosts or submit arbitrary commands.
- Job read endpoints and an agent placeholder; there is no public job-submission or arbitrary command-execution endpoint.
- README, operations and architecture notes, CLI guides, use-case examples, and the Scalar-rendered OpenAPI contract.

This section records the existing baseline; it does not claim these capabilities were added by the changelog update.

### Changes in this update

- Added `ChangeLogAI.md` and this initial baseline entry.
- Added repository instructions and a contributor workflow requirement to update this log with every future project change.

### Validation

- `git diff --check` — passed.
- No tests or build checks were run; this update changes documentation and repository instructions only.
