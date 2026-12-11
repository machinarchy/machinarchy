# ADR-071: Named host groups are saved selectors that may include other groups

**Status:** Accepted 2026-12-03 (owner, as proposed; roadmap 30.2). Implemented so far: the group resource, its API, audit, bounds and cycle refusal (§1, §5–§7). Resolution in rules and the Host list (§2, §3 server side) is implemented too (roadmap 30.4). The CLI, with its client checks (§3, §4), is implemented too (roadmap 30.5).
**Date:** 2026-12-03
**Extends:** ADR-009 (Host identity), ADR-070 (fact and package selectors)

## Context

- Hosts are targeted by a `TargetRule`: `selector`, `include`, `exclude` or `all`. Selectors read built-in fields, labels, facts and packages. A selector cannot be saved or named, and it can only combine requirements with AND.
- Product-vision B7 asks for saved selectors as named groups, where a group may include other groups, with cycle detection. Static membership stays labels plus import. Groups must preview and resolve deterministically, and nested cycles must be rejected.
- A rule is resolved to Host IDs when an Operation is submitted. `targetsHash` binds a submission to the Hosts that were previewed.
- The server accepts almost any Host name (non-empty, at most 255 characters), so a prefix inside `include` could be a real Host name.

## Decision

### 1. The group

A Host Group belongs to a workspace and has:

- `name`: unique in the workspace, immutable, 1 to 63 characters, `^[a-z0-9]([a-z0-9_.-]*[a-z0-9])?$`, and not in resource ID form;
- `description`: optional, at most 512 characters;
- `selector`: optional, the existing syntax and limits, validated on write like any Host selector;
- `includes`: optional, other groups of the same workspace, given by ID or name and stored by ID;
- `revision`: for optimistic concurrency on update and delete.

At least one of `selector` and `includes` is required. A group has no list of Hosts: static membership is a label.

### 2. Membership

The members of a group are the Hosts its selector matches, plus the members of every group it includes. This is a set union: order has no effect, and a group reached twice counts once. There is no intersection or subtraction between groups.

Inside a group, selectors keep their meaning: an unknown fact or an incomplete package inventory never satisfies a negation. A Host may still be a member through another branch of the union.

Membership is computed at each resolution and is never stored.

### 3. Targeting

`TargetRule` gains `groups`, a list of group names or IDs. A new field is used so that a label named `group` keeps working as a selector key.

With `groups` set:

1. start from the union of the members of the listed groups;
2. if `selector` is set, keep only the Hosts it also matches;
3. add `include`;
4. remove `exclude`, which still wins.

`groups` is enough on its own to make a rule valid. It cannot be combined with `all`. A group that does not exist is an error, never an empty or a full selection. The Host list accepts one group as a filter, combined with `selector` in the same way.

Result order and `targetsHash` are unchanged. The hash covers the matched Hosts and their generations, not the group definitions: an edit that changes the matched set makes a bound submission fail with `targets_changed`.

**Older servers.** Requests ignore unknown fields, so a server without this change drops `groups`. A rule with only `groups` is then invalid, but one that also has `selector` or `include` would select more than asked. So:

- the target preview echoes the `groups` it applied;
- a client that sends `groups` must require that echo and submit with `expectTargetsHash`. A submission handled by an older replica then selects a different set and fails with `targets_changed`;
- before filtering the Host list by group, a client must read the group, which an older server answers with 404.

The CLI does all three. Other API clients are told to in the API documentation.

### 4. CLI

- `machinarchy hosts groups` lists, shows, creates, updates and deletes groups.
- `machinarchy run --group NAME` (repeatable) fills `groups`. `--on` may then be omitted or may hold selector terms, which narrow the groups. `--on` with Host names or `all` is refused together with `--group`. `--except` works as today.
- The active env is added to the rule's `selector` as `environment=ENV`, so it narrows the groups and an env scope cannot be left through a group.

### 5. Access and audit

- Reading groups needs `inventory:read`. Creating, updating and deleting need `inventory:write`, so an operator may change a group that other people target. Operators can already change labels, which changes what a selector matches. Preview, `targetsHash`, protected environments and run approval apply to the resolved Hosts as before.
- Each create, update and delete writes an audit event in the same transaction, with the name, revision and a checksum of the definition. No outbox event is written: no controller reconciles groups.

### 6. Cycles and deletion

- A write that would make a group include itself, directly or through other groups, is refused. Group writes in one workspace are serialized (an advisory transaction lock on PostgreSQL, the single connection on SQLite), and the check reads inside that transaction. Two concurrent writes therefore cannot form a cycle together.
- Resolution also tracks visited groups and fails on a cycle or an exceeded bound, so damaged data cannot loop.
- Deleting a group that another group includes is refused with a conflict.

### 7. Bounds

| Bound | Limit |
|---|---|
| Groups per workspace | 200 |
| Direct includes per group | 20 |
| Nesting depth (a group without includes is 1) | 5 |
| Groups named in one rule | 10 |
| Distinct groups reached from one rule | 20 |

The depth and reach bounds are checked when a group is written (for each group that would reach it) and again when a rule is resolved. The existing limit of 10,000 Hosts per selection applies to the result.

## Consequences

- OR between selectors becomes possible by including several groups.
- One new table pair (migration 000007, now part of baseline 000017 (ADR-055)), a `/managed/groups` API and an optional rule field. Older clients are unaffected. A client that skips the checks in section 3 can still run too widely against an older server.
- Resolution cost grows with the number of distinct selectors, at most 20.
- An Operation records Host IDs, not the groups that chose them. Together with the audit checksum this does not reconstruct a past group definition.
- Scheduled runs (B9) are not covered; they must decide whether to follow a group's current definition.

## Alternatives considered

- **`group=NAME` selector key:** works with every selector field at once, but takes over an existing label key and puts recursion inside selector matching.
- **`--on group:NAME` or `@NAME`:** one flag fewer, but can be confused with a Host name.
- **Intersection and subtraction between groups:** more expressive, harder to review before a run. `selector` and `exclude` already narrow a rule.
- **Explicit Host lists in a group:** a second way to say what a label says, with its own cleanup when Hosts are deleted.
- **Stored (materialized) membership:** faster reads, but stale membership could select the wrong Hosts for a run.
- **Owner-only writes:** safer against a changed group, but inconsistent with labels. This can be chosen at acceptance.
- **Renaming:** includes would survive it, but saved commands would silently stop working or point at a later group of the same name.
