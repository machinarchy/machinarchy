# Agent enrolment and a capability run

How a Host gets an agent, and what happens to `machinarchy run --on web --do runtime.info`. The agent's own code is in the `machinarchy-agent` repository. Design background: [capability Operations](../../adr/ADR-057-capability-operations.md), [the agent gateway transport](../../adr/ADR-059-agent-gateway-transport.md), [agent delivery](../../adr/ADR-082-agent-delivery-port.md).

```text
owner ─▶ enrolment token ─▶ agent ──register──▶ gateway ─▶ agent record
                              ▲ ◀────lease──────┘
controller ─▶ dispatcher ─▶ command row ─▶ delivery engine ─▶ gateway ──stream──▶ agent
                                 outcome ◀── dispatcher ◀── gateway ◀──result─────┘
```

## Enrolment

### 1. Ask for a token
`issueAgentEnrolment` in [`cli/commands/hosts/hostsagent.go`](../../../internal/cli/commands/hosts/hostsagent.go)

`machinarchy hosts enroll` asks for a short-lived token for one Host and builds the text to install on it.

**Can fail:** the server refuses, or the text cannot be saved to a file, in which case the CLI tries to revoke the token.

### 2. Issue the token
`Handler.CreateToken` in [`transport/http/v1/agents/handler.go`](../../../internal/transport/http/v1/agents/handler.go)

An owner-only endpoint creates the token, and `Store.CreateEnrollmentToken` keeps only its hash and records an audit event.

**Can fail:** the caller is not an owner, or the Host does not exist.

### 3. Register
`Gateway.handleRegister` in [`agentgateway/gateway.go`](../../../internal/agentgateway/gateway.go)

The agent sends a signed request with the token over gRPC ([`transport/grpc`](../../../internal/transport/grpc/server.go)) and gets its identity and a first lease.

**Can fail:** an unreadable message gets no answer; a bad token and a revoked key get the same refusal.

### 4. Use up the token and bind the Host
`Store.RegisterAgent` in [`store/agents/agents.go`](../../../internal/store/agents/agents.go)

In one transaction the token is used up, the agent is stored and audited, and it is bound to the token's Host.

**Can fail:** the token is used, expired, revoked or for another hostname, or the Host was deleted.

### 5. Keep the lease
`Gateway.handleRenew` in [`agentgateway/gateway.go`](../../../internal/agentgateway/gateway.go)

The agent renews its lease with signed requests; only an agent with a live lease receives commands or has results accepted.

**Can fail:** the agent was revoked or is unknown, and is told so.

### 6. Open the command stream
`Server.commands` in [`transport/grpc/server.go`](../../../internal/transport/grpc/server.go)

The agent opens a stream, proves its identity and lease (`Gateway.AuthenticateStream`) and receives one command at a time.

**Can fail:** a stale or wrong proof is refused, and the stream ends when the lease is revoked or expires.

## A capability run

Submitting, storing and picking up the Operation is the same as in [a command run](command-run.md), up to the point where the controller dispatches a target.

### 7. Build the command
`Adapter.Enqueue` in [`dispatch/agent/commands.go`](../../../internal/dispatch/agent/commands.go)

The dispatcher finds the agent bound to the Host and builds a request command; the agent does not have to be connected yet.

**Can fail:** `agent_not_bound`, or the agent is too old for a privileged task.

### 8. Commit command and target together
`Store.DispatchCapabilityTarget` in [`store/resources/operations/capability.go`](../../../internal/store/resources/operations/capability.go)

The command row is written and the target becomes running in one transaction.

**Can fail:** another replica took the target first.

### 9. Take the next command
`Gateway.NextCommand` in [`agentgateway/delivery.go`](../../../internal/agentgateway/delivery.go)

The delivery engine ([database](../../../internal/delivery/database/database.go) or [broker](../../../internal/delivery/brokered/brokered.go)) names the agent's next row: the oldest, except that the database engine takes a cancel first, once the request it cancels is no longer waiting.

**Can fail:** the engine is unavailable, and the row waits.

### 10. Check, sign and record the send
`Gateway.prepare` in [`agentgateway/delivery.go`](../../../internal/agentgateway/delivery.go)

The gateway checks that the agent and its Host binding are still current, signs the command from the stored Operation and records the send.

**Can fail:** a request for a replaced or revoked binding is not sent; an unacknowledged command is offered again, up to a limit.

### 11. Receive the result
`Gateway.ReceiveResult` in [`agentgateway/transport.go`](../../../internal/agentgateway/transport.go)

The agent runs the capability and sends a signed result, which the gateway verifies against the agent's key and lease.

**Can fail:** a bad signature, an expired lease or too many results.

### 12. Match it to the target
`Adapter.HandleResult` in [`dispatch/agent/commands.go`](../../../internal/dispatch/agent/commands.go)

Reached through `Dispatcher.HandleAgentResult`, it checks that the result comes from the agent the command was sent to and turns it into a target outcome.

**Can fail:** an error here means no acknowledgement, so the agent sends the result again.

### 13. Store and acknowledge
`Store.StoreAgentResult` in [`store/resources/operations/capability.go`](../../../internal/store/resources/operations/capability.go)

The outcome (and any facts or package list) is stored, after which the gateway queues an acknowledgement to the agent.

**Can fail:** the binding changed meanwhile, and the target ends `Interrupted` with the output dropped.

The controller then finishes the Operation as in step 14 of [a command run](command-run.md).

## When the agent does not answer

`Adapter.RunSweep` in [`dispatch/agent/commands.go`](../../../internal/dispatch/agent/commands.go) settles what will not arrive: a request never sent fails its target, and a target with no result by its due time becomes `Lost`.
