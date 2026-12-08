# ADR-080: An offline agent starts nothing without unexpired authority

**Status:** Accepted 2026-12-03 (owner; roadmap 37.4). Proposed in roadmap 37.2. Nothing here is implemented as a configuration feature; command expiry, the replay ledger and result redelivery exist today.
**Date:** 2026-12-03
**Decides:** `docs/product/product-vision.md` D10 (offline agent behavior)
**Builds on:** ADR-050 (leases), ADR-069 (binding epochs), ADR-074 §1 (controller decides), ADR-078 (modes), ADR-079 (secrets)

## Context

- A disconnected agent cannot learn that an approval was withdrawn, an assignment changed or its Host was rebound.
- Commands already expire (at most 15 minutes), the agent refuses replays with its ledger and redelivers results.
- CFEngine-style local convergence is wanted later (vision F4) but is a second way to decide to act.

## Decision

### 1. Until F4: no local desired state

- The agent stores no configuration and schedules nothing. Every observation and apply is a signed task from the controller.
- A task that has not **started** before its expiry is refused. It is never started late and never replayed by the controller.
- A task already running when the connection drops finishes within its own timeout. Its result is kept and redelivered, and the ledger prevents a second run.
- If no result arrives in time, the target ends as it does today (ADR-074 §3); the outcome is unknown, not failed or successful. A late result does not change a finished target.
- After reconnect the controller observes again before it applies anything. Missed intervals are not made up, and reconnects are spread out and bounded.
- The Host's items are shown as unobserved while offline. Offline is not drift and not compliance (ADR-078 §4).

### 2. Rules any later local convergence must keep

F4 needs its own ADR. It may only narrow these:

- Off by default, and only for `enforce` assignments with a valid approval (ADR-078 §3).
- The agent applies one signed catalog: the approved revision for that Host, with its own expiry and a short maximum validity set by that ADR. It is a separate signed object, not a command with a longer life.
- After expiry nothing is applied, and no local setting extends it. The root service checks the expiry too.
- Items with secret references are excluded: values are not cached (ADR-079 §3).
- Rebinding, revocation or a newer revision replaces or removes the catalog at the next contact. While offline, expiry is the only bound, and the documentation states that window.
- Local results carry catalog and revision, are stored in a bounded buffer, and are deduplicated on reconnect. A dropped result is reported as a gap.
- Retry and flapping limits (ADR-078 §4) are enforced locally.

## Consequences

- No convergence while disconnected until F4: an offline Host drifts until it returns.
- Expiry relies on the Host clock. A badly wrong clock refuses valid tasks or, for a later catalog, stretches the window; F4 must address this.
- A long apply on a lost connection can finish after the controller has recorded an unknown outcome; the next observation shows the real state.

## Alternatives considered

- **Keep applying the last catalog until told otherwise:** survives long outages, but a revoked or wrong configuration keeps being enforced with no way to stop it.
- **Queue commands until the agent returns:** applies decisions that may no longer be wanted, against a state nobody has seen.
- **Abort a running apply on disconnect:** leaves items half changed.
- **Never allow local convergence:** simpler, but gives up an agent advantage the vision keeps for F4.
