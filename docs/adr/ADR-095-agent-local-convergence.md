# ADR-095: An agent re-applies only a signed, short-lived catalog the controller issued, and expiry is the only bound while it is offline

**Status:** Accepted 2026-12-22 (owner, roadmap 120.1). Proposed 2026-12-11 (roadmap 87.1). Records what shipped as agent-local convergence (vision F4; #115, v0.22.0) and checks it rule by rule against ADR-080 §2. The owner chose D17 (b): a controller ceiling of 4 h (§3, implemented 2026-12-22, roadmap 120.9b).
**Date:** 2026-12-11
**Amended by:** [ADR-134](ADR-134-one-agent-identity-one-machine.md) (2026-12-27, not built yet): §1, a replaced agent stops, it is not sent `catalog.remove`
**Decides:** `docs/product/product-vision.md` D17 (how long an agent may apply a catalog without contact): (b), a controller ceiling of 4 h
**Builds on:** ADR-080 (§2: the rules any local convergence must keep), ADR-078 (enforce mode, standing approval, flapping limits), ADR-079 (secrets), ADR-092 (Config Policy), agent ADR-0015 (the agent side)

## Context

- ADR-080 §2 allows local convergence only if a later ADR keeps its rules and sets "a short maximum validity". No ADR did; the code (`internal/service/managed_config_catalogs.go`, `internal/domain/resource/config_catalog.go`) and agent ADR-0015 did.
- An assignment opts in with `localConvergence: true` on an `enforce` assignment. The controller signs one catalog per Host served by an agent, and re-signs it at about half its validity while the assignment still holds.
- A pause, a suppression, a lost approval, a changed assignment or targets, or a blocking Config Policy makes the controller send `catalog.remove`. An offline Host never gets it.

## Decision

### 1. The rules of ADR-080 §2, as shipped

| ADR-080 §2 rule | Shipped | Where |
|---|---|---|
| Off by default; only `enforce` assignments with a valid approval | Per-assignment opt-in on `enforce`; the catalog is issued only where an enforce apply would be: standing approval holds, last editor can still run it, no maintenance window or suppression, protected-environment Hosts named by the approval, no blocking Config Policy. The agent also needs `MACHINARCHY_AGENT_LOCAL_CONVERGENCE_ENABLED=true`, else `catalog.install` is refused as `local_convergence_disabled` | `managed_config_catalogs.go`; agent ADR-0015 §1 |
| One signed catalog, its own expiry, a short maximum validity set by this ADR | A separate signed object (kind `catalog`), not a long-lived command. Validity: default 1 h, at least twice the interval, at most 4 h | `configuration.go` (`DefaultLocalWindow`, `MaxLocalWindow`); see §3 |
| After expiry nothing is applied; no local setting extends it; the root service checks it too | The agent drops expired catalogs; the root executor service opens the envelope on every run and refuses it after `expires_at`. Host clock based | agent ADR-0015 §4 |
| Items with secret references excluded | Items that refer to a secret, items that require one, and items a second assignment also manages are left out and listed on the stored catalog; the agent and the root service refuse a catalog with secret bindings (`catalog_unusable`) | `catalogItems`; agent ADR-0015 §3 |
| Rebinding, revocation or a newer revision replaces or removes the catalog at the next contact; offline, expiry is the only bound, and the documentation says so | Re-sign at about half validity (a higher revision replaces); `catalog.remove` on every reason above, resent until the agent answers or the catalog expires; a replaced agent gets no queued `catalog.install`, only the removal, and its answers are not stored; a catalog of another Host is forgotten. A deleted assignment's catalogs only expire. Documented in `docs/user/commands.md` | same |
| Local results carry catalog and revision, bounded buffer, dedup on reconnect, drops reported as a gap | `catalog_id` and `catalog_revision` on results; at most 32 unreported results on the agent, then the next result carries `dropped_results`; the controller stores a local run once by operation ID and keeps 20 per assignment and Host, and only from the agent the Host is bound to now | `RecordConfigLocalRun`; agent ADR-0015 §6 |
| Retry and flapping limits enforced locally | After 3 failed runs in a row or 6 runs in a row that each changed the Host the agent suspends the catalog (`catalog_suspended`), and delays the next runs by one interval per failure; a replacing revision clears it | agent ADR-0015 §7 |

### 2. Where the shipped code goes beyond or differs from ADR-080

- Local runs do not count as enforcement attempts of the controller (ADR-078 §4); the controller's own limits do not see them, only the agent's local limits (§1) do.
- A catalog carries no planned fingerprints (agent ADR-0015 §9, amending vision D2), so the agent applies its items unpinned.
- Support is found by trying: an agent that refuses or never answers `catalog.install` marks the Host "not converging locally"; pushed applies continue. There is no protocol flag.
- The clock caveat of ADR-080's Consequences is addressed only in part: the agent refuses a catalog issued more than two minutes in the future, but a clock set back keeps an expired catalog alive.

### 3. The offline window

The window an offline Host keeps enforcing is the assignment's `localWindowSeconds`: 1 h by default, up to 4 h (vision D17 (b), owner 2026-12-22), because a withdrawal or revocation reaches an offline Host only at expiry. The interval is therefore at most 2 h. The agent's own limit stays 24 h.

The controller refuses a new or changed assignment above the ceiling. An assignment saved with a longer window or interval before the ceiling is still read, and each catalog signed for it lasts at most 4 h and re-applies at most every 2 h. A catalog already on a Host keeps the expiry it was signed with.

## Consequences

- An offline Host enforces the last catalog for up to its window, then stops. A revoked or wrong configuration keeps being enforced there until expiry.
- Secret-bearing items are never converged locally; they are corrected only by a pushed apply.
- A catalog that is withdrawn needs the agent online. The controller shows the Host as not converging locally or the catalog as removing until the agent answers.
- Changing the ceiling (§3) is a code change with a validation test and an upgrade note.

## Alternatives considered

- **Keep the controller's ceiling at the agent's 24 h:** what shipped before 120.9b; simplest, but the longest window for a bad revision.
- **A lower controller ceiling (4 h):** narrows the offline exposure; chosen (§3).
- **A protocol capability flag for support:** avoided; trying the command is enough and needs no protocol change.
