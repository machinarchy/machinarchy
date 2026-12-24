# ADR-082: Agent commands are delivered through a port; the database is the default engine

**Status:** Implemented 2026-12-04 (roadmap 43.3), except deleting the `NATSUserJWT` protocol field (§5). Accepted 2026-12-04 (owner, as revised; roadmap 43.2). Proposed in roadmap 43.1
**Date:** 2026-12-04
**Amends:** ADR-059 (the `Bus`, its guarantees and the per-agent credential), ADR-062 (what the engine setting means and the NATS production rules), ADR-065 (what CI runs)
**Consistent with:** ADR-018, ADR-049 (a broker only on measured need), ADR-044 (bounded metric labels), ADR-079 (secret values never enter the database or a broker)
**Background:** `docs/history/architecture-review-cm.md` findings F5 and F6, Option B point 6, §6–§9

## Context

- A command is stored in `operation_agent_commands`, published to a broker, stored again in a per-agent queue, and pulled back by the gateway of the same control-manager process. All the broker adds is routing to the replica that holds the agent's stream.
- Agents therefore need a NATS or RabbitMQ server to be run and secured, although ADR-018 and ADR-049 adopt brokers only on measured need.
- ADR-059 dropped the per-agent NATS credential and the agent-facing subjects. The code still has both: register and renew responses carry `NATSUserJWT`, and the NATS adapter still serves the register and renew subjects (F6).
- The `result.ack` command is published straight to the broker, with no row. Without a broker it needs another path, because the replica that receives a result need not hold the agent's stream.
- Today a command the agent never acknowledges is redelivered up to 20 times (ADR-059), and the outcome of an expired command depends on whether the relay published it, not on whether an agent could have received it.

## Decision

### 1. One port, two engines

`internal/agentgateway` depends on an `AgentDelivery` port instead of `broker.Broker`:

| Method | Meaning |
|---|---|
| `Serve(ctx)` | Run wake-ups, or the broker connection and the relay, until `ctx` ends |
| `Provision(ctx, agentID)` | Prepare delivery for an agent; idempotent |
| `Next(ctx, agentID, wait)` | The agent's next queued row, with `Ack` and `Nack` |
| `Ready()` | Whether commands can be delivered |

- **Rows are the source of truth with both engines.** Dispatchers and the gateway only write rows: commands in `operation_agent_commands`, result acknowledgements in `agent_result_acks` (§3). No caller publishes.
- `database` (default): `Next` claims a row and signs it at delivery time, with the current controller key.
- `broker` (optional): a relay publishes due rows to NATS or RabbitMQ, and `Next` reads the broker. The relay moves here from the agent dispatcher.
- **The gateway does the same bookkeeping with both engines.** Before it sends a row to a stream it reads that row and:
  - skips it if it is expired, undeliverable or already delivered;
  - for a request, skips it if the agent's host binding is no longer current (the dispatcher fails the target `assignment_superseded`);
  - records the send (`sent_at`, `sends`).
  On the agent's acknowledgement it records `delivered_at`. With the broker engine, a skipped message is acknowledged to the broker and dropped.
- A row that cannot be prepared (its Operation or its secrets cannot be read) goes back to the queue, and the gateway asks for the agent's next row only after a pause: 1 s, then twice as long each time up to 30 s, or until the row expires. The pause is in the gateway's memory, the same with both engines, so order is kept and a broker's delivery limit is not used up at once. *(Added 2026-12-24.)*
- Expiry, superseded bindings and overdue results are settled by the agent dispatcher, from the rows, with either engine.
- Results stay agent → gateway (gRPC) → database. The broker carries commands and acknowledgements only.

Guarantees, checked by one contract suite on every engine:

| ADR-059 guarantee | With this decision |
|---|---|
| At-least-once until acknowledged; redelivery after `Nack` or 30 s | Kept |
| Per-agent ordering; isolation between agents | Kept; order is creation time across both tables, so a cancel is never delivered before its request |
| Durable offline queue | Kept |
| Duplicate publish stored once | `database`: one row per ID; `broker`: unchanged |
| At most 20 deliveries | Changed: at most **5 sends**, counted in the row with both engines. A row sent 5 times without acknowledgement becomes `undeliverable`, so it no longer holds back the agent's queue |

