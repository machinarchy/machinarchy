# ADR-101: Stay at 0.x after stage J, and state what 0.x promises

**Status:** Accepted 2026-12-15 (owner)
**Date:** 2026-12-15
**Amended by:** [ADR-126](ADR-126-one-form-for-all-api-routes.md) (proposed 2026-12-25, not in force): §2: a route that goes away is announced at least 90 days before
**Decides:** `docs/product/product-vision.md` D13 (what does the stage J exit mean for versioning?): stay at 0.x, do not tag 1.0
**Builds on:** ADR-052, ADR-055, ADR-099, ADR-100

## Context

- Stages A–H are released (latest v0.38.4) and stage J (production readiness) has its documentation, decision, release-gate, real-Host and scale work done or in review.
- Breaking changes already ship in minor releases and are named as `feat!` in `CHANGELOG.md` and in `docs/operator/upgrade-notes.md` (for example 0.38.0, 0.38.3, ADR-099, ADR-100).
- ADR-052 (expand-contract upgrades) is Deferred: schema is a frozen baseline plus numbered migrations (ADR-055), with no rolling-upgrade promise.
- Stage I (ecosystem) is demand-driven backlog and the configuration-management direction (ADR-067) still adds item types (E6+).

## Decision

### 1. No 1.0 at the stage J exit

Releases stay `0.MINOR.PATCH`. Passing the stage J exit checks does not change the version scheme.

### 2. What 0.x promises

- **Breaking changes** (API, CLI output, agent protocol, configuration, upgrade behaviour) may ship in a minor release, never in a patch release. Each is a `feat!` commit, appears under BREAKING CHANGES in `CHANGELOG.md`, and has a row in `docs/operator/upgrade-notes.md` saying who is affected and what to do.
- **Upgrades** are forward-only. A database from 0.2.7 or later is migrated by the numbered migrations; there is no downgrade and no rolling-upgrade window (ADR-052 stays Deferred).
- **Agents**: the controller supports agents from the minimum version named in `docs/operator/runbook.md` (`agent_version_unsupported`); raising that minimum is a breaking change.
- **Patch releases** carry fixes only.

### 3. When to revisit

Decide 1.0 in a new ADR when the owner chooses to promise API, CLI output and protocol stability across minors. That ADR must also bring ADR-052 out of Deferred (expand-contract upgrades and a tested compatibility window), because a 1.0 promise without them is not keepable.

## Consequences

- Users read the upgrade notes before every minor upgrade; patch upgrades are safe to apply without them.
- No compatibility test suite across releases is added by this ADR. Since 2026-12-24 (roadmap 147.4) CI compares the API description with the last release: a pull request that removes a route, parameter, field or status code must say so with `!` in its title.
- Plan item 90.4 is settled; stage J needs no versioning work to exit.

## Alternatives considered

- Tag 1.0 at the stage J exit: rejected because ADR-052 is Deferred and breaking changes (E6+, stage I) are still expected.
