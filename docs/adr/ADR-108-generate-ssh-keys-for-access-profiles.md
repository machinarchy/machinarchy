# ADR-108: Machinarchy can generate the SSH key of an access profile, and only the public half ever leaves the server

**Status:** Accepted 2026-12-17 (owner). Proposed by Claude from an owner idea of 2026-12-17.
**Date:** 2026-12-17
**Decides:** where the key of an `ssh-key` access profile may come from
**Amends:** ADR-102 (§2: one access profile form joins the web UI), ADR-083 (§3: a new audit action)
**Builds on:** ADR-026, ADR-027, ADR-029, ADR-054, ADR-055, ADR-056, ADR-064, ADR-097

## Context

- An `ssh-key` access profile pins a version of a secret that holds a private key (ADR-054). An owner makes the key elsewhere and uploads it: `access add --key-file` posts it to `POST /api/v1/secrets`, then creates the profile.
- So the private key exists as a file on a person's machine, where it may be copied, left without a passphrase or reused for other servers. Nothing shows that the server holds the only copy.
- A new user with no access profile must leave the browser, make a key and use the CLI before the first host can be added. That counts against the "first check in about five minutes" goal (ADR-102).
- Secrets are sealed under the root key and have no read-back (ADR-026, ADR-027, ADR-056). A person cannot resolve one, so a public key cannot be derived later on request.
- ADR-102 §2 keeps access profiles and secrets in the CLI for the first web UI release.

## Decision

### 1. Generating a key

When an owner creates an `ssh-key` access profile, the request may ask the server to generate the key (`generateKey` on `POST /api/v1/managed/access-profiles`). The request then names no credential; naming both is refused, as is `generateKey` for a password or agent profile.

The server makes an ed25519 key pair with the operating system's random source, with no passphrase. The private key goes only into a new secret of the SSH credential purpose, sealed as every secret is. It is not returned by any route, written to a log, put in an audit event, error or metric, or sent to the browser. If the profile cannot then be created, the server retires the secret.

Uploading an existing key stays available and does not change.

### 2. The public key

The public key and its SHA-256 fingerprint are not secret. They are stored with the secret version that holds the private key (a numbered migration, ADR-055), so they can be shown again without opening the secret. The create response and the profile read carry both for the pinned version.

The key's comment is `machinarchy-` plus the secret ID, never text a person typed.

The UI and CLI show the `authorized_keys` line and one command to run on the machine, signed in as the profile's user:

```sh
umask 077 && mkdir -p ~/.ssh && echo '<authorized_keys line>' >> ~/.ssh/authorized_keys
```

Machinarchy does not run it: installing the key is the owner's step, by whatever access they already have. Host key approval (ADR-029) does not change.

### 3. Rotation takes two steps

A new key that the hosts do not yet accept must not replace one they do.

1. **Rotate key** (`generateKey` on `POST /access-profiles/{id}/rotate-credential`) adds a new generated version to the profile's secret and returns its public key. The profile does not move: it still uses the old version.
2. After installing the new public key on the hosts, the owner pins the new version with the existing rotation (ADR-064), which checks a host. Pinning the old version again rolls back.

The owner removes the old line from `authorized_keys` and retires the old version. Machinarchy does neither.

### 4. Who, and the record

Owners only, as for any access profile or secret. Generating a version appends the usual `secret.created` or `secret.rotated` event and, in the same transaction, a new `secret.key_generated` event with the version and the public key's fingerprint.

### 5. The web UI

This amends ADR-102 §2 for one form: when adding a host and no access profile exists, an owner may create one with a generated key (user name, **Generate**, then the public key and command with **Copy**, then **Test connection**). Editing profiles, uploading keys, rotation and every other secret stay in the CLI. The form shows its CLI command (ADR-102 §3).

Since 2026-12-25 (owner) the form is there also when access profiles exist: picking one and making a new one are in the same place. For a key the person already has, it shows the CLI command that uploads it, and picks the profile when it appears. A private key still never goes through the browser.

## Consequences

- A generated private key has one home, the server's secret store. It cannot be exported, so moving to another tool means installing another key.
- Losing the database or the root key loses these keys, with no copy elsewhere; each host then needs a new one (ADR-046).
- Whoever can use the profile can sign in to every host that accepts its key, as today. The installed line carries no `authorized_keys` restrictions.
- Only ed25519 is generated. A host whose SSH server is too old to accept it needs an uploaded key.
- The command assumes a POSIX shell and the default `authorized_keys` path.
- Secret versions gain two non-secret columns, on SQLite and PostgreSQL.

## Alternatives considered

- **Upload an existing key only (today):** no new code, but it keeps a private key file on a person's machine and keeps the first host out of the browser.
- **Use the agent instead:** an agent has its own identity and needs no SSH key (ADR-059). It suits hosts where software may be installed, not the agentless SSH path.
- **SSH certificates:** the server signs short-lived user certificates and hosts trust its authority. Rotation and revocation are better, but every host's `sshd` must be configured and the server gains a signing authority to protect and recover. It deserves its own ADR, and generated keys do not block it.
- **Show the private key once for download:** brings back the file this decision removes, and breaks ADR-027.

## Owner decisions

- 2026-12-17: accepted as written, so rotation's first step is the `generateKey` flag on `rotate-credential` (§3), not a route of its own.
- 2026-12-25: "when add host we not only generate ssh key we also can select existing one"; §5 is wider by one paragraph.
