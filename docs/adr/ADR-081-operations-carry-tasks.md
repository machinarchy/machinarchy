# ADR-081: Operations carry tasks

**Status:** Accepted 2026-12-04 (owner, as proposed; roadmap 41.2). Proposed in roadmap 41.1. Implemented in roadmap 41.3
**Date:** 2026-12-04
**Amended by:** [ADR-143](ADR-143-programs-over-the-agent-as-a-named-user.md) (2027-01-01, proposed, not decided): §2, `exec.run` also runs on hosts with the agent
**Amends:** ADR-033 (what an Operation stores), ADR-057 (§1–§2: `Capability` kind and spec union), ADR-066 (§3: approval rules apply per task) and ADR-069 (§3, same rules in one table); also the request shapes of ADR-072 (§1, §3) and ADR-073 (§1)
**Background:** `docs/history/architecture-review-cm.md` finding F3, Option B, §6–§8 and §10

## Context

- `OperationSpec` is a union of `run` (a program over SSH) and `capability` (an agent capability), selected by `Operation.kind`. The union is repeated in the API, the service, schedules, idempotency fingerprints, redaction, the schema and the CLI.
- Rules are chosen by branching on the kind: the execution allow list applies to runs only, and approval has one function per kind. A rule added to one kind can be missed on the other, as approval was until ADR-069.
- Configuration management adds `config.observe` and `config.apply` (ADR-076, ADR-078). A third kind would repeat every branch.

## Decision

### 1. One task per Operation

`run`, `capability` and `kind` are replaced by one task:

```json
{
  "hostIds": ["…"],
  "task": {"name": "exec.run", "input": {"argv": ["uptime"]}, "timeoutSeconds": 30},
  "concurrency": 5,
  "retry": {"maxAttempts": 3, "backoffSeconds": 5}
}
```

- `task.name`: lowercase words joined by dots, at most 64 characters (today's capability name rule).
- `task.input`: a JSON object, `{}` when the task takes none.
- `task.timeoutSeconds`: the time allowed on each target.
- A run is the task `exec.run` with input `{argv, detach}`. A capability call is the task with the capability's name and input.
- `concurrency` and `retry` say how the controller schedules targets, not what a host does, so they are Operation fields beside the task, not part of its input.
- The task is fixed when the Operation is created, as `run` and `capability` are today. The owner reference of ADR-074 §3 is unchanged.

### 2. One task table

One table in the domain, keyed by task name, holds every per-task rule. Submission, schedules, redaction and execution ask the table; none of them branch on a task name or read an input themselves. An entry defines:

| Property | `exec.run` | `system.facts` | `runtime.info`, `service.status`, `system.packages` | `service.control` and any other name |
|---|---|---|---|---|
| Connectors | `ssh` | `agent`, `ssh` | `agent` | `agent` |
| Execution setting and allow list | yes, on `argv` | no | no | no |
| Read-only | no | yes | yes | no |
| Approval by program list | `argv[0]`, its base name, or `exec.run` | the task name | the task name | the task name |
| Input limit | argv at most 16 KiB | 16 KiB | 16 KiB | 16 KiB |
| Timeout: default, maximum | required; attached or detached maximum as today | 60 s, 3600 s | 60 s, 3600 s | 60 s, 3600 s |
| `concurrency` | required, 1–20 (1–200 when detached; a detached target counts until it is final) | refused | refused | refused |
| `retry` | attached only | refused | refused | refused |
| Hidden without `runs:execute` | `argv` | `input` | `input` | `input` |

- **Approval** (one function over name, input and target count): a task needs approval when the program list matches it, or when the target count exceeds the configured minimum and the task is not read-only. `exec.run` is never read-only. For runs and capabilities this is the behaviour of ADR-066 and ADR-069; the one addition is that listing `exec.run` holds every run.
- **Execution setting:** `MACHINARCHY_EXECUTION_ENABLED` and the allowed programs keep their scope, `exec.run`. As today, they are checked at submission, at each schedule write and again before execution.
- **Other names** stay possible: the agent decides what exists. They get the last column, the strictest one for agent tasks.
- **Reserved prefixes:** a name under `exec.` or `config.` that has no entry is refused at submission. `config.observe` and `config.apply` get entries later, with no public submit path (ADR-076, ADR-078 §2), so they cannot be submitted as unknown capability names.
- An exact input check is applied to `exec.run` (unknown members refused). Other inputs are checked as today: a bounded JSON object that the agent validates. Per-task schemas in the protocol module are later work.

### 3. API, schedules and CLI

- Submit and schedule bodies take `task`, `concurrency` and `retry`. Responses carry the same under `spec`. List entries carry `task` (the name) where they carried `kind`.
- The old shapes are removed at once (owner decision, review §10). The submit and schedule endpoints refuse unknown members with 400, so a body that still sends `run` or `capability` is never half-accepted.
- Without `runs:execute`, the task name, timeout, `detach`, `concurrency` and `retry` stay visible, as today.
- An idempotency key stands for the Hosts as named, the task (input re-encoded, so spacing and member order do not matter), `concurrency` and `retry`. A client that needs retry requires `spec.retry` in the reply.
- A schedule holds one task with `concurrency` and `retry`, stored sealed. Its audit checksum still leaves out the input.
- CLI: `machinarchy run -- PROGRAM ARG…` is unchanged and submits `exec.run`. the capability flag stays `run --do NAME`. `-o json|yaml` output follows the API.

### 4. Storage and events

- `operations.kind` and `operations.capability` become one `task_name` column. The input stays inside the sealed spec; no separate `task_input` column (a change from review §6.5, which would add a second sealed value to keep and rewrap).
- The baseline is rebuilt and its version number raised (ADR-055 amendment). Existing databases must be recreated.
- Audit details name the task where they named the kind, and never include its input.

### 5. What does not change

Operation and target states, results, output limits, masking, retention and export, the preview hash, protected environment confirmation, the approval record and its binding to an immutable Operation, `runs:execute` and `runs:approve`, the agent protocol and the agent, and how each task is executed. Executors and dispatchers are decided by ADR-074 and ADR-075.

## Consequences

- A new capability, and later configuration tasks, need a table entry at most, not a new Operation kind.
- A rule is stated once. A test can require every entry to state every property.
- Every client of the Operation and schedule APIs must change at once, and databases are recreated. This is acceptable only while there is no real data.
- Inputs are untyped JSON outside the table, so type errors surface when the table or the agent reads them.

## Alternatives considered

- **Add an `Apply` kind to the union:** rejected; every layer gains another branch.
- **Keep `run` and `capability` as accepted aliases:** rejected (no legacy, review §10).
- **Rules as a configurable policy file:** rejected; the table is code, and operators keep the existing settings.
- **Apply the execution setting to every task that is not read-only:** safer, but `service.control` would stop working on installations that never enabled execution. It changes behaviour, so it needs its own decision.

## Owner decisions (2026-12-04)

The three questions were answered yes, as written above.

1. Keep the execution setting limited to `exec.run`, so `service.control` stays ungated by it?
2. Rename `run --capability` to `run --task` with no alias?
3. Keep the input in the sealed spec instead of a `task_input` column?

**Correction (41.3):** question 2 and §3 as proposed were wrong: the CLI never had a `--capability` flag; the flag is `--do`. Nothing was renamed, and §3 now says so.
