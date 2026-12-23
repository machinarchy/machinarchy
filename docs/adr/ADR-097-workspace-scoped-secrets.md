# ADR-097: A secret belongs to one workspace, and its ciphertext binds that workspace

**Status:** Accepted 2026-12-22 (owner, roadmap 120.1). Proposed 2026-12-11 (roadmap 87.3). Records what shipped in roadmap 61.1 (#151, v0.38.0, migration `000045`).
**Date:** 2026-12-11
**Decides:** the workspace boundary of the Secret Store, left open by ADR-026, ADR-027 and ADR-083 §2
**Amends:** ADR-083 (§2: secrets are no longer installation-wide; their audit events still go to the default workspace's chain)
**Builds on:** ADR-026 (envelope encryption, associated data), ADR-027 (references, no read-back), ADR-083 (one audit trail)

## Context

- ADR-026 binds a secret's identity and purpose into the associated data (AAD) but not its workspace. ADR-027 says nothing about workspaces. ADR-083 §2 calls secrets installation-wide.
- Until 0.38.0 nothing stopped a second workspace from naming another workspace's secret. Only the default workspace exists in practice, so the gap was latent, not exploited.

## Decision

### 1. Ownership and lookup

- `secret_metadata` and `secret_versions` carry `workspace_id` (migration `000045`, `NOT NULL`, default 1). Existing rows belong to the default workspace.
- Every read and change takes the caller's workspace. A secret of another workspace is reported as not found, as if it did not exist. A reference resolves only inside the workspace of the Access Profile or Configuration that holds it.
- System secrets, such as agent signing keys, are installation-wide and live in the default workspace.

### 2. Ciphertext binds the workspace

- New values use AAD v3: the workspace ID is part of the AAD of both the wrapped data key and the sealed value, next to the secret ID, version, key ID and purpose. A row copied to another workspace cannot be opened.
- v1 and v2 rows still open. They do not bind the workspace until a key rewrap re-seals them as v3 (the data key is re-wrapped and the value re-encrypted in the same step). Key rotation covers all workspaces in one pass.
- Unsupported AAD versions fail closed.

### 3. What stays installation-wide

- Secret names are unique across the installation, not per workspace.
- Secret audit events go to the default workspace's chain (ADR-083 §2 still holds for events).
- Key rotation and the keyring are installation-wide.

## Consequences

- Multiple workspaces are still not offered. This ADR makes the boundary safe to cross later; it does not open it.
- A release before 0.38.0 cannot open v3 secrets. Upgrade all replicas together and rewrap only afterwards (`docs/operator/maintenance.md`, `docs/operator/upgrade-notes.md`).
- Until a rewrap, v1/v2 rows are protected by the lookup rule (§1) but not by their ciphertext.
- A second workspace would need per-workspace secret names (or a name prefix) and an installation-level audit chain (see ADR-083 consequences).

## Alternatives considered

- **Keep secrets installation-wide:** simplest, but any future workspace could reference every secret.
- **Scope by lookup only, leave the AAD alone:** a database-level copy between workspaces would still decrypt; binding the workspace costs one AAD version.
- **Re-encrypt every old row in the migration:** a migration cannot reach the key provider; the rewrap already walks every row.
- **Per-workspace keys:** more isolation, more key management; one keyring is enough while one workspace exists.
