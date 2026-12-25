# ADR-126: New API routes follow one form from now on; old routes change once, for 1.0

**Status:** Accepted 2026-12-25 (owner), as proposed; not built yet. Proposed the same day (roadmap 147.17).
**Date:** 2026-12-25
**Decides:** the form of lists, cursors, revisions, deletions and refusals in the HTTP API, and how a route that goes away is announced
**Amends:** ADR-032 (until 1.0 an incompatible change may stay in `/api/v1`), ADR-034 (one name for the expected revision, no exceptions for new lists), ADR-101 (a route that goes away is announced first)
**Builds on:** ADR-033, ADR-035

## Context

ADR-034 set one form in November 2026. Routes written before and since differ from it. Counted in `docs/api/swagger.json`, which has 170 operations:

| Part | Today |
|---|---|
| Lists | 17 answer `{"items", "nextCursor"}`, 6 only `{"items"}`, 11 a bare array: audit events, environments, members, invitations, API tokens, secrets and their versions, runtime configuration revisions and status, decisions and pauses of an assignment |
| Next page | `cursor`; `before_id` for audit events; `before` for runtime configuration revisions; none for the rest |
| A `limit` that is too large | lowered on the managed lists; refused above 200 for runtime configuration revisions |
| Expected revision in a body | `expectedRevision`, `revision` (hosts), `expectedResourceVersion` (assignments), `expectedVersion` (secrets, workflows), `generation` (trusting host keys) |
| Expected revision of a deletion | `?revision=` on 5 routes, `?resourceVersion=` on 1, none on the other 15. Access profiles and run templates have revisions and do not ask |
| Answer of a deletion | 204 on 15 routes, 200 with a body on 6 |
| A value that is wrong | 400; but 422 for the runtime configuration and for an unknown environment of a host |
| Work that goes on after the answer | 202 with `Location` for a run; 201 without it for a plan, an apply and a workflow run |

- A bare array has no place for a cursor or any other new field.
- Two accepted decisions contradict each other. ADR-032 wants a new major path for an incompatible change; ADR-101 lets a 0.x minor release make one in place. Practice follows ADR-101.
- CI compares the API description with the last release and fails when something is removed without `!` in the title. That tells us, not the people who call the API. No route sends `Deprecation` or `Sunset`.
- The web UI ships with the server. The CLI does not: an older or newer one meets this server. Nobody knows which scripts use the API.

## Decision

### 1. The form of a new route

| Part | Form |
|---|---|
| List | `{"items": [...], "nextCursor": "..."}`, also when it is short today. `items` is `[]`, never missing. `nextCursor` is missing on the last page |
| Paging | `?limit=` (default 100) and `?cursor=`. The cursor is opaque. A `limit` above the highest is lowered to it; one that is no positive number is a 400 |
| Expected revision | the resource shows `revision`; a change sends `expectedRevision` in the body. It is required when the resource has a revision |
| Deletion | `DELETE` with `?expectedRevision=`, under the same rule. 204 without a body; 404 when it is not there, also the second time |
| Stale revision | 409 `conflict` |
| Something wrong in the request | 400 `invalid_request`, whether the JSON or a value in it is wrong. Not 422 |
| Something created | 201 with the resource |
| Work that goes on | 202 with the record and `Location`, which names what to ask (ADR-033) |

`expectTargetsHash`, `Idempotency-Key` and the error body `{"error", "code"}` stay as they are. No `ETag` or `If-Match`, as ADR-034 decided.

A new action on an old resource uses the new form too, even beside a route that does not.

### 2. A test keeps it so

A test reads the API description and fails for a route that differs from §1. The routes that differ today are in a list in that test, and the list may only get shorter.

### 3. Old routes change once, for 1.0

- Until then an old route keeps its form. Small improvements that break nobody are allowed. A bare array that needs pages before 1.0 may send the next cursor in the header `X-Next-Cursor`; no new route does.
- The change comes in one minor release shortly before 1.0, in `/api/v1`, as `feat!` with one table in the upgrade notes. For names and parameters the server accepts both forms for the time in §4. The form of an answer cannot be both, so the 11 arrays and the 6 deletions change on that day.
- The CLI reads both forms at least 90 days before that release, so that an updated CLI works with servers on either side of it.
- ADR-032's rule, a new major path for an incompatible change, starts with 1.0. Until then ADR-101 applies.

### 4. A route that goes away is announced

- Before 1.0: at least 90 days between the release that announces it and the one that removes it. The same holds for a parameter, a field of an answer and a changed form.
- The announcement is a row in the upgrade notes, `deprecated` in the API description and, on each answer of the route, `Deprecation` (RFC 9745) with the date it was announced, `Sunset` (RFC 8594) with the first day it may be gone, and a `Link` to the notes. A changed form (§3) sends the headers too.
- Other origins may read these headers. The CLI prints one line on standard error when it sees `Sunset`, once for each command, and not with `-q`.
- The server counts calls to such routes in a metric by route, so an owner sees whether a script still uses one.
- A security problem may shorten the time. The notes then say so.
- How long it is after 1.0 is for the 1.0 ADR; not less than this.

## Consequences

- Whoever learns one new route knows the others, and a generated client needs one way to page and one to send a revision.
- Until 1.0 both forms exist, and a new action can stand beside an old one with another name for the same thing.
- The change for 1.0 touches 11 lists, 6 deletions and 9 request bodies, with the CLI, the web UI and their tests. It breaks scripts on one day instead of on many.
- A breaking change to the API now takes 90 days. ADR-101 allows one in any minor release today.
- 400 for everything means a client reads the message, not the status, to tell broken JSON from a wrong value. No client of ours tells them apart by status.
- 404 for a second deletion means that a retry after a lost answer sees 404 and has to take it as done.

## Alternatives considered

- **Change the old routes now:** one form at once, but it breaks scripts for no new ability, while the API still grows and more changes will come.
- **`/api/v2` for the new form, `/api/v1` beside it:** nobody breaks. It means two handlers, two descriptions and two rows in the authorization tests for each route, for as long as v1 lives. 0.x does not promise that much.
- **Let the client choose the form with a header:** both forms at every route, and each is tested half as well.
- **422 for a value that is wrong and 400 for broken JSON:** more exact, and common elsewhere. Here ADR-034 says 400, almost every route does it, and the line between the two is a matter of taste.
- **No rule, as today:** every new route copies the nearest old one, so the differences grow.
- **Announce only in the upgrade notes:** free, but who runs a script made by somebody else does not read them.

## Open questions

None. Answered by the owner on 2026-12-25, each as recommended:

1. Is the form in §1 the one for all new routes from now on, checked by a test? **Yes.**
2. Do the old routes stay as they are and change together, in `/api/v1`, in one release shortly before 1.0? **Yes.**
3. Is a route, field or form that goes away announced at least 90 days before, with the headers? **Yes.** It makes breaking changes slower than ADR-101 allows today.
4. Is 400 the only answer for a wrong request, without 422? **Yes.**
