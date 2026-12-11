# Glossary

Words the code and the other pages use with a specific meaning. For where each part lives, see [the code map](../../internal/README.md).

## Doing work on hosts

### Operation
An audited request to run one task on a set of Hosts, with its own state for each target ([code](../../internal/domain/resource/operation.go)).

**Not to be confused with:** a [task](#task), which is only what runs, or a [probe](#probe), which is not an Operation.

### Task
What an Operation does on every target: a name, an input and a timeout, with the rules for each name kept in one table ([code](../../internal/domain/resource/task.go)).

**Not to be confused with:** an [Operation](#operation), which also records who asked, on which Hosts and what happened.

### Capability
A named action that `machinarchy-agent` knows how to perform, such as `service.status`, submitted as a task; most need an agent Host, and some, such as `system.facts`, also run on SSH Hosts ([code](../../internal/domain/resource/task.go)).

**Not to be confused with:** `exec.run`, the task that runs any program over SSH.

### Dispatcher
The part of the Control Manager that carries out the attempts a controller has committed, over SSH or through an agent ([code](../../internal/dispatch/)); ADRs, history pages, the `operationworker` metric prefix and the `operation-worker` secret workload keep its old name, "Operation worker".

**Not to be confused with:** a [controller](#controller-and-reconcile), which decides what should happen and does no remote I/O, or [delivery](#delivery), which only orders an agent's queued commands.

### Slot
Capacity a process reserves for dispatcher work, kept separately for each work class (probe, plan, run) so that one class cannot take another's ([code](../../internal/dispatch/slots/slots.go)).

**Not to be confused with:** a [lease](#lease), which says who owns a piece of work, not how much can run at once.

### Sink
The receiving end that a part reports its results to; the code has one for [dispatch outcomes](../../internal/dispatch/core/sink.go), one for [probe results](../../internal/domain/resource/probe.go) and one for [audit anchors](../../internal/auditanchor/).

**Not to be confused with:** each other: the name says only "results go here".

### Probe
One check of a Host, run for the Host controller to find its current condition ([code](../../internal/dispatch/probe/prober.go)).

**Not to be confused with:** an [Operation](#operation): a probe is an internal job and is not audited as one. The `/healthz` endpoints of the server processes are also unrelated.

## Reaching hosts

### Executor
The pinned `machinarchy-agent` build that the controller uploads to an SSH Host, verifies and calls with a signed request ([code](../../internal/hostaccess/executor/)).

**Not to be confused with:** the installed [agent](#agent) service, or a [dispatcher](#dispatcher), which is what calls the executor.

### Agent
The `machinarchy-agent` program enrolled on a Host, which connects to the controller and runs capabilities there; its source is in a separate repository ([controller record](../../internal/domain/resource/agent.go)).

**Not to be confused with:** the [executor](#executor), the same program uploaded and called over SSH with no enrolment.

### Agent gateway
The controller side of the agent protocol: it enrols agents, renews their leases, sends them signed commands and verifies their results ([code](../../internal/agentgateway/)).

**Not to be confused with:** the HTTP API, where users submit work, or the [broker](#broker), which agents never see.

### Delivery
The port and its two engines (database or broker) that tell the agent gateway which queued command to send an agent next; the command rows stay the source of truth ([code](../../internal/delivery/delivery.go)).

**Not to be confused with:** a [dispatcher](#dispatcher), which executes attempts, or the [outbox](#outbox), which carries events to controllers.

### Broker
The message bus (NATS or RabbitMQ) used only by the optional broker delivery engine, carrying command IDs and not the commands ([code](../../internal/broker/)).

**Not to be confused with:** a requirement: with the database engine there is no broker.

### Connector
The way a Host is reached, `ssh` or `agent`, set on its Access Profile ([code](../../internal/domain/resource/access_profile.go)).

**Not to be confused with:** an [Access Profile](#access-profile), which holds the connector together with the login and trust settings.

### Access Profile
The saved, versioned settings for reaching Hosts: the connector and, for SSH, the username, a reference to the credential and the host key policy ([code](../../internal/domain/resource/access_profile.go)).

**Not to be confused with:** the secret itself, which the profile only refers to, or a CLI profile, which says which server the `machinarchy` command talks to.

## Choosing hosts

### Host Group
A saved selector, which may include other groups, whose members are worked out each time it is used ([code](../../internal/domain/resource/group.go)).

**Not to be confused with:** a stored list of Hosts: membership is never saved.

### Selector
An expression over Host fields and labels, such as `environment=production,role in (web,db)`, that every matching Host must satisfy in full ([code](../../internal/domain/selector.go)).

**Not to be confused with:** a [Host Group](#host-group), which is a named thing that holds a selector, or a target rule, which can combine a selector with groups and explicit Hosts.

## Configuration management

### Configuration
A named list of numbered revisions, never edited once written, that describe the wanted state of items on a Host ([code](../../internal/domain/resource/configuration.go)).

**Not to be confused with:** the server's [startup settings](../../internal/platform/bootconfig/) or its [runtime configuration](../../internal/platform/runtimeconfig/).

### Assignment
A stored link between one Configuration revision and the rule that picks its target Hosts ([code](../../internal/domain/resource/configuration.go)).

**Not to be confused with:** applying it: creating an assignment changes nothing on a Host, and nothing applies assignments yet.

## Coordination

### Controller and reconcile
A controller watches one kind of resource, and each reconcile compares what is wanted with what is recorded and takes the next step ([code](../../internal/controlmanager/)).

**Not to be confused with:** the Control Manager, the process that runs the controllers, or "the controller" used loosely for the whole server side as opposed to a Host.

### Lease
A claim that expires unless renewed, so that only one holder works on something at a time ([code](../../internal/domain/resource/coordination.go)).

**Not to be confused with:** an agent lease, which an enrolled [agent](#agent) renews to show it is still authorized and alive.

### Outbox
Events saved in the database in the same transaction as the change they describe, then handed to consumers at least once ([code](../../internal/eventing/contracts.go)).

**Not to be confused with:** the [broker](#broker), or the queue of agent commands that [delivery](#delivery) reads.
