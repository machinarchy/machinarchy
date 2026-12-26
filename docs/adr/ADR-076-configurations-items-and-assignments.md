# ADR-076: Desired state is a Configuration of typed items, bound to Hosts by a Config Assignment

**Status:** Accepted 2026-12-03 (owner; roadmap 37.4). Proposed in roadmap 37.1. Implemented; see the index row for releases.
**Date:** 2026-12-03
**Amended by:** [ADR-132](ADR-132-configuration-files.md) (2026-12-26, not built yet): §7, readers do not see the text of an item
**Amended by:** [ADR-131](ADR-131-who-may-do-what.md) (2026-12-26, not built yet): §7, publishing needs the operator role in one environment at least
**Amended by:** [ADR-084](ADR-084-item-dependencies.md) (2026-12-09): see its **Amends** line
**Amended by:** [ADR-089](ADR-089-config-policies.md) (2026-12-10): the word "policy" also names this resource, always as "Config Policy"
**Decides:** `docs/product/product-vision.md` D3 (naming)
**Builds on:** ADR-067 (direction), ADR-071 (host groups), ADR-074 (one engine), ADR-075 (host executor)

## Context

- "Resource" already means Host, Access Profile and Operation, so it cannot also mean "a file on a host", as it does in Puppet or Chef.
- "Configuration" is already taken in part: `/runtime-config`, `machinarchy runtime-config` and the `runtime_config_*` tables hold the controller's own settings. The CLI also has its own config file.
- CM needs names for the document an operator writes, one entry in it, the code that handles an entry, and the link to Hosts.

## Decision

| Term | Meaning |
|---|---|
| **Configuration** | A workspace resource: an immutable name and a list of immutable numbered **revisions** |
| **Revision** | The items of one version of a Configuration. Never edited; a change is a new revision |
| **Item** | One piece of desired state on a host, with an `id`, a `type` and a `spec` |
| **Item type** | A kind of item, such as `file` or `package` |
| **Item provider** | The code in the executor that handles one item type. It is not a plugin: providers ship with the executor (ADR-075) |
| **Config Assignment** (`ConfigAssignment`) | A workspace resource that binds one Configuration revision to a target rule, with a mode (ADR-078) |

Rules:

1. **Names.** Configuration and assignment names are unique per workspace, immutable and follow the Host Group name rule (ADR-071 §1). An item `id` follows the same character rule and is unique inside its revision.
2. **Identity of an item** across revisions is `(configuration, item id)`. Renaming an item means one item leaves and another appears; nothing is removed from a host because an item left a revision.
3. **Pinned revision.** An assignment names a revision number. Publishing a new revision changes no host until an assignment is moved to it. There is no "latest".
4. **Targets** reuse the existing target rule, including `groups`, and follow the current definition of selectors, groups and facts at each resolution, as schedules do (ADR-073). An assignment declares a required `maxTargets`, from 1 to the Operation target limit (200 today); a larger match is refused, never truncated.
5. **Conflicts.** Each item type declares a **target key** in a shared **namespace**: filesystem path, package name, service unit, user or group. `file` and a later `directory` share the path namespace, and a type that edits part of a file (such as `sshd` settings) declares that file's path. Two items conflict when they have equal keys in the same namespace, whatever their types. A conflict inside a revision is refused on write. A Host matched by two assignments whose items conflict gets no change for the conflicting items: its plan reports `conflict` and names both. There is no priority or merge order. A `requires` edge (ADR-084) orders items of one revision and is not a conflict.
6. **Where the words appear.** API: `/managed/configurations`, `/managed/config-assignments`. CLI: `machinarchy configs` and `machinarchy assignments`. Tables: `configurations`, `configuration_revisions`, `config_assignments`. `runtime-config` keeps its name; documents and messages say "runtime configuration" for it and never plain "configuration".
7. **Access.** Reading Configurations and revisions needs `inventory:read`. Publishing a revision needs `inventory:write`, because a revision changes nothing until an assignment uses it; with a secret reference it is owner-only (ADR-079 §2). Assignments are covered by ADR-078 §3.
8. **Words not used:** "resource" for an item, and "manifest", "catalog", "playbook" or "module" for any of the above. "Catalog" stays free for a later agent-local cache (D10).

## Consequences

- Operators learn two kinds. Publishing and rolling out are separate acts, so a bad revision does nothing until assigned.
- Moving many assignments to a new revision is one write each until rollouts exist (vision stage G).
- Removing state needs an explicit item (for example `file` with state `absent`).
- Overlapping assignments are allowed when their items do not conflict; overlap is visible only after resolution.

## Alternatives considered

- **"Manifest", "profile", "policy" or "playbook":** "profile" is taken by Access Profile, "policy" by approval and allow lists, and the others imply another tool's semantics.
- **Selector inside the Configuration:** one object fewer, but the same items could not go to two environments at different revisions.
- **Assignment follows the latest revision:** a publish would then change hosts without a separate, reviewable step.
- **Priority between assignments:** resolves conflicts silently and is hard to explain; refusing is predictable.
- **Remove state when an item disappears:** an edit or rename could delete data on hosts.
