# ADR-107: Rollouts, config plans and applies get read-only list routes

**Status:** Accepted 2026-12-16 (owner: add the routes, with CLI commands)
**Date:** 2026-12-17
**Decides:** how the web UI finds waiting rollouts, plans and applies (stage K, K5 and K6)
**Amends:** ADR-102 (Consequences: the first release does need new read API beyond run output)
**Builds on:** ADR-032, ADR-085, ADR-087

## Context

- A rollout, a plan and an apply can each be read only by an ID the caller already has (`GET /config-rollouts/{id}`, `/config-plans/{id}`, `/config-plans/{id}/apply`).
- A held rollout has no Operation of its own until a batch is released, so `GET /operations?state=PendingApproval` cannot find it. The person who has to approve it did not start it and has no ID.
- ADR-102 §1 includes approving a waiting change in the first release; its Consequences expected no new API beyond run output.

## Decision

### 1. Three list routes, all reads

Rollouts, config plans and applies each get a list route under `/api/v1/managed/`, and each has a CLI command. None of them changes anything, and approve and reject stay as they are.

### 2. What a list may show

A list needs the permissions its single read needs and covers only the caller's workspace. It returns summaries, never more than the single read allows: no Host output and no secret values. It pages newest first with an opaque cursor, at most 500 entries a page (default 100). An unknown filter value or a bad cursor is refused with 400.

### 3. Rollouts first

`GET /api/v1/managed/config-rollouts` takes `state`, `cursor` and `limit`; the CLI command is `assignments rollout list [--state STATE]`. A summary counts the Hosts and names none, and carries the approval records that say which stage waits. The plan list follows this shape (97.3): `GET /api/v1/managed/config-plans` takes `assignmentId`, `cursor` and `limit`, returns counts and whether the plan was applied, and the CLI command is `assignments plans [NAME]`. Applies need no list route of their own: the provenance of a plan already lists every apply of it, older ones included, with Operations, Hosts and approval decisions.

## Consequences

- The Approvals page can find a waiting rollout with `state=pending_approval`.
- A rollout stays `pending_approval` after its approval expires until the Control Manager aborts it, so a client compares `expiresAt` of the waiting approval.
- There is no index for the list: it reads the rollout table, which grows only when a person starts a rollout. An index is a numbered migration (ADR-055) if that stops being enough.
- A server older than a route answers 404, and the CLI says the server cannot list.

## Alternatives considered

- **Put waiting rollouts in the Operations list:** a held rollout is not an Operation, and faking one would blur the audit trail.
- **Let the UI ask for an ID:** an approver would need another person to send it, which is what the page is meant to replace.
