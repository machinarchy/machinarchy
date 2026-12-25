# API reference

`swagger.json` and `swagger.yaml` describe the HTTP API (OpenAPI 2.0). They
are generated from the handler annotations; do not edit them by hand.

```sh
make api-docs   # regenerate both files (needs swag, see ../development/prerequisites.md)
```

- The server embeds `swagger.json` (`docs/embed.go`). When
  `MACHINARCHY_API_DOCS_ENABLED` is on, it serves it at `/openapi.json` and an
  interactive reference at `/scalar`.
- `TestOpenAPISpecCoversEveryRoute` fails when a registered route is missing
  from `swagger.json`, so regenerate it after changing a handler.
- `TestOpenAPISpecMatchesHandlers` reads the source of every handler and fails
  when the success codes or query parameters differ from the description, or
  when 413, 415, 429 with `Retry-After`, or `Location` on a 202 is missing.
- `make api-compat` compares it with the last release; see
  [CONTRIBUTING.md](../../CONTRIBUTING.md).
- For a guided tour of the API through the CLI, see
  [the CLI user guide](../user/user-full-guide.md).

## Request bodies

A body must be sent as `Content-Type: application/json`; anything else gets 415.
It must be one JSON object without unknown members, or the request gets 400.
Bodies over `MACHINARCHY_HTTP_MAX_BODY_BYTES` (default 1 MiB) get 413.

## Limits and accepted work

- Any route can answer 429. `Retry-After` says how many seconds to wait.
- Any route that needs the database can answer 503 with code
  `database_unavailable` and `Retry-After`: the server cannot reach it now.
- Any route can answer 504 with code `timeout`: the request reached the time
  limit. After a 500 or a 504 to a change, look whether it was made before you
  send it again, or send it with the same `Idempotency-Key`.
- A 202 for a run, or for its cancellation, names the Operation to poll in
  `Location`. It is a path without the host; a proxy that serves the API under
  a prefix has to add the prefix. A 202 for a runtime configuration change
  points at `/api/v1/runtime-config/status`.

## Operations

An Operation does one task on every target
([ADR-081](../adr/ADR-081-operations-carry-tasks.md)). Submit and schedule
bodies take `task`, and for `exec.run` also `concurrency` and `retry`:

```json
{"hostIds": ["…"], "task": {"name": "exec.run", "input": {"argv": ["uptime"]}, "timeoutSeconds": 30}, "concurrency": 5}
```

- `exec.run` runs a program over SSH. `input` is `{"argv": […], "detach": false}`;
  `timeoutSeconds` and `concurrency` (1 to 20) are required.
- Any other name is an agent capability. `input` is its JSON object,
  `timeoutSeconds` defaults to 60, and `concurrency` and `retry` are refused.
  Unknown names under `exec.` and `config.` are refused.
- The former `run`, `capability` and `kind` members are refused with 400.
- Replies carry the same fields under `spec`; list entries carry `task` (the
  name). Without `runs:execute`, `argv` and capability input are absent.

## Schedules