The agent's replay ledger still deduplicates. The agent protocol, stream and acknowledgement do not change.

### 2. The `database` engine

- A gateway claims only for agents whose authenticated stream it holds. Streams are not recorded in the database.
- A claim sets `claimed_by` (replica) and `claim_until` (30 s, the acknowledgement timeout). `Nack` or a closed stream releases it. If a replica dies, its claims lapse after 30 s, so an agent that reconnects to another replica may wait that long.
- **Order is kept by claiming the head only.** The gateway selects the agent's oldest row that is not delivered, expired or undeliverable, from both tables, and claims it with a conditional update. If another replica holds an unexpired claim on it, nothing is delivered. (Review §6 proposed `FOR UPDATE SKIP LOCKED`; skipping a locked head would deliver the next command first.)
- An acknowledgement marks the row `delivered`, even if the claim has lapsed, since the agent has it.
- **Wake-ups only lower latency.** PostgreSQL: `NOTIFY` in the transaction that inserts the row, carrying the agent ID only, heard on a dedicated connection outside the pool. SQLite: an in-process channel; every writer of these rows runs in the gateway's process (ADR-047).
- **Backstop:** every 2 s each replica runs one query for all its connected agents (an array parameter), not one per stream. A lost listener or a transaction-pooling proxy (PgBouncer) costs latency, not delivery; the limit is documented.

### 3. Outcomes and schema

**Outcome of a request that is never acknowledged**, the same with both engines:

| Row when it expires or becomes undeliverable | Target |
|---|---|
| Never sent to a stream (`sent_at` unset) | Failed, `agent_command_undelivered` |
| Sent at least once | May be running: waits for a result and ends `Lost` (`no_result`) at its result deadline |

**Schema:**

- `operation_agent_commands` gains `claimed_by`, `claim_until_ns`, `sent_at_ns`, `sends`, `delivered_at_ns`, the states `delivered` and `undeliverable`, and an index on agent, state and creation time. `published` stays for the `broker` engine. Its rows still go with their Operation.
- A new `agent_result_acks` table holds result acknowledgements (agent, acknowledged agent operation ID, created, expires, and the same claim and send columns). It has no Operation reference, because a result may belong to an Operation that no longer exists. A row is deleted once delivered, expired or undeliverable; a lost acknowledgement only makes the agent send its result again.
- No command payload or task input is added to either table.
- The baseline is rebuilt and its version raised (ADR-055 amendment). Existing databases must be recreated.

### 4. Configuration

- `MACHINARCHY_AGENT_GATEWAY_ENABLED=true` turns the gateway on (default off). A set `MACHINARCHY_BROKER_ENGINE` no longer does.
- `MACHINARCHY_BROKER_ENGINE` empty selects `database`; `nats` or `rabbitmq` selects `broker`. Setting it while the gateway is not enabled is refused at startup.
- The `memory` engine is removed: the `database` engine on SQLite serves development and tests.
- **All replicas use one engine, enforced.** Each control manager records its delivery engine with its liveness in the database. A replica refuses to start while a live replica records another engine. Switching engines needs every replica stopped; commands already in a broker queue are not moved, and their targets end as in §3.

### 5. No broker credential or subject reaches an agent

- Removed: `broker.CredentialIssuer`, the NATS user JWT issuer, the register and renew broker handlers, the agent-facing subjects and permissions, and the settings `MACHINARCHY_BROKER_NATS_ACCOUNT`, `MACHINARCHY_BROKER_NATS_ACCOUNT_SIGNING_KEY_FILE` and `MACHINARCHY_AGENT_GATEWAY_AGENT_JWT_TTL`. A removed setting is refused at startup.
- The production rule "NATS needs per-agent credentials" (ADR-062 §3) is replaced: the broker is reachable by controller processes only, over TLS, with the controller's own credential. `deployments/nats/generate` produces that credential only.
- The controller stops setting `NATSUserJWT`. The field is deleted from the protocol module in its next release (agent repository, owner); this does not block the controller.

### 6. Metrics and alerts

