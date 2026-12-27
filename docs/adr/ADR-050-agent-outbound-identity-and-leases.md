# ADR-050: Use outbound per-Agent identity and durable leases

**Status:** Accepted as the working design baseline when Phase 12 was authorized
**Date:** 2026-11-11
**Amended by:** [ADR-134](ADR-134-one-agent-identity-one-machine.md) (2026-12-27, not built yet): an identity belongs to one machine and ends with its host
**Amended by:** [ADR-129](ADR-129-new-servers-join-by-themselves.md) (2026-12-26, not built yet): beside one-time enrolment, a token for several servers
**Amended by:** [ADR-100](ADR-100-production-requires-agent-client-certificates.md) (2026-12-11): production defaults to `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required` when the listener is served

## Context

Agents may be useful for Hosts behind NAT or where inbound SSH is prohibited. A shared token or inbound agent listener would create broad identity and network risk; the current Agent command is a placeholder.

## Decision

Future Agents initiate outbound mutually authenticated TLS connections with unique short-lived identities bound to one Host/workspace and explicit capabilities. Use one-time enrollment, rotation/revocation, server-side heartbeat leases, replay-safe assignment epochs, durable Operation assignment/results, and bounded reconnect/backpressure. A proposed starting heartbeat is 30 seconds with a 90-second lease; load and failure-detection requirements must validate these values.

## Implementation notes

ADR-069 replaces "short-lived identities" and the CA with a client certificate for the agent's long-lived identity key; the controller side is implemented, enforced with `MACHINARCHY_AGENT_GATEWAY_CLIENT_CERT=required`, the default in production (ADR-100). Assignment epochs are the host binding a command was issued under, and recovery is the durable command outbox with result redelivery (ADR-069 section 2).

## Consequences

Agent infrastructure requires CA lifecycle, protocol versioning, signed upgrades, and connection gateway operations. Agent liveness does not alter Host desired state or prove an Operation outcome. No Agent traffic is enabled before these controls are implemented.

## Alternatives considered

- Inbound connections to Agents: rejected as a default because NAT/firewall traversal and attack surface are worse.
- Shared fleet credential: rejected because compromise affects every Host.
- Heartbeat events as the only source of task/result state: rejected because reconnect and message loss require durable assignment recovery.