`/api/v1/managed/schedules` stores a task with a timetable
([ADR-073](../adr/ADR-073-scheduled-runs.md)). The Control Manager creates an
Operation for each due time; see
[Scheduled runs](../operator/execution.md#scheduled-runs). A schedule's
`status.lastFiring` says what came of the last one (`fired`, `skipped`,
`refused`, `missed` or `suspended`, with a `reason` code), and Operations a
schedule created carry `scheduleId` and `scheduledFor`.

- A definition has `timetable` (`cron` with five fields, `timeZone`, default
  `UTC`, `startingDeadlineSeconds`, default 300), a `task` (with `concurrency`
  and `retry` as on submit), and exactly one of `hostIds` and `targets`. A rule needs
  `maxTargets` (1 to 200).
- Create, update and enable check the definition as a submission would, against
  the Hosts it selects now, and make the caller the principal (`runsAs`).
  `confirmEnvironment` must name every protected environment those Hosts are
  in, and is stored. Enable replaces it with the names in its request.
- Writing needs `runs:execute`; reading needs `operations:read` and hides
  arguments and capability input without `runs:execute`.
- Update, enable and disable take `expectedRevision`, delete takes `revision`.
  Disable checks permission and revision only.
- For `exec.run`, `task.timeoutSeconds` and `concurrency` must be given, as on
  submit.

## Host relationships

`/api/v1/managed/host-relationships` declares that one Host depends on another
([ADR-091](../adr/ADR-091-host-relationships.md)). `POST` takes
`{"from": {"host": "web-1", "service": "shop.service"}, "to": {"host": "db-1"}}`:
`host` is a name or ID, `service` is optional. Responses give each end as
`hostId`. `GET` lists all, or with `?host=` those naming one Host;
`DELETE /{id}` removes one. Reading needs `inventory:read`, writing
`inventory:write`.

A plan (`GET /api/v1/managed/config-plans/{id}`) lists in `impact` the
relationships that lead to a Host it may change, computed on read, each with its
`distance`. `truncated` says the list stops at 5 steps or 100 entries. The plan
`hash` does not cover it. A server without relationships omits `impact`.

## Targeting host groups

`targets.groups` on `/api/v1/managed/operations/preview` and
`/api/v1/managed/operations` takes up to 10 Host Group names or IDs
([ADR-071](../adr/ADR-071-named-host-groups.md)). The targets are the union of
the groups' members, narrowed by `selector` when set, plus `include`, minus
`exclude`. `groups` cannot be combined with `all`. An unknown group is refused
with 400. `GET /api/v1/managed/hosts?group=NAME` lists one group's members,
narrowed by `selector`.

A server without group support ignores these fields and can select more than
you asked for. A client that sends them must:

- require the preview response to echo the `groups` it sent;
- submit with `expectTargetsHash` from that preview, so a replica that drops
  `groups` fails with `targets_changed`;
- read the group (`GET /api/v1/managed/groups/{id}`, 404 on an older server)
  before filtering the Host list by it.

## Masked output

Bytes of the target's own SSH credential appear as `*` in results, live output
and exports; offsets and sizes are unchanged. Live output of a detached run lags
the host by up to the length of the longest masked form, and a target that is
lost or unreachable never gets those last bytes (shown as not read). Limits:
[SECURITY](../operator/threat-model.md#output-masking).

## Opt-in retry

`retry` is `{"maxAttempts": 2..5, "backoffSeconds": 1..300}`
([ADR-072](../adr/ADR-072-run-idempotency-masking-and-retry.md)). Sending it says
the program is safe to run again, **also after an attempt that may have started
or finished**. Without it nothing is ever retried. It applies to attached SSH
runs of `exec.run`; with `detach`, or on any other task, it is a 400.

- Retried: connection refused, connector at capacity, connection failure,
  timeout, non-zero exit.
- Never retried: host key or authentication failure, target not allowed,
  unavailable credential, changed Host, disabled or missing Access Profile,
  execution disabled by policy, cancellation, a stopped or restarted worker.
- The wait starts at `backoffSeconds`, doubles and is capped at 300 s.
  `timeoutSeconds` applies to each attempt, and no attempt starts after the
  Operation deadline. One approval covers all attempts.
- Each target returns `attempts`; its result is the last attempt's.
- A server or worker without this feature runs the program once: require
  `spec.retry` in the reply.

## Idempotent submits

`POST /api/v1/managed/operations` takes an optional `Idempotency-Key` header, 1
to 128 characters of `A-Z a-z 0-9 . _ : -`
([ADR-072](../adr/ADR-072-run-idempotency-masking-and-retry.md)). The key belongs
to one user in the workspace and lasts as long as the Operation.

- Repeating the key with the same `task` (input spacing and member order do not
  matter), `concurrency`, `retry`, `hostIds` (any order) and `targets` returns the first Operation, in its current state, with 202.
  Nothing is resolved, checked against policy or run again.
- The same key with a different request is 409 `idempotency_key_reused`.
- A refused submit does not use the key up. `expectTargetsHash` and
  `confirmEnvironment` are not part of the request.
- The Operation returns `idempotencyKey`. A server or replica without this
  feature ignores the header and runs the program again: require the echo, and
  without it do not repeat the submit.
