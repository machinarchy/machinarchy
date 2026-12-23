# ADR-098: Production may trust host keys on first use, and the server reminds the owner at every start

**Status:** Accepted 2026-12-11 (owner confirmed the option, roadmap 87.4; recorded in roadmap 120.9). Proposed 2026-12-11. Records what shipped and decides D14 as the owner chose it.
**Date:** 2026-12-11
**Decides:** `docs/product/product-vision.md` D14 (may production use `tofu` host keys?): yes, with a reminder
**Amends:** ADR-029 (Alternatives: trust on first use is no longer rejected outright; Consequences: "no automatic host-key acceptance" is true only for `approve`, `pinned` and `ca`)
**Builds on:** ADR-029, ADR-083 (one audit trail)

## Context

- ADR-029 requires an explicit pinned key and rejects trust on first use. The code has had a `tofu` host-key policy since the host platform work: the keys seen on first contact are pinned and audited with `source=tofu`. It is the development default.
- Production defaults to `approve` (an owner checks each key), but an owner may set `MACHINARCHY_SSH_HOST_KEY_POLICY=tofu`. `tofu` works only with private-key authentication; a password profile falls back to `approve` (`docs/operator/execution.md`).
- The vision (D14) recommended refusing `tofu` in production. The owner decided on 2026-12-11 not to: owners who cannot approve every key must keep the option.

## Decision

1. `tofu` stays allowed in production when the operator sets it explicitly. The production default stays `approve`; the development default stays `tofu`.
2. When the environment is production and the policy is `tofu`, the server logs a warning at every start. It says that the first key seen is pinned, so an attacker on the path at first contact can be pinned, and recommends `approve`, `pinned`, or moving the Host to an agent.
3. Every key pinned this way is audited as `resource_host.host_key_trusted` with `source=tofu`, so an owner can review them later. A changed key is never accepted automatically in any policy (ADR-029).

## Consequences

- The risk ADR-029 named is accepted by the owner who sets `tofu`; the control is the reminder and the audit source, not a refusal.
- The warning appears only in the log. No status or health output shows it.
- Offering to move password or `tofu` Hosts to an agent, which has its own enrolled identity, is not built (stage I backlog).

## Alternatives considered

- **Refuse `tofu` in production:** safest, but removes a mode some owners need; rejected by the owner.
- **Allow it silently:** no reminder, so the risk is easy to forget.
- **Require a second flag to confirm it:** more friction than a warning for the same owner.
