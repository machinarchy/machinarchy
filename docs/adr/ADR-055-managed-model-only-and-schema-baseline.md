# ADR-055: The managed resource model is the only host model; the schema is one baseline

**Status:** Accepted (owner decision, 2026-11-17; implemented 2026-11-18)

## Context

Two host models existed side by side: the SSH-shaped legacy `hosts`/`jobs`/`runs` stack with its own API, CLI commands, in-API executor and duplicated SQL adapters, and the connector-neutral managed model (`managed_hosts`, Access Profiles, Operations). Every feature had to pick one, and most audit findings (AUDIT A-01 to A-03, A-06, A-08, A-12) were consequences of the split. The project is in development and has no external API clients or data worth migrating.

## Decision

- The managed model is the only host model. The legacy API (`/api/v1/hosts*`, `/runs*`, `/fleet`, `/jobs`, `/history`), services, domain types and tables are deleted without a compatibility facade. The CLI uses `/api/v1/managed`.
- The 14 per-dialect migrations are squashed into one baseline per dialect. During development the baseline may be squashed again; the migrator refuses a database from an older chain (`store.ErrIncompatibleSchema`) and it must be recreated.
- Both dialects store timestamps as RFC 3339 text and share one store implementation per area (`store/accounts`, `store/resources`, `store/management`).

## Consequences

- Existing development databases must be deleted (SQLite) or dropped (PostgreSQL).
- ADR-0004 (legacy command execution) and the legacy-host parts of ADR-009/ADR-010 are superseded; ADR-052 (expand/contract upgrades) applies again from the first release with real data, not during development.
- After the first production release, schema changes go through additive migrations on top of the baseline.

## Amendment, 2026-12-04 (owner decision)

- The project is still in development, although 0.2.x releases exist. Schema changes go into the baseline; no additive migrations are added until the owner ends this stage. Releases do not upgrade earlier databases.
- Each baseline change raises the version number in its file name (`000011_baseline.up.sql` folds in the former migrations 2-10). The migrator tracks only version numbers, so without a new number an older database would be accepted with tables or columns missing.


## Amendment, 2026-12-05 (owner decision)

Replaces the amendment of 2026-12-04.

- Baseline `000017` is frozen. A schema change adds a numbered migration (`000018_<name>.up.sql` and up) for both SQLite and PostgreSQL; shipped migration files are never edited, renumbered or folded together.
- A database at version 17 or later is upgraded in place at startup. A database at an earlier version is still refused and must be recreated.
- There is no downgrade: a build refuses a database that records a migration it does not ship.
- A schema change is a breaking change only when it removes or reshapes something an operator or client relies on, not because it changes the schema.
- This does not by itself promise the expand/contract rolling upgrades of ADR-052.
