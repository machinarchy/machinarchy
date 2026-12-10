# ADR-091: Operators declare which Hosts depend on which, and a plan lists what depends on the Hosts it would change

**Status:** Accepted 2026-12-10 (owner; roadmap 81.2). Proposed in roadmap 81.1. Storage, API and CLI (§1, §2, §6, §8) are implemented (81.5, 81.7); the plan's `impact` section is not.
**Date:** 2026-12-10
**Decides:** `docs/product/product-vision.md` H5 (impact analysis), the declared host and service relationships
**Builds on:** ADR-009 (Host identity), ADR-076 (configurations and assignments), ADR-078 (plans), ADR-083 (one audit trail), ADR-084 (item dependencies)

## Context

- A plan lists the items it would change on each matched Host. It says nothing about what else relies on those Hosts: an operator changing a database server does not see that two application servers use it.
- H5 asks that before an apply the plan shows affected items, dependent items and declared Host and service relationships, so that it lists everything a change can touch.
- `requires` (ADR-084) orders items inside one revision. It cannot name another Host.
- The vision rules out inferred topology presented as fact (§6).

## Decision

### 1. The Host Relationship

A **Host Relationship** is a workspace resource that says one thing: `from` depends on `to`. Each end is a Host, optionally narrowed to one service on it:

```json
{
  "from": {"host": "web-1", "service": "shop.service"},
  "to":   {"host": "db-1",  "service": "postgresql.service"}
}
```

- `host` is a Host name or ID on write and is stored as the ID.
- `service` is optional: a unit name matching `^[A-Za-z0-9@_.:-]{1,256}$`, the pattern of the `{unit}` placeholder in the program allow list. It is a label for the reader: the controller does not check that the unit exists on the Host or that any Configuration manages it.
- `depends_on` is the only kind, so there is no kind field. A later kind adds an optional field whose absence means `depends_on`.
- There is no description or other free text.
- A relationship is created and deleted, never edited.
- The two ends must differ. Two services of one Host may be related. The same pair cannot be declared twice.

Relationships come only from these writes. Nothing derives them from facts, labels, packages, network traffic or Configurations.

### 2. Access and audit

- Reading needs `inventory:read`.
- Creating and deleting need `inventory:write`, as for labels and Host Groups. A relationship informs a reader and stops nothing.
- Each create and delete is a chained audit event in the same transaction, with both ends (ADR-083).
- `/api/v1/managed/host-relationships`: list (all, or those naming one Host), create, delete. CLI: `machinarchy hosts relationships`.

### 3. What a plan shows

A plan view gains an `impact` section.

A Host of the plan is **touched** unless the plan observed every one of its items as compliant. A Host that could not be observed, or has a failed or conflicting item, is therefore touched: the list errs on the side of showing more.

The section lists every relationship whose `to` is a touched Host, then every relationship whose `to` is the `from` Host of one already listed, and so on. Each entry has the relationship ID, both ends with Host names, and its distance from the plan (1 for a direct dependent).

Traversal follows Hosts, not services. A change to any item of a Host lists everything declared to depend on that Host or on any service of it. The controller does not guess which service a file or package change reaches.

Cycles are allowed, because two services may really depend on each other. Each Host is visited once and each relationship listed once, at its shortest distance. Entries are ordered by distance, then by relationship ID.

`machinarchy assignments plan` prints the section. It says that these are the declared relationships: an empty list means that none is declared, not that nothing depends on the Host.

Item dependencies (ADR-084) are shown with the plan's items, not in this section.

### 4. Computed on read, informational only

The section is computed when the plan is read, from the stored plan and the relationships that exist then. It is not stored with the plan. An operator who declares a missing relationship sees it on the next read of the same plan.

It changes nothing else:

- The plan hash does not cover it.
- Approval, apply, rollouts, workflows, enforce mode and agent-local convergence behave exactly as without relationships.
- No request is refused or reordered because of a relationship.

If the relationships cannot be read, reading the plan fails like any other database error, so a missing section is never mistaken for an empty one.

### 5. Bounds

| What | Limit |
|---|---|
| Relationships per workspace | 1000 |
| Relationships naming one Host, at either end | 100 |
| Distance followed | 5 |
| Entries in one plan view | 100 |

The first two are refused on write. When the distance or entry limit leaves something out, the section says `truncated: true`, and the CLI says that the list is incomplete.

### 6. Deleted Hosts

Deleting a Host deletes the relationships that name it, in the same transaction, each with its own audit event. A relationship never points at a Host that does not exist. A Host registered again under the same name is a new Host and has none.

A stored plan may still name a deleted Host. That Host contributes nothing to the section.

### 7. Who sees it

Everyone who can read the plan sees the whole section, including names of Hosts outside the plan. Reading a plan already needs `inventory:read`, which shows every Host of the workspace. A reader without `runs:execute` gets it too: it holds Host names and unit names, no output or values.

A principal without `inventory:read` is refused the plan and the relationships.

### 8. Schema

One additive migration, both dialects (ADR-055): one table of relationships. Plans are not changed.

## Consequences

- The list is only as complete as what operators declare. Nothing warns about a missing or outdated relationship.
- Because traversal follows Hosts, a Host that runs many unrelated services lists dependents of all of them.
- Reading an old plan shows today's relationships, not those at the time of an apply. The audit trail records when each was created and deleted.
- Relationships are declared Host by Host. Replacing a Host means declaring them again.

## Alternatives considered

- **Declare relationships in the Configuration document:** versioned with the change, but a revision applies to many Hosts and cannot say which one a given Host depends on.
- **Labels such as `depends-on=db-1`:** no new table, but one value per key, no check that the Host exists and no service.
- **Between Host Groups or selectors:** less typing for large sets, but the dependents then change without a write, and membership must be resolved on every read. It can be added later.
- **Several kinds (`depends_on`, `connects_to`, `backs_up`):** nothing would treat them differently.
- **Follow services, matching `service` items in the plan:** shorter lists, but a changed configuration file or package without a `requires` edge to the service would silently show nothing.
- **Store the section with the plan:** a fixed record, but a relationship declared after planning would stay invisible until a new plan, and it needs a second table.
- **Require approval when a change has dependents:** that is enforcement (H6).
