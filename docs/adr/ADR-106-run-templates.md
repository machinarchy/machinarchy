# ADR-106: A run template is a server resource with numbered revisions that fills in a run and grants nothing

**Status:** Proposed 2026-12-16 (Claude). Not accepted: the owner decides D18 and answers the open questions below.
**Date:** 2026-12-16
**Decides:** stage K D18 (what a run template is)
**Builds on:** ADR-041, ADR-066, ADR-072, ADR-076, ADR-077, ADR-081, ADR-102

## Context

- A run is submitted as a task (`exec.run` with an argument vector) on Host IDs or a target rule (`POST /api/v1/managed/operations`, `internal/service/managed_resources.go`). Only `runs:execute` may submit: owners and operators, not readers.
- What may run is the execution policy: allowed programs with argument patterns and the placeholders `{unit}`, `{word}`, `{int}`, `{path}` and `{any}` (`internal/domain/execution.go`), set in runtime configuration. Approval (ADR-066) and protected-environment confirmation (ADR-041) apply on top.
- A repeated run is typed again each time. Nothing on the server names it, so the audit trail cannot say that two runs were the same job.
- Schedules and workflows hold a task, but a schedule runs on a timetable and a workflow is a multi-step run with approvals and compensation. Neither takes values from the person who starts it.
- The web UI is one more API client (ADR-102 §3), so anything it saves for a team must be a server resource.

## Decision

### 1. The resource

A run template belongs to a workspace. It has a name, unique in the workspace, and numbered, immutable revisions, as a Configuration has (ADR-076). A change publishes a new revision. A revision holds:

- a description;
- the program, which is fixed and never a parameter;
- the argument list, where each entry is either a fixed text or a parameter with a name, a label, a type and an optional default. The types are the execution policy's placeholders;
- a default target (a target rule, as a schedule has), which may be empty;
- a default timeout, and optional concurrency and retry, within the bounds of a run.

One entry is always exactly one argument. A value is never split, joined into another string, or read by a shell, and there is no templating language (ADR-077). A parameter value is checked as the execution policy checks its placeholder, so it cannot be empty or start with `-`.

Only `exec.run` can be templated. Agent capabilities are not.

### 2. Running from a template

The submit request takes `template` (name or ID, revision, parameter values) in place of `task`; both together are refused. The server builds the argument vector from the stored revision. A request without a revision uses the latest; the UI always sends the revision it showed, so a revision published in between does not change what the person saw. The default target is only a starting choice: the caller may send other Hosts or another rule. The caller may also override the timeout, concurrency and retry.

**A template grants nothing.** The built run passes the same permission check, execution policy, approval rules, protected-environment confirmation and target preview as a typed run. A template whose program the policy no longer allows can still be read, and a run from it is refused.

The Operation records the template's ID, name and revision, and the `operation.created` audit event carries the same three. An idempotency key (ADR-072) covers the template reference and the values.

### 3. Who may do what

- `runs:execute` (owner, operator): create, publish a revision, delete, read in full, run.
- Readers: list templates with name, description and latest revision, so the UI can show a disabled button and who can use it. They do not see the program, arguments, defaults or values, as they see no task input today (ADR-066).

Creating, publishing and deleting are audited. Deleting a template stops new runs from it; past Operations keep the recorded name and revision.

### 4. Surfaces and storage

The API is under `/api/v1/managed`, with CLI commands to manage templates and `machinarchy run` able to start one. Storage is a numbered, additive migration on SQLite and PostgreSQL (ADR-055). The Run drawer offers templates before raw programs.

A template is not a secret store: there is no secret parameter type, and a fixed argument or default must not hold a secret.

## Consequences

- A team can share, review and audit a named run, and the K2 exit check (the Operation and audit event record template and revision) can be tested.
- A new resource, two tables or more, new routes (each with an authorization matrix entry), CLI commands and a field on Operation must be built and kept.
- An operator can publish a revision that other people then run. The revision is pinned and the argument vector is shown before the run, but no second person reviews a template.
- Not covered: templates used by schedules or workflows, limiting which Hosts a template may run on, restricting who may run a particular template, and secret parameters.

## Alternatives considered

- **A form saved in the browser (D18 b):** cannot be shared, checked by the server or recorded in audit.
- **A Configuration item (D18 c):** a Configuration describes desired state that is planned and applied (ADR-074 to ADR-080); a one-off run is not desired state.
- **A one-step workflow:** workflows have versions already, but they have no parameters or default target, ADR-077 keeps variables out of versioned documents, and every run would become a workflow run with its own states.
- **Placeholders inside an argument string:** needs quoting and escaping rules, which is where injection mistakes come from.

## Open questions

Each has a proposed answer; accepting the ADR accepts it unless the owner says otherwise.

1. Is D18 (a), a server resource, the choice? Proposed: yes.
2. May operators create and publish templates, or owners only? Proposed: operators too, because a template cannot run anything they could not type.
3. Should a template be able to limit its targets, not only suggest them? Proposed: not in K2.
4. Should readers see the program and arguments? Proposed: no.
