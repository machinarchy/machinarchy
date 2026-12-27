# ADR-069: Agent mutual TLS with the identity key, host binding epochs, and approval for capability runs

**Status:** Accepted 2026-12-02 (owner, as proposed; roadmap 27.2). Section 3 implemented (roadmap 27.3); the controller side of section 1 (27.4; agents from 0.2.0 present one); section 2 implemented (roadmap 27.5).
**Date:** 2026-12-02
**Amended by:** [ADR-135](ADR-135-agents-join-with-one-paste.md) (2026-12-27, not built yet): §1.3, `required` works without certificate files
**Amended by:** [ADR-134](ADR-134-one-agent-identity-one-machine.md) (2026-12-27, not built yet): §2, a replaced agent is revoked without anybody asking
**Amended by:** [ADR-100](ADR-100-production-requires-agent-client-certificates.md) (2026-12-11): production defaults to `required` when the listener is served; agents from 0.2.0 present a certificate
**Amended by:** [ADR-081](ADR-081-operations-carry-tasks.md) (2026-12-04): §3, same rules in one table
**Extends:** ADR-050, ADR-039 (agent identity), ADR-059 (gateway), ADR-057 (capability Operations), ADR-066 (run approval)

## Context

- The agent gRPC listener authenticates the server only. Agents are authenticated per message: every request is signed with the agent's Ed25519 identity key, registered with a single-use token. `Commands` also names the current lease.
- ADR-050 asks for mutually authenticated TLS, short-lived identities and replay-safe assignment epochs. Only outbound connections, enrolment, leases and revocation exist.
- Commands and results are already durable (`operation_agent_commands`; the agent resends a result until `result.ack`; a target with no result becomes `Lost`; nothing is retried).
- Gap: a result is accepted from the agent the command was sent to, even if the host has since been bound to another machine or enrolled again.
- `SubmitCapability` never asks for approval.
- Both ends decode messages strictly (unknown fields are rejected), so any new protocol field has a compatibility cost.

## Decision

### 1. Mutual TLS with the identity key, no CA

1. The agent presents a self-signed client certificate for its **existing identity key**, generated in memory. TLS 1.3 proves possession of the key.
2. The controller requests a client certificate and does not verify a chain, names or validity dates. It requires the certificate's public key to equal the public key of the agent the signed message names (`Register`: the key in the request; `Renew`, `SendResult`, `Commands`: the stored key). A revoked agent still passes this check on `Renew`, so it receives the signed `lease_revoked`.
3. `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT` = `optional` (default) or `required`. `optional`: a certificate that is presented must match; a missing one is accepted, counted and visible per agent. `required`: calls without a matching certificate are refused with the usual unauthenticated answer. `required` without the listener's own TLS certificate is a configuration error.
4. Message signatures, lease checks and the agent's pin of the controller key stay.

How the ADR-050 lifecycle items are met:

| Item | Answer |
|---|---|
| CA lifecycle | There is no CA: no CA key to protect, back up or rotate |
| Issue at enrolment | The enrolment records the public key; that is the whole credential |
| Rotation | Replace the identity key by enrolling again with a per-host token (a new agent ID; the host binding moves). Revoke the old agent |
| Revocation | The existing agent revocation, effective on the next call and on open streams; no CRL or OCSP |
| Upgrade of enrolled agents | No re-enrolment. Upgrade the controller, upgrade agents, check that every agent presents a certificate, then set `required`. Rollback is setting `optional` |

What this adds, stated plainly: the connection itself is authenticated, so a signed message captured elsewhere cannot be replayed on another connection. It does **not** protect against a stolen identity key, which already allows impersonation today.

Constraint: a proxy in front of the agent listener must pass TLS through. A TLS-terminating proxy hides the client certificate and only works with `optional`.

**Accepted departure from ADR-050 and ADR-039**: both say "short-lived" identities. The identity stays long-lived; the lease (about one minute) and immediate revocation are what is short-lived.

### 2. Host binding epochs (no protocol change)

1. The assignment epoch is the host binding a command was issued under: the agent ID and the binding's creation time (`agent_host_bindings.bound_at_ns`), stored with each command. It is compared for equality only, so clocks need no ordering.
2. A result is stored only while that binding is still the host's current one and its agent is not revoked. Otherwise the target becomes `Interrupted` with error class `stale_assignment`, no output or facts are stored, and the result is acknowledged so the agent stops resending. The check is made in the transaction that writes the target.
3. The relay does not publish a request whose binding is no longer current: a never-published one fails the target as `assignment_superseded`.
4. Enrolling the same key again for the same host also starts a new epoch. Work outstanding at that moment is reported as unknown rather than trusted.
5. Commands written before the upgrade have no epoch and are not checked; they expire within the command lifetime, the capability timeout and the grace period.
6. Durable recovery keeps the existing mechanism (outbox rows, agent result resend, `Lost`, no retry) and gets restart tests.
7. Old agents are unaffected: the epoch never reaches them.

Limits: an already published command can still **execute** on a replaced machine until it expires; only its result is refused. Revoke a replaced agent. An agent whose state is restored from an old snapshot loses recent replay-ledger entries; this is not addressed.

### 3. Approval for capability runs

1. `runtime.info`, `system.facts` and `service.status` are read-only (ADR-070 adds `system.packages`). Every other capability, including any unknown name, is not.
2. A user-submitted capability run needs approval when it is not read-only and its target count exceeds `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS`, or when its exact name is listed in `MACHINARCHY_RUN_APPROVAL_PROGRAMS` (this also holds a read-only one).
3. The controller's own fact refresh is never held.
4. State, permission, no self-approval, expiry and audit are those of ADR-066. With the policy unset, nothing changes.

Compatibility: an installation that already sets `MIN_TARGETS` starts holding large `service.control` runs after the upgrade. Release notes must say so.

## Changes outside this repository (owner, roadmap 27.2)

- `machinarchy-agent`: build the client certificate from the identity key and set it on the gRPC TLS configuration, for every call including `Register`; refuse nothing new when the server does not ask. Add a test and a note in the agent's documentation.
- Protocol module: **no change and no new tag**.
- Release the agent before any operator sets `required`.

## Consequences

- Two additive database columns (agent certificate use, command binding epoch); older builds refuse an upgraded database.
- Until an operator sets `required`, mutual TLS is not enforced; the documentation must not claim it is.
- Still open from ADR-050: short-lived identities, and a controller-side check of a command against the agent's declared capabilities.

## Alternatives considered

- **Controller-run CA with short-lived client certificates:** matches the ADR-050 text. It needs a CA key in the Secret Store with its own next/active/retired rotation, certificate requests and responses in the protocol (a new tag; strict decoding forces negotiation), renewal before expiry, and a recovery path for agents offline past expiry. The certificate would be renewed by whoever holds the identity key, so it adds little against theft. Choose it if short-lived or third-party-verifiable identities are a requirement.
- **`required` from the start:** locks out every enrolled agent until it is upgraded. Rejected.
- **A numeric epoch sent in commands:** needs a protocol change and agent support to give the same refusal of stale results. Rejected for now.
- **Hold every capability run, or none by count:** holding reads blocks routine diagnostics; holding none leaves `service.control` on a whole fleet ungated.

## Owner decisions (2026-12-02)

The ADR was accepted as proposed: identity-key mutual TLS (not the CA design), and the read-only list in section 3.

## Open question

Should `required` become the production default in a later release? Until decided, the default stays `optional`.
