# ADR-116: An owner may change the SSH network rules while the server runs, in production too

**Status:** Accepted 2026-12-23 (owner). Proposed 2026-12-23.
**Date:** 2026-12-23
**Decides:** whether the egress settings of `ssh.*` are set at deployment only, as ADR-099 says, or by an owner at runtime, as the code does
**Amends:** ADR-099 (Decision 2: the network rules are runtime configuration; the `MACHINARCHY_SSH_*` variables only fill a new database)
**Builds on:** ADR-037, ADR-041, ADR-099

## Context

- "Network rules" here means `ssh.allowedCIDRs`, `ssh.deniedCIDRs`, `ssh.allowedPorts`, `ssh.allowPrivate` and `ssh.allowLoopback`. The other `ssh.*` settings (timeout, concurrency, keepalive) do not widen what can be reached.
- ADR-099 Decision 2 says egress and execution policy are deploy-time settings, not runtime configuration.
- The code does otherwise. The variables seed an empty database and are ignored afterwards (`internal/bootstrap/runtime.go`, `Seed` in `internal/store/runtimeconfig/store.go`). An owner then publishes or rolls back a revision (`PUT /api/v1/runtime-config`), which applies at once. `docs/operator/settings.md` documents this.
- That route takes an owner's human session, never an API token. Each revision is kept and audited. There is no fresh sign-in and no second person.
- In production the list of networks cannot be published empty, and metadata, multicast and unspecified addresses are refused whatever the settings say.
- A new server allows no port, so it reaches no Host until a port is listed.
- ADR-041 asks for a fresh sign-in by the owner to change egress, and in production a second person to widen it. Neither is built.

## Decision

### 1. The network rules stay changeable at runtime

An owner may change them in every environment with a new runtime configuration revision. The variables fill a new database only. The limits above stay.

### 2. What this does not give

One stolen or misused owner session can open the server to any network and port it is not always refused. Operators who need a limit that no session can lift put it in the deployment's egress firewall, which ADR-037 already asks for.

### 3. ADR-041 for egress

- A second person is not required to widen egress, and this ADR plans none. ADR-099 had already dropped it.
- A fresh sign-in before widening egress is still wanted and not built. The ADR for owners' one-time codes (roadmap 104.1) decides it, together with widening the execution policy. Until it is built, an owner's normal session is enough.

## Consequences

- No code changes. For the network rules, ADR-099 as amended describes what the server does. Its Decision 2 also names the execution policy, which an owner changes at runtime too; this ADR does not decide that.
- A changed deployment variable does nothing on a server that already has a configuration. A deployment review therefore does not show the current network rules; the runtime configuration and its audit trail do.
- 104.1 has one more action to decide on. If it declines the fresh code, or codes are optional for owners, widening egress stays guarded by the session alone.
- ADR-041 stays partially implemented: step-up is missing for egress and execution, the second person for execution only.

## Alternatives considered

- **Refuse changes in production (keep ADR-099 as written).** The server would refuse a publish or rollback that changes any network rule. This is stronger: no session can widen egress. Not chosen, because it needs more than the refusal:
  - Today a restart does not read the variables again, so the refusal alone would freeze the rules of the first start forever. Every process would have to take the five values from its own environment at each start, over the stored revision, and `GET /runtime-config` would have to show the values in force.
  - All processes would need the same variables; a difference would give the API and the dispatcher different rules.
  - An upgrade would replace rules an owner published with what the deployment says, which can cut off Hosts or open what was closed. It would need a breaking-change note and a warning at startup.
  - Allowing a port or a network would take a restart, also in the first minutes of a new server.
  - 104.1 would then guard only the execution policy, and ADR-041 would need no step-up for egress in production. Development would keep runtime changes and still need a decision.
- **Allow narrowing at runtime, widening at deployment only:** keeps the quick way to close a network, but needs all of the above and also a rule for what counts as wider across five settings.

## Owner decisions

2026-12-23: the network rules stay changeable at runtime.
