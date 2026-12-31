# ADR-112: Rights over existing work follow the environments it acts in, and a limited token never learns about the others

**Status:** Accepted 2026-12-22 (owner; drafted by Claude from the code review of the same day)
**Date:** 2026-12-22
**Decides:** what ADR-111 left open: who may change or stop work that already exists, what a limited token is told about other environments, and whether hosts that join later are checked again
**Amends:** ADR-111 (§4: the refusal names environments for members only; §5: rules of a limited token resolve inside its environments; §6: changing and stopping saved work, and hosts that join later)
**Amended by:** [ADR-131](ADR-131-who-may-do-what.md) (2026-12-26, not built yet): §3, plans, applies and rollouts follow the environments too
**Amended by:** [ADR-139](ADR-139-a-reader-asks-an-owner-starts.md) (2026-12-31, proposed, not accepted yet): §3, cancelling what one has asked for
**Builds on:** ADR-066, ADR-073, ADR-088, ADR-111

## Context

- ADR-111 checks environments when work is submitted or saved. It does not say who may change, disable, delete, cancel or resume work that exists. `Principal.AllowsIn` can answer the question, but the use cases for existing work ask it differently from each other.
- ADR-111 §4 says that a refusal names the missing environment. §5 says that environments a token is not limited to are hidden. For a token both cannot hold.
- ADR-111 §6 says that hosts that join a selector later are not checked again. The code does check: each time a schedule fires, a rollout or workflow run goes on, or a configuration is enforced, the saver's roles must cover every host matched then (`storedMissing` in `internal/service/managed_schedule_fire.go`). That is the safer rule, and the user documentation already describes it.

## Decision

### 1. A limited token's rules resolve inside its environments

For a token limited to some environments, a target rule is resolved over the hosts of those environments only. The preview, its hash and the run use the same result, so what the preview shows is what runs. Hosts elsewhere are not matched, counted or excluded; named directly, they are unknown. No answer names a hidden environment, also not when an earlier result is returned again for a repeated request.

Members see every environment, so for them ADR-111 §4 stays: the whole run is refused and the answer names each environment they lack.

### 2. Changing or stopping saved work

A schedule or Configuration assignment may be changed, enabled, disabled or deleted by:

- whoever saved it last, while they still hold those rights in at least one environment, or
- a caller who holds the rights needed to save it in every environment its stored targets are in now.

A new definition is also checked as ADR-111 §6 says. When the stored targets lead to no environment (no match, deleted hosts, a deleted group), only the last saver and members whose workspace role has the rights may act. A refusal changes nothing and names the missing environments.

### 3. Stopping and resuming a run

- Cancelling a run, and pausing or aborting a workflow run, is allowed for whoever started it and for a caller with `runs:execute` in every environment its hosts are in now.
- Resuming starts work again, so it needs `runs:execute` in every environment of the hosts still to do. Having started the run is not enough.
- Approving and rejecting stay workspace-wide (ADR-111 §3). Rollouts, plans, applies, groups and relationships keep needing the workspace role.

### 4. Hosts that join later are checked each time

Each time stored work acts, the saver's roles must cover every host it matches then. If they do not, nothing runs on any of the hosts: a schedule is suspended, a rollout or workflow run is paused, and enforcement and catalogs stop. The reason names the environment. This replaces the second point of ADR-111 §6.

### 5. Every route states its rule in a test

A test lists every managed route with the answer for a member limited to one environment and for a limited token. A route without an entry fails the test.

## Consequences

- An operator in staging can no longer affect work in production, and can stop and repair their own.
- Some members lose something they can do today; the upgrade notes say so.
- `machinarchy run --all` with a limited token runs on the hosts of its environments instead of being refused. Its preview shows exactly those hosts.
- One tag or move can still suspend a colleague's schedule (§4). The schedule shows the reason and its saver can repair it (§2). A warning before the change is not part of this decision.
- Not covered: cancelling with a limited token (the route stays closed), environment roles that take rights away, custom roles.

## Alternatives considered

- **Refuse a limited token's rule without naming the environment:** nothing leaks by name, but the token still learns that something is hidden, and the preview and the run would disagree.
- **Only the environments decide, without the last saver:** simpler, but a member could not repair or delete their own schedule after a host from another environment joined it.
- **Let any operator stop anything, because stopping is safe:** disabling a backup or a patch schedule in production is not safe.
- **Keep ADR-111 §6 and stop checking hosts that join later:** fewer surprises, but a tag on a production host would extend a staging operator's work to it.
- **Skip the uncovered hosts and run on the rest:** hides a partial run behind a success (ADR-111 rejected this as well).

## Owner decisions

- 2026-12-22: accepted as recommended. Cancelling stays closed to limited tokens; it may be opened later, after §1 and the test of §5 are in place.
