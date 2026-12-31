# ADR-111: A member or API token can hold a role per environment, on top of the workspace role

**Status:** Accepted 2026-12-21 (owner; drafted by Claude from the 2026-12-17 review)
**Date:** 2026-12-21
**Decides:** roadmap phase 103 (roles per environment for members and API tokens)
**Amends:** none. Accepting it adds environment scope to the role rules of earlier ADRs without changing their text; the owner accepted it on that basis, so no earlier ADR is amended.
**Amended by:** [ADR-131](ADR-131-who-may-do-what.md) (2026-12-26, not built yet): §4, the same rule for plans, applies and output
**Amended by:** [ADR-128](ADR-128-one-file-brings-everything-in.md) (2026-12-26, not built yet): §5, an API token that can only import
**Amended by:** [ADR-112](ADR-112-environment-roles-and-existing-work.md) (2026-12-22): §4, §5 and §6, existing work, limited tokens and hosts that join later
**Amended by:** [ADR-139](ADR-139-a-reader-asks-an-owner-starts.md) (2026-12-31, proposed, not accepted yet): §4, a run without the role may be asked for
**Builds on:** ADR-066, ADR-075, ADR-092, ADR-102

## Context

- A member has one role for the whole workspace: owner, operator or reader (`internal/domain/authorization.go`). An operator can therefore run on production as freely as on staging.
- An API token has its own role, capped by the creator's current membership role (`EffectiveRole`); it sees every environment.
- Hosts belong to exactly one environment (`internal/domain/environment.go`); every workspace has a `default` one.
- Seven owner-only checks now go through named permissions (`secrets:manage`, `config:manage` family, `runs:elevate`, and others) in `Role.Allows`, so a role can be asked "may you do X" in one place.

## Decision

### 1. Same three roles, no custom roles

Owner, operator and reader keep their meaning. No role is added and none can be edited, as in GitHub's base roles.

### 2. A role per environment, the higher one wins

A member keeps the workspace role as the default for every environment. An owner can add a role for one environment. The effective role in an environment is the higher of the workspace role and the environment role, as GitHub's base permission works. An environment role cannot lower a workspace role.

### 3. Workspace-wide rights stay workspace-wide

Owner status, members and invitations, secrets, access profiles, approvals and runtime settings are not environment-scoped. An environment role of owner is not offered; the highest environment role is operator.

### 4. Runs and moves need the role in every environment touched

A run that touches several environments needs the needed role in all of them. When one is missing the whole run is refused and the answer names the missing environment. Hosts are never silently skipped. Moving a host between environments needs operator rights in both.

### 5. API tokens: an allow-list of environments

- `--env staging` limits a token to that environment. `--env staging=operator --env production=reader` sets a role for each listed environment.
- A token with no `--env` sees all environments, as today.
- Unlisted environments are hidden: lists leave them out and a direct request answers as if the environment did not exist.
- Each environment's role is capped by the creator's current role there. The scope is fixed after creation; a new token changes it.
- The scope is stored by environment ID, so a rename changes nothing.
- Tokens stay owner-created and never hold the owner role.

### 6. Work that runs without a person present

Assignments, drift enforcement, schedules, rollouts and workflows act on hosts later and have no signed-in principal. The rule is checked when they are saved:

- The person saving needs operator rights in every environment the selector matches at that moment. If one is missing the save is refused and names the environment.
- Hosts that join the selector later, by label or by a move into another environment, are not re-checked against the saver. A move needs rights in both environments (§4), and whoever changes labels needs inventory write rights; the audit event of the assignment shows the saver.
- Stored work keeps running after the saver's role is lowered. Lowering a member's role or removing them pauses their assignments, schedules and workflows until an owner or a member with the rights saves them again, so a downgrade is never bypassed by old work.

### 7. One check, on the server

The server answers "what can this principal do in environment X" in one function. Every host list, run, rule resolution and environment-scoped route uses it. The web UI and the CLI add no rule of their own (ADR-102 §3). Role changes and token scopes are audited.

## Consequences

- An operator can be limited to staging and read production, which the single workspace role cannot express.
- Each environment-scoped read needs the check, so list queries filter by the principal's environments. This is the larger part of the work and the main risk: a missed route leaks hosts. The authorization matrix test gets entries for it.
- A multi-environment run is refused more often than before for members with environment roles. The message names the environment so the owner can grant it.
- Work saved earlier keeps its saver, so a downgrade pauses it; this needs a stored saver on each kind and a pause reason shown in the UI and CLI.
- Not covered: per-resource roles for Configurations, secrets or groups; custom roles; environment roles that take rights away.

## Alternatives considered

- **Custom roles with chosen permissions:** more flexible, but the review burden and the risk of a role nobody understands outweigh the gain for the expected team sizes.
- **One workspace per environment:** workspaces do not share hosts, Configurations or audit, and the shared default workspace is a product decision (`docs/product/status.md`).
- **Skip hosts the caller may not touch in a multi-environment run:** hides a partial run behind a success; refused instead.
- **Token scope editable after creation:** a scope change would need its own approval and audit story; a new token is simpler.

## Implementation notes

- 2026-12-22: the code is stricter than the second point of §6. Each time stored work acts, the saver's roles must cover every host matched then; otherwise a schedule is suspended and a rollout or workflow run is paused. ADR-112 §4 makes this the rule.
- 2026-12-22: §4 and §5 disagree on naming a missing environment to a limited token, and §6 does not say who may change or stop saved work. ADR-112 answers both (implemented 2026-12-22, roadmap 120.2–120.5).
