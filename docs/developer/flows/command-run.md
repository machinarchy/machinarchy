# A command run

What happens between `machinarchy run --on web -- uptime` and its result, for an attached run over SSH. Design background: [one reconcile engine and dispatchers](../../adr/ADR-074-one-reconcile-engine-and-dispatchers.md), [one host executor](../../adr/ADR-075-one-host-executor-resident-and-ephemeral.md).

```text
CLI ─HTTP─▶ handler ─▶ service ─▶ store (Operation + audit + outbox, one transaction)
                                              │
            Control Manager: engine ─▶ Operation controller ─▶ dispatcher
                                              ▲                    │
                                              │                    ▼
                                           outcome ◀── SSH adapter ◀──▶ executor on the Host
```

## In the CLI and the API

### 1. Choose and preview the hosts
`executeRun` in [`cli/commands/runs/run.go`](../../../internal/cli/commands/runs/run.go)

The CLI turns the flags into a target rule, asks the server which hosts it matches, then shows them and asks for confirmation (in `runPrepared`).

**Can fail:** the rule cannot be resolved, the person says no, or `--dry-run` stops here.

### 2. Send the run
`submitRun` in [`cli/commands/shared/runexec.go`](../../../internal/cli/commands/shared/runexec.go)

The CLI posts the rule, the task and the hash of the previewed host set to `/api/v1/managed/operations`.

**Can fail:** the connection drops, so the CLI cannot tell whether the run was created; the CLI then shows the `--idempotency-key` it sent, which makes sending it again safe.

### 3. Accept the request
`Handler.SubmitOperation` in [`transport/http/v1/managedresource/handler.go`](../../../internal/transport/http/v1/managedresource/handler.go)

The handler checks the permission to execute runs, then the shape of the body, and calls the service.

**Can fail:** 403 without `runs:execute`; 400 for an unknown field or a body that gives both host IDs and a rule.

### 4. Check that the hosts have not changed
`ManagedResourceService.SubmitOperationForRule` in [`service/managed_resources.go`](../../../internal/service/managed_resources.go)

The service resolves the rule again and compares the result with the previewed hash.

**Can fail:** 409 `targets_changed` if the set differs, or the rule now matches nothing; nothing is created.

### 5. Check the policy and build the Operation
`ManagedResourceService.newOperation` in [`service/managed_resources.go`](../../../internal/service/managed_resources.go)

It validates the program, applies the execution policy, pins each host's generation and Access Profile revision, and holds the run for approval when the policy says so.

**Can fail:** execution is switched off or the program is not allowed, a host cannot take the task, or a protected environment was not confirmed.

### 6. Store it
`Store.CreateOperation` in [`store/resources/operations/operations.go`](../../../internal/store/resources/operations/operations.go)

The Operation (spec encrypted), its targets, an audit event and an outbox event are written in one transaction.

**Can fail:** the database or the encryption fails, and then none of it is written.

A run held for approval waits here: someone other than its author approves or rejects it (`ManagedResourceService.decideApproval` in [`service/managed_resources.go`](../../../internal/service/managed_resources.go)), and it is cancelled if the window closes first.

## In the Control Manager

### 7. Pick up the event
`Engine.dispatchBatch` in [`controlmanager/engine.go`](../../../internal/controlmanager/engine.go)

The engine claims outbox deliveries and queues the Operation for its controller.

**Can fail:** the process stops part-way; the delivery is claimed again later, and a periodic resync also finds unfinished work.

### 8. Commit targets and hand them over
`OperationController.dispatch` in [`controlmanager/operation_controller.go`](../../../internal/controlmanager/operation_controller.go)

With the Operation marked running, the controller reserves a slot for each target it may start and commits the target as running, with a lease, before handing it over.

**Can fail:** no free slot, so it tries again; a policy that no longer allows the program fails the pending targets as `execution_denied`.

### 9. Choose the path
`Dispatcher.run` in [`dispatch/dispatcher.go`](../../../internal/dispatch/dispatcher.go)

The dispatcher picks by task: attached command, detached command or another task.

**Can fail:** a panic fails only that target, as `worker_panic`.

### 10. Hold the target and run it
`Adapter.RunAttached` in [`dispatch/ssh/attached.go`](../../../internal/dispatch/ssh/attached.go)

The adapter renews the target's lease while it works, reloads the pinned host and profile, and runs the program, retrying only a run marked for retry.

**Can fail:** `host_snapshot_stale` or `access_profile_unavailable`; if the dispatcher stops renewing, the controller marks the target `Interrupted` (`dispatch_lost`) and never runs it again.

### 11. Make sure the executor is there
`Installer.Ensure` in [`hostaccess/executor/installer.go`](../../../internal/hostaccess/executor/installer.go)

The pinned `machinarchy-agent` build is uploaded if needed and verified on the host.

**Can fail:** the upload or the verification fails.

### 12. Connect and call it
`Installer.Exec` in [`hostaccess/executor/client.go`](../../../internal/hostaccess/executor/client.go)

A signed request goes to the executor over SSH, with the credential resolved just for this connection (`SSHConnector.params` in [`hostaccess/connector.go`](../../../internal/hostaccess/connector.go)), and the reply is parsed and checked.

**Can fail:** the host key is not trusted, the network policy forbids the address, the secret cannot be resolved, or the executor refuses or gives no valid reply.

### 13. Record the outcome
`Sink.Report` in [`dispatch/core/sink.go`](../../../internal/dispatch/core/sink.go)

The target's state and its masked, encrypted output are stored for that attempt; the dispatcher then wakes the controller.

**Can fail:** the write still fails after several tries and is logged; the lease then runs out and the target is marked interrupted.

### 14. Finish and audit
`OperationController.finish` in [`controlmanager/operation_controller.go`](../../../internal/controlmanager/operation_controller.go)

When every target is final the Operation takes its final state, which `Store.UpdateOperation` writes with an audit event and an `OperationFinished` outbox event.

**Can fail:** another writer got there first; the controller reads again and retries.

The CLI meanwhile follows the Operation and prints the result (`Finish` in [`cli/commands/shared/runexec.go`](../../../internal/cli/commands/shared/runexec.go)). Target progress is not audited; the request and the outcome are.

## Other paths

- **Detached runs** end the SSH session after the launch ([`dispatch/ssh/detached.go`](../../../internal/dispatch/ssh/detached.go)) and are followed by a poller ([`dispatch/ssh/poller.go`](../../../internal/dispatch/ssh/poller.go)).
- **Capabilities** are in [the agent walkthrough](agent-capability.md).
