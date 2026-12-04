# ADR-082: Agent commands are delivered through a port; the database is the default engine

**Status:** Proposed (roadmap 43.1). Nothing is implemented.
**Date:** 2026-12-04
**Amends:** ADR-059 (the `Bus`, its guarantees and the per-agent credential), ADR-062 (what the engine setting means and the NATS production rules), ADR-065 (what CI runs)
**Consistent with:** ADR-018, ADR-049 (a broker only on measured need), ADR-079 (secret values never enter the database or a broker)
**Background:** `docs/architecture-review-cm.md` findings F5 and F6, Option B point 6, §6–§9

## Context

- A command is stored in `operation_agent_commands`, published to a broker, stored again in a per-agent queue, and pulled back by the gateway of the same control-manager process. All the broker adds is routing to the replica that holds the agent's stream.
- Agents therefore need a NATS or RabbitMQ server to be run and secured, although ADR-018 and ADR-049 adopt brokers only on measured need.
- ADR-059 dropped the per-agent NATS credential and the agent-facing subjects. The code still has both: register and renew responses carry `NATSUserJWT`, and the NATS adapter still serves the register and renew subjects (F6).
- The `result.ack` command is published straight to the broker, with no row. Without a broker it needs another path, because the replica that receives a result need not hold the agent's stream.

## Decision

### 1. One port, two engines

`internal/agentgateway` depends on an `AgentDelivery` port instead of `broker.Broker`:

| Method | Meaning |
|---|---|
| `Serve(ctx)` | Run wake-ups, or the broker connection and the relay, until `ctx` ends |
| `Provision(ctx, agentID)` | Prepare delivery for an agent; idempotent |
| `Next(ctx, agentID, wait)` | The agent's next command, with `Ack` and `Nack` |
| `Ready()` | Whether commands can be delivered |

- **The command row is the source of truth with both engines.** Dispatchers and the gateway only write rows, including the `result.ack` row. No caller publishes.
- `database` (default): `Next` claims a row and signs the command at delivery time.
- `broker` (optional): a relay publishes due rows to NATS or RabbitMQ, and `Next` reads the broker. The relay moves here from the agent dispatcher.
- Expiry, superseded bindings and overdue results are settled by the agent dispatcher with either engine.
- Results stay agent → gateway (gRPC) → database. The broker carries commands only.

Guarantees, checked by one contract suite on every engine:

| ADR-059 guarantee | With this decision |
|---|---|
| At-least-once until acknowledged; redelivery after `Nack` or 30 s | Kept |
| Per-agent ordering; isolation between agents | Kept; order is creation time, and a cancel is never delivered before its request |
| Durable offline queue | Kept |
| Duplicate publish stored once | `database`: one row per command ID; `broker`: unchanged |
| At most 20 deliveries | `database`: bounded by the command's expiry (at most 15 min) instead |

The agent's replay ledger still deduplicates. The agent protocol, stream and acknowledgement do not change.

### 2. The `database` engine

- A gateway claims only for agents whose authenticated stream it holds. Streams are not recorded in the database.
- A claim sets `claimed_by` (replica) and `claim_until` (30 s, the acknowledgement timeout). `Nack` or a closed stream releases it.
- **Order is kept by claiming the head only.** The gateway selects the agent's oldest undelivered, unexpired row and claims it with a conditional update. If another replica holds an unexpired claim on it, nothing is delivered. (Review §6 proposed `FOR UPDATE SKIP LOCKED`; skipping a locked head would deliver the next command first.)
- An acknowledgement marks the row `delivered`, even if the claim has lapsed, since the agent has the command.
- Before delivery the gateway checks that the agent is live and, for a request, that its host binding is current.
- **Expiry:** a row never sent to a stream fails the target `agent_command_undelivered`. A row that was sent but not acknowledged may be running, so the target waits for its result and ends `Lost` (`no_result`) if none comes.
- **Wake-ups only lower latency.** PostgreSQL: `NOTIFY` in the transaction that inserts the row, carrying the agent ID only, heard on a dedicated connection outside the pool. SQLite: an in-process channel.
- **Backstop:** every 2 s each replica runs one query for all its connected agents, not one per stream. A lost listener or a transaction-pooling proxy (PgBouncer) costs latency, not delivery; the limit is documented.

### 3. Schema

- `operation_agent_commands` gains `claimed_by`, `claim_until_ns`, `delivered_at_ns`, the state `delivered` and an index on the agent, state and creation time. `published` stays for the `broker` engine.
- `result.ack` rows have no Operation or Host reference when the result belongs to an Operation that no longer exists, so those columns become nullable for that type.
- No command payload or task input is added to the row.
- The baseline is rebuilt and its version raised (ADR-055 amendment). Existing databases must be recreated.

### 4. Configuration

- `MACHINARCHY_AGENT_GATEWAY_ENABLED=true` turns the gateway on (default off). A set `MACHINARCHY_BROKER_ENGINE` no longer does.
- `MACHINARCHY_BROKER_ENGINE` empty selects `database`; `nats` or `rabbitmq` selects `broker`. Setting it while the gateway is not enabled is refused at startup.
- The `memory` engine is removed: the `database` engine on SQLite serves development and tests.
- All control-manager replicas must use the same engine. Switching engines needs a stop; commands already in a broker queue are not moved and their targets end `Lost`.

### 5. No broker credential or subject reaches an agent

- Removed: `broker.CredentialIssuer`, the NATS user JWT issuer, the register and renew broker handlers, the agent-facing subjects and permissions, and the settings `MACHINARCHY_BROKER_NATS_ACCOUNT`, `MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE` and `MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL`. A removed setting is refused at startup.
- The production rule "NATS needs per-agent credentials" (ADR-062 §3) is replaced: the broker is reachable by controller processes only, over TLS, with the controller's own credential. `deployments/nats/generate` produces that credential only.
- The controller stops setting `NATSUserJWT`. The field is deleted from the protocol module in its next release (agent repository, owner); this does not block the controller.

### 6. CI and tests

- The delivery contract suite runs on `database` (SQLite and PostgreSQL), `nats` and `rabbitmq`.
- Agent end-to-end and the HA gateway-sharing scenario run on PostgreSQL with no broker, and with each broker engine. ADR-065's service containers and required flags stay.
- Negative tests: agent A never receives agent B's commands; a revoked or lease-expired agent receives none; a superseded binding receives no request; two replicas never deliver out of order; a lost notification still delivers.

## Consequences

- A default installation needs the database and Machinarchy only.
- Existing NATS or RabbitMQ installations must add the enable setting, remove the account settings and may drop the broker.
- Delivery adds database load: claims, plus one backstop query per replica every 2 s.
- Two engines keep costing test time.
- Anything that could connect to NATS with a per-agent JWT stops working. Gateway agents (gRPC) are unaffected.
- On acceptance and implementation, the ADR index entry for ADR-039 (per-agent broker JWTs) is corrected.

## Alternatives considered

- **Remove the brokers:** least code, but rejected in the review, which keeps them for installations that need them.
- **Record stream ownership in the database:** needs its own lease and cleanup; the claim already prevents double delivery.
- **Keep the broker as default:** keeps the extra server and the double queue.
- **Keep sending `result.ack` outside the table:** only works when the receiving replica holds the stream.

## Owner decisions needed

1. Turn the gateway on with the new `MACHINARCHY_AGENT_GATEWAY_ENABLED` (§4)?
2. Remove the `memory` engine (§4)?
3. Leave deleting `NATSUserJWT` to the next protocol release (§5)?
