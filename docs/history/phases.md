# Phases, pull requests and releases

A frozen map from the numbered phases and stages that ADRs and `ChangeLogAI.md` mention to the pull request that merged them and the release that first carried them. Built from `git log` and `CHANGELOG.md` on 2026-12-11; it is not updated afterwards. Phases 2–18 predate the first release and are in `ChangeLogAI.md`. Stage letters follow [the product vision](../product/product-vision.md).

A release is the first one that contains the pull request; Release Please opens its own pull request after each merge.

| Phase or stage | What | Pull request | Release |
|---|---|---|---|
| Initial | First release | #1 | 0.0.1 |
| 19–23 (A) | Verify the foundation: audit anchoring, run approval, credential rotation | #30 | 0.1.0 |
| 19–23 (A) | Requeue a replaced stream's command | #32 | 0.1.1 |
| 19–23 (A) | Schema baseline, security gaps | #36 | 0.1.2 |
| 25 (B) | Agent-host facts | #38 | 0.1.3 |
| 25.6 (B) | Agent-host disks and interfaces | #41 | 0.1.4 |
| 26 (B) | Target hosts by facts | #44 | 0.2.0 |
| 27 (B) | Agent client certificates, binding epochs, capability approval | #47 | 0.2.1 |
| 28 (B) | SSH client cancellation | #49 | 0.2.2 |
| 29 (B) | Custom facts, package inventory, one-command agent install | #51 | 0.2.3 |
| 30 (B) | Named host groups | #53 | 0.2.4 |
| 31 (B) | Idempotency keys, output masking, opt-in retry | #55 | 0.2.5 |
| 32 (B) | Scheduled runs | #57 | 0.2.6 |
| 36–37 (C) | Configuration model decisions | #62 | 0.2.7 |
| 39 (R1) | Agent types move into the domain | #64 | 0.3.0 |
| 40 (R2) | One generic reconcile engine | #65 | 0.3.0 |
| 41 (R3) | Tasks replace run and capability | #67 | 0.4.0 |
| 42 (R4) | At-most-once dispatch, dispatchers | #69 | 0.5.0 |
| 43 (R5) | Agent commands delivered from the database | #71 | 0.6.0 |
| 44 (R6) | Verified ephemeral SSH executor | #73 | 0.7.0 |
| 45 (R7) | One audit trail | #75 | 0.8.0 |
| 46 | Privileged tasks, `hosts prepare` | #81 | 0.9.0 |
| 47–51 (D) | Configurations and assignments | #84 | 0.10.0 |
| 47–51 (D) | Configuration tasks over SSH and the agent | #86 | 0.11.0 |
| 63, 66, 64 | Readability: names of the dispatcher and four packages | #90 | 0.12.0 |
| 47–51 (D) | Plans, including secret references | #91 | 0.12.0 |
| 47–51 (D) | Apply | #93 | 0.13.0 |
| 52 (E1) | Directory items | #95 | 0.14.0 |
| 53 (E2) | Package items | #97 | 0.15.0 |
| 54 (E3) | Service items | #99 | 0.16.0 |
| 55 (E4) | User and group items | #102 | 0.17.0 |
| 56 (E5) | Item dependencies | #104 | 0.18.0 |
| 68 (F1) | Drift detection | #109 | 0.19.0 |
| 69 (F2) | Enforce mode | #111 | 0.20.0 |
| 70 (F3) | Flapping, windows, suppression | #113 | 0.21.0 |
| 71 (F4) | Agent-local convergence | #115 | 0.22.0 |
| 72 (F5) | Event-triggered reconciliation | #117 | 0.23.0 |
| 58 | Process logging | #119 | 0.24.0 |
| 59 | HTTP and gateway hardening | #121 | 0.24.1 |
| 73 (G1) | Rollouts | #123 | 0.25.0 |
| 74 (G2) | Canary batches and health gates | #125 | 0.26.0 |
| 75 (G3) | Canary approval | #127 | 0.27.0 |
| 76 (G4a) | Workflows, sequential | #129 | 0.28.0 |
| 85 (G4b) | Workflows: parallel stages, compensation, API and CLI | #131 | 0.29.0 |
| 77 (H1) | Explain | #133 | 0.30.0 |
| 78 (H2) | Provenance of applied configuration | #135 | 0.31.0 |
| 79 (H3) | Detect-only Config Policies | #137 | 0.32.0 |
| 80 (H4) | Revisions from a Git commit | #139 | 0.33.0 |
| 81 (H5) | Host Relationships, impact analysis | #142 | 0.34.0 |
| 82 (H6) | Enforced Config Policies | #144 | 0.35.0 |
| 83 (H7) | Compliance baselines | #146 | 0.36.0 |
| 84 (H8) | Review evidence, promotion, rollback | #148 | 0.37.0 |
| 60–62 | Review: composition, multi-workspace prep, hygiene | #150 | no release of its own; in 0.38.0 |
| 60–62 | Workspace-scoped secrets (migration `000045`) | #151 | 0.38.0 |
| 60–62 | Bound agent rate limiters | #153 | 0.38.1 |
| 67 | Leaks and load | #155 | 0.38.2 |
| 65 | Repository layout | #157 | not released at the time of writing |

Pull requests #88 and #89 (readability, phases 63 and 66) are not separate commits on `main` and have no row.
