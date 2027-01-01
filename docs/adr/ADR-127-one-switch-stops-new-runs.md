# ADR-127: One switch stops everything new that can change a host

**Status:** Accepted 2027-01-01 (owner), as proposed 2026-12-25. Nothing is built yet. ADR-123 §5 has been built since, so allowing new runs again needs a fresh code from the start (§4).
**Date:** 2026-12-25
**Decides:** what "Stop new runs" stops, who may use it and how it ends
**Amends:** ADR-102 (§2: one more action in the web UI), ADR-123 (§5: allowing new runs again needs a fresh code)
**Builds on:** ADR-066, ADR-073, ADR-078, ADR-081, ADR-085, ADR-088, ADR-095, ADR-111, ADR-112, ADR-118, ADR-126

## Context

- Sometimes everything has to stop at once: a schedule runs a wrong command, a rollout breaks one batch after the other, an account is stolen. Whoever sees it is in a hurry, and is not always an owner.
- The only general switch today is `operations.enabled` in the runtime configuration (ADR-118). It covers programs only: `exec.run` is the one task with `ExecutionPolicy` (`internal/domain/resource/task.go`). Configuration applies, rollouts, enforcement, `hosts prepare` and the tasks of agents go on changing hosts while it is off.
- Only an owner can change that setting, or read it. Everybody else learns about it when a run is refused. Going back to an earlier runtime configuration can turn it on again as a side effect, and a process that cannot apply a new revision keeps the old one.
- With the setting off, hosts of a run that have not started end as failed (`execution_denied`, `internal/controlmanager/operation_controller.go`). They do not wait. What has started goes on.
- The parts of a complete stop exist: rollouts and workflow runs can be paused, a schedule records a time it refused, enforcement holds during a maintenance window, the catalog of an agent can be withdrawn, and a command queued for an agent can be left unsent (`errNotSendable`, `internal/agentgateway/delivery.go`).

## Decision

### 1. One switch for the whole workspace

**New runs are stopped**, or they are not. The database keeps who stopped them, when and why, in a record of its own. It is not part of the runtime configuration, because an operator may set it and no rollback may lift it. It survives a restart. It has no end time: only a person ends it (§4).

`operations.enabled` stays what it is, the setting for whether this server runs programs at all.

### 2. It stops everything new that can change a host

That is every task that is not `ReadOnly` in `TaskDefinition`, whoever asks for it:

| What | While new runs are stopped |
|---|---|
| A new run, also from a template, as a retry or with an API token; applying a plan; `hosts prepare` | It is refused with 409 `runs_stopped`. The answer says who stopped new runs, when and why |
| A run that is going on | Hosts that have started finish. Hosts that have not started end as failed, `runs_stopped`; **Retry failed hosts** takes them later |
| Something that waits for approval | It can be rejected, not approved. Its time limit goes on |
| A schedule | A time that comes is recorded as refused, `runs_stopped`. It does not run later |
| A rollout or a workflow run | It is paused before its next batch or step, and stays paused until somebody resumes it |
| Enforcement | It records what differs and corrects nothing, as in a maintenance window. Catalogs on agents are withdrawn |

Connection checks, drift checks, host details and plans go on, so the state of the hosts stays visible.

A program that only looks, such as `uptime`, is stopped too. The server cannot know what a program does.

### 3. What has started is not cut off

A command that is cut off half-way can leave a host worse than the command itself. The window that stops new runs lists what is going on, with a link to each run. Cancelling one stays a step of its own.

### 4. Operators may stop, only an owner may allow again

- **Stop:** an owner or an operator of the whole workspace, as a person or with an API token, so that monitoring can do it too. One question with an optional reason. No name to type and no code, because it has to be quick.
- **Allow again:** an owner, as a person. It turns on everything at once, so it needs a fresh code as soon as ADR-123 §5 is built. The window first says what starts by itself afterwards: the next time of each schedule, and the assignments that correct their hosts.
- A member or token that is limited to some environments can do neither (ADR-111).

### 5. The check is made where work leaves the server

A request is refused at once, so that people get an answer. What counts is the second check, right before a host starts: when the Control Manager commits its dispatch, and when the agent gateway hands a command to an agent. Both read the record in the transaction that commits the start. So after the answer "stopped" no further host starts, in whichever process. A database that cannot be read starts nothing, as today.

A test lists every way to start work with its answer while new runs are stopped. A new way without an entry fails the test.

### 6. Everybody sees it

- The web UI has a line at the top of every page: who stopped new runs, when and why. Buttons that would start something are disabled and say so. An owner has **Allow new runs…** in that line; everybody else reads that an owner can.
- **Stop new runs…** is on the Runs page and in the search.
- `machinarchy stop-runs [--reason TEXT]` and `machinarchy allow-runs` do the same. A command that is refused prints the same words.
- `GET /api/v1/managed/run-stop` answers every member. `PUT` and `DELETE` set and lift it, in the form of ADR-126. Setting it twice keeps the first record.
- Both are audited with the reason. A metric is 1 while new runs are stopped, so that monitoring can warn when somebody forgot it.

## Consequences

- One press stops commands, applies, rollouts, schedules and enforcement. Nobody has to know which setting covers what.
- A stolen operator account or token can stop the work of everybody. It cannot allow it again, and everybody sees its name. Such an account can do worse today: run every allowed program.
- A repair through Machinarchy is stopped as well. An owner allows new runs again, or somebody works on the host directly.
- What a schedule should have done meanwhile is missing, a nightly backup too. The bell names a schedule whose last time was refused.
- An agent that is offline keeps correcting its host until its catalog ends, after at most 4 hours (ADR-095 §3).
- It is more work than a button for `operations.enabled`: a table in both databases, the check in two places, and an answer for each row of §2.
- It does not stop somebody who works on the server's machine or signs in to a host directly.

## Alternatives considered

- **A button for `operations.enabled`:** nearly no work, but a rollout would go on changing hosts under the words "new runs are stopped". That is worse than no button.
- **Let the runs wait and go on later:** what somebody asked for hours ago would start when nobody expects it.
- **Cancel what is going on as well:** see §3. The runs are one click away in the same window.
- **Only owners may stop:** at night the person who sees the problem is often an operator.
- **An end time, such as one hour:** everything would start again without anybody looking.
- **A switch for each environment:** good for planned work, and maintenance windows cover a part of that. The first version has one meaning that nobody can get wrong.
