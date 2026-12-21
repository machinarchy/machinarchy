# ADR-083: One audit trail; configuration and secret changes join the chain

**Status:** Accepted 2026-12-05 (owner, as revised). Proposed in roadmap 45.1. Implemented 2026-12-05 (roadmap 45.2)
**Date:** 2026-12-05
**Amends:** ADR-040 (what the chain covers), ADR-061 §7 and ADR-063 §7 (both leave management audit events out)
**Amended by:** [ADR-097](ADR-097-workspace-scoped-secrets.md) (2026-12-11): secrets are scoped to a workspace; their events stay on the default chain; [ADR-108](ADR-108-generate-ssh-keys-for-access-profiles.md) (2026-12-17): §3, a `secret.key_generated` action
**Background:** `docs/history/architecture-review-cm.md` finding F9, §7 step R7

## Context

- `audit_events` is append-only, hash-chained per workspace, readable and verifiable through `/api/v1/audit`, prunable behind a checkpoint (ADR-061) and anchored outside the database (ADR-063).
- `management_audit_events` holds runtime-configuration and Secret Store changes. It has no hash and no triggers, records only a user ID (no username, API token, request ID or entry point), and nothing reads it: no API, CLI command or export. A database writer can change or delete its rows unnoticed.
- The changes it holds are among the most sensitive in the installation, and ADR-040 already names secret lifecycle and security configuration changes as evidence to anchor.
- Seeding the first runtime-configuration revision writes no event at all, and a rollback is recorded as an ordinary publish: the "rollback to revision N" text is only in the revision's change note.

## Decision

1. **One table.** The management store writes to `audit_events` through the same appender as the other stores, inside the transaction of the change. If the event cannot be written, the change rolls back, as it does today. `management_audit_events` is removed.
2. **Workspace.** Runtime configuration and secrets are installation-wide. Their events go to the chain of the default workspace (ADR-0003), as agent and signing-key events already do.
3. **Events.**

   | Action | Target type | Target ID | Details |
   |---|---|---|---|
   | `runtime_config.seeded` (new) | `runtime_config` | revision | `revision`, `schema_version`, `checksum` |
   | `runtime_config.published` | `runtime_config` | revision | `revision`, `schema_version`, `checksum`; `restored_from` (new) on a rollback |
   | `secret.created` | `secret` | secret ID | `version`, `purpose` (new) |
   | `secret.rotated` | `secret` | secret ID | `version` |
   | `secret.version_retired` | `secret` | secret ID | `version` |
   | `secret.retired` | `secret` | secret ID | none |
   | `secret.dek_rewrapped` | `secret` | secret ID | `version`, `old_key_id`, `new_key_id` |
   | `secret.key_generated` (ADR-108) | `secret` | secret ID | `version`, `fingerprint` (the public key's; never the key) |

   - `runtime_config.seeded` is written once, by the process that inserts the first revision, under the entry point `bootstrap`.
   - `restored_from` is the revision a rollback copied, so a rollback is visible without reading the change note.
   - `purpose` tells an owner's secret from a system one (for example an agent signing key); it is a fixed name, not a value.
   - Detail keys become lower case with underscores, because the chain's sanitizer refuses the current camel-case names.
4. **Content.** Details never hold secret values, ciphertext, wrapped keys, configuration documents, secret names or change notes. The checksum identifies the revision; the document and note stay in `runtime_config_revisions`.
5. **Actor.** The actor comes from the request context, as for every other event, so these events gain the username, API token, request ID and entry point. Without one, the user ID the caller passes is kept, and zero means the system (seeding, retiring an unused system secret).
6. **Access.** No new endpoint or permission. The events appear in `audit events`, `audit export`, `audit verify`, prune and anchors. `audit:read` is held by owners only and the routes refuse API tokens, which matches who may change secrets and runtime configuration.
7. **Anchors.** No change: the anchor job already covers every workspace that has events, the default one included.
8. **Schema.** No data is carried over. The baseline drops the table and its number is raised, so existing databases must be recreated, as for the other reshaping steps (review §10).
9. **Scope.** Not added: reads and resolution of secrets, process status reports, refused or failed changes, and the rewrap of Operation data. ADR-040's richer event export stays unbuilt.
10. **Proof.** Contract tests on SQLite and PostgreSQL show that each change in §3 appends its event in the same transaction, that `audit verify` fails after one of these events is edited, that no detail holds a secret value, name or note, and that a failed append leaves the change undone. `docs/operator/threat-model.md` lists the new events.

## Consequences

- `audit verify` and the anchors cover runtime-configuration and secret changes, with the same limit as every other event: without an anchor sink the chain is not proof against a database administrator.
- Secret and configuration changes now take the workspace chain lock and read the chain head. A fault there blocks them, including the creation of system secrets such as agent signing keys.
- A key rewrap appends one event per secret version, each in its own short transaction, at most 256 per call. A large rewrap competes with other audited writes while it runs.
- Upgrading means recreating the whole database, not only losing these rows. An operator who needs the old management events copies them out first; the release note says so.
- Owners can prune these events like any other. Until now nothing removed them, but nothing protected them either.
- Multiple workspaces would need an installation-level chain instead of §2.

## Alternatives considered

- **Chain `management_audit_events` separately:** a second head to verify, anchor and prune, with the same code twice.
- **Copy old rows into the chain:** they would be hashed at migration time, so the chain would vouch for history it never witnessed.
- **Keep both and write twice:** two sources that can disagree, and nothing reads the old one.
- **A workspace-less chain for installation-wide events:** a new chain, API and anchor shape while there is one workspace.
- **A forward migration that drops the table:** existing databases would keep their data, but it breaks the one-baseline rule, and roadmap 47.3 rebuilds the baseline in the next phase anyway.
- **One summary event per rewrap call:** fewer events, but no record of which secret versions moved to which key.
