# ADR-099: Production starts only when the owner has stated which networks Hosts may be reached on

**Status:** Accepted 2026-12-11 (owner confirmed the option, roadmap 87.5; recorded in roadmap 120.9). Proposed 2026-12-11. Decides D15 as the owner confirmed it (option (a)).
**Date:** 2026-12-11
**Decides:** `docs/product/product-vision.md` D15 (what may production reach, and who approves widening it?): a deploy-time list, required in production
**Amends:** ADR-037 (Decision: "begins with no permitted destination CIDRs" is now enforced for the CIDR list at startup; the rest stays the code's behavior), ADR-041 (Decision: egress is a deploy-time setting reviewed with the deployment, not a runtime approval)
**Builds on:** ADR-029, ADR-037, ADR-041
**Amended by:** [ADR-116](ADR-116-changing-ssh-network-rules-at-runtime.md) (2026-12-23): the network rules may change at runtime, [ADR-117](ADR-117-new-servers-allow-ssh-port-22.md) (2026-12-23): a new server allows port 22, [ADR-118](ADR-118-changing-execution-policy-at-runtime.md) (2026-12-23): the execution policy may change at runtime

## Context

- ADR-037 says production begins with no permitted destinations. The code did not do that: with `MACHINARCHY_SSH_ALLOWED_CIDRS` empty, public addresses were reachable once a port was allowed, and private ranges were opened separately with `MACHINARCHY_SSH_ALLOW_PRIVATE`. An installation could run in production without ever stating its egress.
- ADR-041 asks for step-up and a second approver to widen egress at runtime. Runtime egress configuration with approval is not built.

## Decision

1. In production the server (every process type) refuses to start unless `MACHINARCHY_SSH_ALLOWED_CIDRS` lists at least one CIDR or IP. The error names the variable. `0.0.0.0/0` (and `::/0`) is the explicit way to say every public address is intended; it is still subject to the always-denied set (metadata, multicast, unspecified) and `MACHINARCHY_SSH_DENIED_CIDRS`.
2. Egress and execution policy are deploy-time settings, reviewed with the deployment, not runtime configuration. ADR-041's runtime step-up and second-person approval for widening egress are not implemented and not planned; option (c) of D15 stays a later feature.
3. Development is unchanged: no CIDRs are required.
4. The port allowlist (`MACHINARCHY_SSH_ALLOWED_PORTS`) is not changed by this ADR.

## Consequences

- Installations in production with no CIDRs stop at startup after upgrading. The upgrade note says to set the variable before upgrading. The `Dockerfile` image sets production, so containers must pass it.
- Widening egress is a change to the deployment (reviewed there), which also matches the deployment egress firewall ADR-037 asks for.
- A deployment that sets `0.0.0.0/0` has chosen the old behavior knowingly and visibly.

## Alternatives considered

- **Keep public addresses allowed once a port is, and amend the ADRs to say so (D15 b):** no breakage, but leaves production open by default, contrary to ADR-037.
- **Runtime egress configuration with in-app approval (D15 c):** matches ADR-041 literally, but is a feature of its own.
