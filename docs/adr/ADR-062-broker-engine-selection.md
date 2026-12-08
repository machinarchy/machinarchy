# ADR-062: The message broker is a selectable engine behind one interface

**Status:** Accepted, 2026-11-28 (owner approved wording; step 11.1). Implemented (commits ca63916, a32aa94, 5aaad9d).
**Date:** 2026-11-28
**Amended by:** [ADR-082](ADR-082-agent-delivery-port.md) (2026-12-04): see its §1, §4, §5 and §7
**Builds on:** ADR-059 (agents reach the controller only through the gateway; the broker is an internal, swappable detail)

## Context

ADR-059 made the broker an internal detail ("NATS now; RabbitMQ or Kafka later"). The code now has a `broker.Broker` interface in `internal/broker` with three engines: `nats`, `rabbitmq` and `memory`. The engine is chosen by configuration, like the store engine. This ADR records that choice and its production rules.

## Decision

1. **One setting selects the engine.** `MACHINARCHY_BROKER_ENGINE` is `nats`, `rabbitmq` or `memory`. Empty means the agent gateway is off. The engine is built in `internal/bootstrap/broker.go`.
2. **The gateway does not know the engine.** `internal/agentgateway` uses only `broker.Broker`, plus the optional `broker.CredentialIssuer` interface for engines that mint per-agent credentials (NATS). Engine packages are the only importers of `nats-io` and `amqp091-go`; `imports_test.go` enforces this.
3. **Production rules.**
   - `memory` is refused in production (single process, test and development only).
   - `nats` needs TLS and per-agent credentials.
   - `rabbitmq` needs an `amqps://` URL. It has no per-agent credentials, and its dedupe is per process (adapter limits, not hidden).
4. **Settings.** Engine settings are `MACHINARCHY_BROKER_NATS_*` and `MACHINARCHY_BROKER_RABBITMQ_URL` / `_CA_FILE`. Gateway settings (`MACHINARCHY_AGENT_GATEWAY_*`: enrolment, signing key, lease, heartbeat, gRPC, `AGENT_JWT_TTL`) are unchanged.
5. **Breaking rename.** `MACHINARCHY_AGENT_GATEWAY_NATS_*` became `MACHINARCHY_BROKER_NATS_*`. The old names are refused at startup with the new name. Operators must rename variables and set the engine before upgrading. "Gateway on when the NATS URL is set" no longer holds.
6. **Wire name kept.** The agent protocol field `NATSUserJWT` keeps its name. Renaming it is a protocol change and is separate work.
7. **Not decided here.** Kafka and other engines stay deferred. The RabbitMQ adapter passed the broker contract against a live RabbitMQ 3 (step 10.2, 2026-11-28); an end-to-end agent run on RabbitMQ was added later (ADR-065).

## Consequences

- Adding an engine means one package under `internal/broker`, a contract run with `brokertest`, and a case in `newBroker`.
- Upgrading from a NATS-only release needs the env rename (see Decision 5, `docs/operator/operations.md`).
- RabbitMQ is covered in CI by the broker contract, a live `amqps` test and an end-to-end agent run (ADR-065, step 13.2). Remaining limits: no per-agent credentials, per-process dedupe, and no tests of broker restart, clustering or load. Treat production use as supported with those limits.
