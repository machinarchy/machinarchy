# ADR-110: The web UI edits Configurations and assignments first, through the existing routes and behind plan, approval and audit

**Status:** Accepted 2026-12-21 (owner; drafted by Claude from the owner's D20 decision of the same day)
**Date:** 2026-12-21
**Decides:** stage K D20 (which editing forms come first in K8)
**Amends:** ADR-102 (§2: Configurations, revisions, assignments, plans and applies may be written from the web UI)
**Builds on:** ADR-032, ADR-035, ADR-074, ADR-075, ADR-089, ADR-092, ADR-102, ADR-103
**Amended by:** [ADR-130](ADR-130-members-and-invitations-in-the-web-ui.md) (2026-12-26): §1, members and invitations have forms too

## Context

- ADR-102 §2 keeps every create and edit in the CLI for the first web UI release and says stage K8 adds editing. The first release (K1–K7) shows Configurations, assignments, plans and policies read-only.
- On 2026-12-21 the owner decided D20: Configurations and assignments first; then schedules, and members and invitations; secrets last, with a review of their own; access profiles through the key form of ADR-108.
- Every write the forms need already exists as an API route with server-side validation, role checks, approval holds and audit events. The CLI calls the same routes.

## Decision

### 1. Scope of the first editing forms

The web UI may write only these, for Configurations and assignments:

- create a Configuration and publish a new revision of it;
- create and edit an assignment, and pause and resume it;
- make a plan for an assignment, and apply a plan.

Deleting a Configuration or an assignment, rollouts, policies, workflows, schedules, members, access profiles and secrets stay in the CLI. Each later kind needs its own decision before its form is built.

### 2. The UI adds no rule

Every form sends to the existing route and shows what the server answers. The server is the only place that validates: a field error comes from the server's answer and is shown beside the field. The UI may check only that a required box is not empty.

A test per form shows that the UI sends the same body the CLI sends for the same input (ADR-102 §3).

### 3. Plan, approval and audit are unchanged

An apply still needs a plan, still waits for approval where the approval setting asks for it, and still writes the same audit events. The UI shows who decides a held apply and has no way to approve its own change (ADR-075). Role checks stay on the server; a button the caller's role may not use is shown disabled with who can use it (ADR-102 §3). The owner-only approval setting of an assignment stays in the CLI.

### 4. No secret values

A Configuration may refer to a secret by name, as through the CLI. No form takes, shows or sends a secret value, and no response the page shows carries one.

### 5. The CLI command stays beside the form

Every form shows the CLI command that does the same, as ADR-102 §3 requires for every action.

## Consequences

- People who manage Configurations no longer need the CLI for creating, publishing, assigning and applying. Everything else in K1–K7 stays read-only, so the "no page sends a write" tests of K6 change to "only these writes".
- The server gains no new routes. A rule that is wrong for the UI is wrong for the CLI and is fixed on the server.
- A form can be ahead of a route's error detail: where a route reports a problem without a field, the UI shows it as one message above the form.
- Owners and operators can now change desired state from a browser session, so a stolen session can propose changes. Plans, approvals and audit limit this as they do for the CLI and API tokens (ADR-092). They limit it only where an assignment's approval setting asks for approval: with approval off, a hijacked Owner or Operator session can apply at once. The K8 docs and the UI therefore recommend approval for production assignments. Two-factor sign-in for owners (Phase 104) is not built yet.

## Alternatives considered

- **Members and invitations first:** an owner does this a few times a month; Configurations are edited daily by more people.
- **Secrets first:** a secret value typed into a browser needs its own review of paste, history and logging risks; it comes last.
- **A UI-only validation layer for faster errors:** two rule sets drift; the server's answer is fast enough.
- **Full parity at once:** too large to review; the kinds left out have the least demand.