Labels are `engine` and `kind` (command, ack) only, never the agent (ADR-044):

- `machinarchy_agent_delivery_queued`: rows not yet delivered;
- `machinarchy_agent_delivery_oldest_seconds`: age of the oldest of them;
- `machinarchy_agent_delivery_sends_total` and `_undeliverable_total`;
- `machinarchy_agent_delivery_claim_wait_seconds`: from insertion to first send.

An alert fires when the oldest queued row of a connected agent is older than the acknowledgement timeout times the send cap, and on any `undeliverable` row. The runbook names both.

### 7. CI and tests

- The delivery contract suite runs on `database` (SQLite and PostgreSQL), `nats` and `rabbitmq`.
- Agent end-to-end and the HA gateway-sharing scenario run on PostgreSQL with no broker, and with each broker engine. ADR-065's service containers and required flags stay.
- Negative tests:
  - agent A never receives agent B's rows;
  - a revoked or lease-expired agent receives none;
  - a superseded binding receives no request;
  - two replicas never deliver out of order;
  - a lost notification still delivers;
  - an unacknowledged head becomes undeliverable after 5 sends and releases the rows behind it;
  - expiry outcomes match §3 on every engine;
  - a replica with a different engine refuses to start.

## Consequences

- A default installation needs the database and Machinarchy only.
- Existing NATS or RabbitMQ installations must add the enable setting, remove the account settings and may drop the broker.
- Delivery adds database load: a read and a write per send, and one backstop query per replica every 2 s. Signing at delivery decrypts the Operation's task input once per send.
- A command that is never acknowledged blocks its agent's queue for at most 5 × 30 s, instead of until it expires.
- Two engines keep costing test time.
- Anything that could connect to NATS with a per-agent JWT stops working. Gateway agents (gRPC) are unaffected.
- On acceptance and implementation, the ADR index entry for ADR-039 (per-agent broker JWTs) is corrected.

## Alternatives considered

- **Remove the brokers:** least code, but rejected in the review, which keeps them for installations that need them.
- **Record stream ownership in the database:** needs its own lease and cleanup; the claim already prevents double delivery.
- **Keep the broker as default:** keeps the extra server and the double queue.
- **Keep sending `result.ack` outside the tables:** only works when the receiving replica holds the stream.
- **Result acknowledgements as nullable rows in `operation_agent_commands`:** loosens that table's checks for one row type.
- **Acknowledge a result in the `SendResult` reply:** removes `agent_result_acks` and its routing entirely, but changes the agent protocol. Left as later work for a protocol release.
- **Skip a stuck head instead of capping sends:** breaks per-agent order, so a cancel could overtake its request.

## Owner decisions (2026-12-04)

The three questions were answered yes, as written above.

1. Turn the gateway on with the new `MACHINARCHY_AGENT_GATEWAY_ENABLED` (§4)?
2. Remove the `memory` engine (§4)?
3. Leave deleting `NATSUserJWT` to the next protocol release (§5)?

## Implementation notes (2026-12-04)

- **The broker carries row IDs only**, not signed commands: the gateway reads, checks and signs the row at delivery with both engines, so task input never reaches a broker and one signing path exists. `delivery/brokered` relays; `internal/broker` stays the adapter interface.
- **One command in flight per agent across replicas** needs help from the broker: the NATS consumer has `MaxAckPending: 1`; RabbitMQ agent queues are declared `x-single-active-consumer` and consumed with prefetch 1. The contract suite found that both would otherwise let a second replica send the next command first.
- **A command at the send cap** is skipped at once by a broker engine (its message is dropped and the next one follows); the `database` engine keeps it at the head until the dispatcher's sweep settles it.
- Replica engines are recorded in their own table, `agent_delivery_replicas`; a replica counts as running for one minute after its last heartbeat.
- **An agent target is claimed with its command** (amends ADR-074 §3, owner 2026-12-04): one transaction stores the command and moves the target `Pending` → `Running`, with attempt 1 and no lease. Before, the controller committed `Running` first, and a replica killed in between ended the target `dispatch_lost` with nothing ever sent. SSH targets keep commit-then-hand-over.
- The tables are in baseline version 15.
