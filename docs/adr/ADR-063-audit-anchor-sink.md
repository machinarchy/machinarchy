# ADR-063: Audit anchors go to an operator-chosen append-only sink

**Status:** Accepted and implemented (step 12.2); owner approved 2026-11-28
**Date:** 2026-11-28
**Amended by:** [ADR-083](ADR-083-one-audit-trail.md) (2026-12-05): both leave management audit events out
**Extends:** ADR-040 (anchor audit evidence outside the database), ADR-061 (checkpoints)

## Context

ADR-040 requires head hashes outside the application database but leaves the destination open. Today an operator copies the head hash printed by `audit export` by hand. A database administrator can rewrite the chain, the checkpoints, or truncate the newest events and `audit verify` still passes. The anchor must be written by the server itself, to storage the database administrator does not control, without adding a vendor SDK to the controller.

## Decision

1. **Anchor record.** Per workspace, a small JSON line: `workspaceId`, `eventId` (head), `hash` (head hash), `events` (retained count), `checkpointHash` (latest prune checkpoint, if any), `createdAt`, `prevAnchorHash`, `anchorHash` (SHA-256 over the other fields). `prevAnchorHash` chains anchors, so truncating or editing the sink's own history is detectable. Records carry hashes and counters only: never event details, secrets, usernames, argv, or output.
2. **Sink interface, two built-in sinks.** `MACHINARCHY_AUDIT_ANCHOR_SINK` = `off` (default), `file`, or `http`.
   - `file`: append one JSON line per anchor to `MACHINARCHY_AUDIT_ANCHOR_FILE` (opened append-only, fsync per write). The operator makes the path tamper-resistant outside the database host's trust (an append-only mount or `chattr +a`, a log shipper to WORM storage, a separate OS user).
   - `http`: `POST` the record to `MACHINARCHY_AUDIT_ANCHOR_URL` (https required outside development) with a bearer secret from the existing secret provider. The receiver is operator-owned (a WORM gateway, SIEM, or an object-lock uploader). A 2xx acknowledges the anchor.
   - No cloud SDKs. Object-lock stores are reached through the `http` sink or the `file` sink plus a shipper.
3. **When.** A background job in the control manager anchors a workspace when its head changed since the last acknowledged anchor, at most once per `MACHINARCHY_AUDIT_ANCHOR_INTERVAL` (default 5 minutes), and always right after an `audit.pruned` event. The last acknowledged anchor (id, hash) is stored in a small table, so restarts do not re-send or skip. Delivery is at-least-once; receivers dedupe on `anchorHash`.
4. **Sink unavailable.** Fail open for the application, loud for operators: audited actions are never blocked. The job retries with backoff, exposes `machinarchy_audit_anchor_lag_seconds` and `machinarchy_audit_anchor_failures_total`, and `GET /healthz/ready` stays unaffected. `MACHINARCHY_AUDIT_ANCHOR_REQUIRED=true` (opt-in) makes the owner prune refuse while the newest anchor is older than twice the interval, so evidence cannot be pruned while the anchor is failing.
5. **Verification.** `audit verify --anchors FILE` (client side, reads the sink's records, which the operator fetches from the sink) checks that the anchors chain, that every anchored `eventId`/`hash` still exists in the server's chain (or is covered by a checkpoint with a matching hash), and reports tail truncation as an anchored event that is missing. The server's own `verify` is unchanged and is documented as not administrator-proof on its own.
6. **Clock.** `createdAt` is the controller's clock and informational only; ordering comes from `eventId` and the anchor chain. The sink may add its own receive time.
7. **Scope.** Only chain heads are anchored. Which events enter the chain (including `authz.denied`, step 12.1) is unchanged. Not in scope: signing anchors with a controller key, per-event export streaming, Management audit events.

## Consequences

- One new table (last anchor per workspace), one background job, two sinks, three metrics, and a verify mode. No new dependency.
- With `off`, nothing changes and docs keep saying the chain is not administrator-proof.
- The `file` sink is only as strong as the operator's mount or shipping setup; the ADR does not claim otherwise. Multiple controller replicas may each anchor; duplicates are harmless because records carry the head and dedupe by hash.
- A compromised controller can write false anchors; this protects against database-level rewriting, not against the controller process itself.

## Alternatives considered

- **Cloud object-lock SDK in the controller:** strongest by default but adds vendor dependencies and credentials to the controller; reachable through the `http` sink instead.
- **Syslog/journald only:** easy, but no acknowledgement and no way for the server to know the anchor landed.
- **Sign anchors with a controller key:** helps authenticity, not truncation; deferred.
- **Fail closed when the sink is down:** stops audited work during an outage of a system the database administrator does not run; offered only as the opt-in prune guard.
