# ADR-064: Credential rotation for Access Profiles and a stability promise for Host reasons

**Status:** Implemented (owner approved 2026-11-28, step 12.3)
**Date:** 2026-11-28
**Extends:** ADR-054 (Access Profiles, version-pinned SecretRefs), ADR-038 (secret resolution)

## Context

Access Profiles already hold a `SecretReference{ID, Version}` (ADR-054), and the Secret Store already versions secrets: `POST /secrets/{id}/rotate` appends a new version, `machinarchy secret rotate` exists, and root-key rewrap exists. What is missing is the step between them. A profile pins one version, so after `secret rotate` the hosts keep using the old version until someone edits the profile by hand; nothing says which profiles still use an old version, the old version is never retired on purpose, and a failed rotation shows up only as `AuthenticationFailed` on a Host. `docs/operator/threat-model.md` and ROADMAP Phase 3 list "credential references and rotation" as not done.

Separately, the Host `Ready` reason names (`docs/operator/runbook.md`, "Host condition reasons") are matched by scripts and dashboards, but the runbook says no stability promise exists.

## Decision

1. **Keep SecretRefs as they are.** No new reference type and no external secret manager (Vault, cloud KMS) in this step. The secret provider seam (`KeyProvider`) already covers key custody; external stores can be a later ADR.
2. **One rotation action.** `POST /access-profiles/{id}/rotate-credential` (owner, human) with `{expectedRevision, secretVersion}` creates a new profile revision pinned to a named version of the same secret, after checking that the version exists, is not retired, and has the profile's purpose. CLI: `machinarchy access rotate NAME [--version N]` (default: the secret's newest version). Same optimistic-concurrency rule as `UpdateAccessProfile`. Queued and running Operations keep the revision they captured (ADR-054); new work and reconciliation use the new one.
3. **Verify before commit of intent.** The command ends by running `hosts check` on a bounded sample (default 1, `--check-all` for every host bound to the profile) and reports per-host results. A failing check does not roll the revision back (rollback is another `access rotate --version OLD`), but the command exits non-zero and says which hosts failed. The old version stays valid until retired, so rollback works.
4. **Retiring old versions is explicit.** `machinarchy secret retire-version ID VERSION` (owner) is refused while any current profile revision, or any non-terminal Operation target snapshot, still pins that version. `access show` and `secret versions` list the profiles that pin each version. Nothing is retired automatically.
5. **Audit.** One chained event per rotation (`access.credential_rotated`: profile id, old and new revision, secret id, old and new version; no values) and one per version retirement. Secret resolution audit from ADR-054 is unchanged.
6. **Stability promise for Host reasons.** The reason names in `docs/operator/runbook.md` are a public contract within a major version: names are added, never renamed or repurposed; a name is removed only after one release in which it is documented as deprecated. `message` text is not part of the contract. A test pins the set against `internal/hostaccess/access_checker.go` and `check` output so a rename fails CI, and the runbook and `docs/operator/threat-model.md` state the promise.
7. **Out of scope.** Scheduled or automatic rotation, rotating the credential on the remote host itself, agent-host credentials (agents authenticate with their own enrolment), per-token rotation, and the 12.4 network policy work.

## Consequences

- One new endpoint, one CLI command, one more secret-version check, two audit event types, and a contract test for reasons. No new dependency and no schema change expected (profile revisions already exist; the "who pins this version" query reads current revisions and operation snapshots).
- Rotation stays a human, owner-only act. Operators cannot rotate.
- Until a version is retired, an old credential remains decryptable; the runbook tells operators to change the password or key on the host and then retire the version.

## Alternatives considered

- **Auto-repoint profiles when a secret is rotated:** removes a step but silently changes what many hosts authenticate with, contradicting ADR-054's pinned, reviewable revisions.
- **Reference by secret ID only (latest wins):** simplest, but loses pinning and rollback and weakens operation snapshots.
- **External secret manager now:** larger blast radius and new credentials in the controller; deferred.
- **Freeze reason names by never adding any:** too rigid; add-only is enough for scripts.
