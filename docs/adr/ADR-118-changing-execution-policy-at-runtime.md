# ADR-118: An owner may change the execution policy while the server runs

**Status:** Accepted 2026-12-23 (owner).
**Date:** 2026-12-23
**Decides:** whether `operations.enabled` and `operations.allowedPrograms` are set at deployment only, as ADR-099 says, or by an owner at runtime, as the code does
**Amends:** ADR-099 (Decision 2: the execution policy is runtime configuration too)
**Builds on:** ADR-041, ADR-099, ADR-116

## Context

- ADR-099 Decision 2 says egress and execution policy are deploy-time settings. ADR-116 changed that for the network rules only.
- `MACHINARCHY_EXECUTION_ENABLED` and `MACHINARCHY_EXECUTION_ALLOWED_PROGRAMS` seed a new database. Afterwards an owner changes `operations.enabled` and `operations.allowedPrograms` with a runtime configuration revision, which applies at once (`internal/platform/runtimeconfig`, `docs/operator/settings.md`). The policy is checked again when each Operation runs.
- ADR-041 asks for a fresh sign-in by the owner to enable or widen execution, and in production a second person to allow every program. Neither is built.

## Decision

1. The execution policy stays changeable at runtime, in every environment, by an owner's human session.
2. Enabling execution or widening the allowed programs should need a fresh one-time code. The ADR for owners' one-time codes (roadmap 104.1) includes this; until it is built, the owner's session is enough.

## Consequences

- No code changes now.
- One stolen or misused owner session can enable execution and allow every program. This weighs more than the same gap for the network rules.
- ADR-041's second person for unrestricted execution in production is still not built. This ADR neither drops nor builds it.
- ADR-099 as amended by ADR-116 and this ADR describes what the server does.

## Alternatives considered

- **Deployment only, as ADR-099 says:** no session could widen execution, but allowing one more program would need a restart, and every process would have to take the policy from its environment at each start, over the stored revision.
