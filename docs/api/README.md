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
- For a guided tour of the API through the CLI, see
  [the CLI user guide](../cli/user-full-guide.md).

## Schedules

`/api/v1/managed/schedules` stores a run or capability with a timetable
([ADR-073](../adr/ADR-073-scheduled-runs.md)). The Control Manager creates an
Operation for each due time; see
[Scheduled runs](../operations.md#scheduled-runs). A schedule's
`status.lastFiring` says what came of the last one (`fired`, `skipped`,
`refused`, `missed` or `suspended`, with a `reason` code), and Operations a
schedule created carry `scheduleId` and `scheduledFor`.

- A definition has `timetable` (`cron` with five fields, `timeZone`, default
  `UTC`, `startingDeadlineSeconds`, default 300), exactly one of `run` and
  `capability`, and exactly one of `hostIds` and `targets`. A rule needs
  `maxTargets` (1 to 200).
- Create, update and enable check the definition as a submission would, against
  the Hosts it selects now, and make the caller the principal (`runsAs`).
  `confirmEnvironment` must name every protected environment those Hosts are
  in, and is stored. Enable replaces it with the names in its request.
- Writing needs `runs:execute`; reading needs `operations:read` and hides
  arguments and capability input without `runs:execute`.
- Update, enable and disable take `expectedRevision`, delete takes `revision`.
  Disable checks permission and revision only.
- Run `run.timeoutSeconds` and `run.concurrency` must be given, as on submit.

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
[SECURITY](../SECURITY.md#output-masking).

## Opt-in retry

`run.retry` is `{"maxAttempts": 2..5, "backoffSeconds": 1..300}`
([ADR-072](../adr/ADR-072-run-idempotency-masking-and-retry.md)). Sending it says
the program is safe to run again, **also after an attempt that may have started
or finished**. Without it nothing is ever retried. It applies to attached SSH
runs; with `detach` it is a 400, and capability runs have none.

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
  `spec.run.retry` in the reply.

## Idempotent submits

`POST /api/v1/managed/operations` takes an optional `Idempotency-Key` header, 1
to 128 characters of `A-Z a-z 0-9 . _ : -`
([ADR-072](../adr/ADR-072-run-idempotency-masking-and-retry.md)). The key belongs
to one user in the workspace and lasts as long as the Operation.

- Repeating the key with the same `run` or `capability`, `hostIds` (any order)
  and `targets` returns the first Operation, in its current state, with 202.
  Nothing is resolved, checked against policy or run again.
- The same key with a different request is 409 `idempotency_key_reused`.
- A refused submit does not use the key up. `expectTargetsHash` and
  `confirmEnvironment` are not part of the request.
- The Operation returns `idempotencyKey`. A server or replica without this
  feature ignores the header and runs the program again: require the echo, and
  without it do not repeat the submit.
