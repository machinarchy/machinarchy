# ADR-102: The first web UI is read-mostly, plus the five actions people most need to see

**Status:** Accepted 2026-12-16 (owner)
**Date:** 2026-12-16
**Decides:** stage K D26 (UI scope of the first release)
**Builds on:** ADR-032, ADR-035, ADR-041, ADR-066, ADR-098
**Amended by:** [ADR-128](ADR-128-one-file-brings-everything-in.md) (2026-12-26, not built yet): §2, importing a file in the web UI
**Amended by:** [ADR-127](ADR-127-one-switch-stops-new-runs.md) (2026-12-25, proposed): §2, stopping new runs and allowing them again in the web UI
**Amended by:** [ADR-130](ADR-130-members-and-invitations-in-the-web-ui.md) (2026-12-26): §2, an owner invites people and changes roles in the web UI
**Amended by:** [ADR-110](ADR-110-web-ui-editing-forms-for-configurations.md) (2026-12-21): §2, Configurations, assignments, plans and applies are editable in the web UI
**Amended by:** [ADR-108](ADR-108-generate-ssh-keys-for-access-profiles.md) (2026-12-17): §2, one access profile form in the web UI
**Amended by:** [ADR-107](ADR-107-list-routes-for-approvals-and-configuration-pages.md) (2026-12-17): see its **Amends** line

## Context

- Every server action is reachable through `/api/v1` and the CLI (ADR-032, ADR-035); there is no web UI today.
- The actions that are hardest from a terminal are the ones where a person has to look and judge: comparing a host key fingerprint (ADR-029, ADR-098), reading run output across hosts, and approving another person's change (ADR-041, ADR-066).
- The design file "Machinarchy web UI" covers the first release and later pages; its "Screens per phase" table in the stage K plan maps each screen to a phase.

## Decision

### 1. What the first release does

Read everything a member may read, and do five things:

1. **Add a host** with a connection test (`machinarchy doctor` behind **Test connection**).
2. **Check a host key** the first time a host answers, by comparing the fingerprint's last characters.
3. **Start a run**: an allowed program with argument boxes first, a run template once K2 ships.
4. **Follow a run's output**, split by host, and retry the hosts that failed.
5. **Approve or reject** a waiting change, including from a phone.

### 2. What stays CLI-only in the first release

Creating or editing configurations, assignments, rollouts, workflows, schedules, policies, members, access profiles, secrets, agents and server settings. Their pages may show data read-only (stage K8 adds editing). Every action in the UI shows its CLI command beside it.

### 3. The UI is one more API client

It uses the same session, the same RBAC and only endpoints that exist. A button the caller's role may not use is shown disabled, with who can use it.

## Consequences

- A new user can reach a first read-only check in the browser in about five minutes (the K4 exit check, tested by hand with two people).
- No new API surface is needed for the first release beyond run output streaming (K3).
- People who manage configurations keep using the CLI until K8.

## Alternatives considered

- **Full parity with the CLI in the first release:** too large to ship well; most pages would be forms nobody has asked for yet.
- **Read-only UI:** leaves out exactly the steps where a person must look and decide (key check, approval), which is the UI's main value.
