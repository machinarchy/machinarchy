# ADR-083: One audit trail; configuration and secret changes join the chain

**Status:** Proposed (roadmap 45.1). Nothing is implemented
**Date:** 2026-12-05
**Amends:** ADR-040 (what the chain covers), ADR-061 §7 and ADR-063 §7 (both leave management audit events out)
**Background:** `docs/architecture-review-cm.md` finding F9, §7 step R7

## Context

- `audit_events` is append-only, hash-chained per workspace, readable and verifiable through `/api/v1/audit`, prunable behind a checkpoint (ADR-061) and anchored outside the database (ADR-063).
- `management_audit_events` holds runtime-configuration and Secret Store changes. It has no hash, no triggers, no actor name, token or request ID, and nothing reads it: no API, CLI command or export. A database writer can change or delete its rows unnoticed.
- The changes it holds are among the most sensitive in the installation, and ADR-040 already names secret lifecycle and security configuration changes as evidence to anchor.

## Decision

1. **One table.** The management store writes to `audit_events` through the same appender as the other stores, inside the transaction of the change. If the event cannot be written, the change rolls back. `management_audit_events` is removed.
2. **Workspace.** Runtime configuration and secrets are installation-wide. Their events go to the chain of the default workspace (ADR-0003), as agent and signing-key events already do.
3. **Events.**

   | Action | Target type | Target ID | Details |
   |---|---|---|---|
   | `runtime_config.seeded` (new) | `runtime_config` | revision | `revision`, `schema_version`, `checksum` |
   | `runtime_config.published` (includes rollback) | `runtime_config` | revision | `revision`, `schema_version`, `checksum` |
   | `secret.created` | `secret` | secret ID | `version` |
   | `secret.rotated` | `secret` | secret ID | `version` |
   | `secret.version_retired` | `secret` | secret ID | `version` |
   | `secret.retired` | `secret` | secret ID | none |
   | `secret.dek_rewrapped` | `secret` | secret ID | `version`, `old_key_id`, `new_key_id` |

   `runtime_config.seeded` is written once, by the process that inserts the first revision; today that insert leaves no event. Detail keys become lower case with underscores, because the chain's sanitizer refuses the current camel-case names.
4. **Content.** Details never hold secret values, ciphertext, wrapped keys, configuration documents, secret names or change notes. The checksum identifies the revision; the document and note stay in `runtime_config_revisions`.
5. **Actor.** The actor comes from the request context, as for every other event. Without one, the user ID the caller passes is kept, and zero means the system (seeding, agent signing keys).
6. **Access.** No new endpoint or permission. The events appear in `audit events`, `audit export`, `audit verify`, prune and anchors, which already need a human owner session, the same role that may change secrets and runtime configuration.
7. **Schema.** No data is carried over: the baseline schema is edited and its number raised, and databases are recreated, as for the other reshaping steps (review §10.4).
8. **Scope.** Not added: reads and resolution of secrets, process status reports, refused or failed changes, and the rewrap of Operation data. ADR-040's richer event export stays unbuilt.

## Consequences

- `audit verify` and the anchors cover runtime-configuration and secret changes. The limits of the chain stay: it is not proof against a database administrator without an anchor sink.
- Secret and configuration changes now take the workspace chain lock. A key rewrap appends one event per secret version in its own transaction, so a large rewrap competes with other audited writes while it runs.
- A fault in the chain or its lock now blocks secret and configuration changes, including the creation of system secrets. This is intended: no change without its event.
- Existing rows in `management_audit_events` are lost when the database is recreated. An operator who needs them copies them out first; the release note says so.
- Owners can prune these events like any other. Until now they were kept forever.
- Multiple workspaces would need an installation-level chain instead of §2.

## Alternatives considered

- **Chain `management_audit_events` separately:** a second head to verify, anchor and prune, with the same code twice.
- **Copy old rows into the chain:** they would be hashed at migration time, so the chain would vouch for history it never witnessed.
- **Keep both and write twice:** two sources that can disagree, and nothing reads the old one.
- **A workspace-less chain for installation-wide events:** a new chain, API and anchor shape while there is one workspace.
