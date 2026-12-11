# ADR-079: Configurations hold secret references only; values are resolved per Host at dispatch and never stored

**Status:** Accepted 2026-12-03 (owner; roadmap 37.4). Proposed in roadmap 37.2. Implemented; see the index row for releases.
**Date:** 2026-12-03
**Amended by:** [ADR-100](ADR-100-production-requires-agent-client-certificates.md) (2026-12-11): agents from 0.2.0 present a client certificate, and production requires it by default
**Decides:** `docs/product/product-vision.md` D9 (secrets in configuration)
**Builds on:** ADR-038 (purpose-bound resolution), ADR-054 (owner-only binding), ADR-069 (agent client certificates), ADR-072 (masking), ADR-075 (executor), ADR-076 to ADR-078 (configuration model)

## Context

- Items will need passwords, keys and tokens, for example as file content.
- Revisions are kept, exported and read by more people than may use a secret. Agent commands are persisted and may pass through a broker.
- Whoever can send a secret to a Host they control can read it. Targets follow labels, which `inventory:write` can change.

## Decision

### 1. Reference form

A field that a type's schema marks as secret-capable accepts a reference instead of a value:

```yaml
contentFrom:
  secret: {id: <secret id>, version: 3}
```

- The version is pinned. A rotated secret reaches hosts through a new revision and a moved assignment.
- Only secrets created with the new purpose `configuration-item` may be referenced. SSH credentials, signing keys and runtime-configuration secrets never can.
- No value is substituted into a string; a reference replaces a whole field.
- Machinarchy cannot detect a secret typed as an ordinary value. The documentation says so.

### 2. Who may use a secret

- Publishing a revision with a secret reference is owner-only.
- Creating an assignment for such a revision, or changing its revision, mode, targets or `maxTargets`, is owner-only.
- Such an assignment is bound to the **exact Hosts** an owner accepted. A Host that later matches the rule gets nothing from it, secrets or otherwise, until an owner accepts the new list. This is stricter than ADR-078 §3.
- A change to the accepted Host's connector, endpoint, trust material or agent binding needs acceptance again.

### 3. Resolution and delivery

- Revisions, plans, Operation task inputs, persisted agent commands, the outbox and broker messages hold references only.
- A value is resolved in memory for one Host, Operation and secret version, under ADR-038, and each resolution is audited without the value.
- **SSH:** sent on stdin with the task over the pinned channel (ADR-029).
- **Agent:** the agent asks the gateway for the values of a command it holds, over its connection. The gateway answers only for that agent, that unexpired command and the references the command names, and only when the agent presented its client certificate (ADR-069). With either delivery engine, values never enter the database or a broker.
- **Values are bound to the signed task.** The task carries, for each reference, a random 32-byte salt and `SHA-256(salt || value)`. The executor and the root service refuse a value that does not match. Otherwise whoever controls the agent account or the SSH login could swap a value and have root write it to a path the controller chose.
- The executor holds values in memory, passes them to the root service with the task when needed (ADR-075 §4), and writes them nowhere except the item's own target. They are not in its ledger, state directory or logs.
- If a value cannot be resolved or delivered, the item is refused. There is no cached or default value.

### 4. Plans, results and masking

- A secret-backed field shows only `changed` or `unchanged`: never the value, its length or a plain hash of it or of content that holds it.
- Fingerprints are keyed for every item (provider contract §2), so they cannot be used to guess a value.
- Results and errors are masked for the resolved values as in ADR-072 §2, and providers do not echo them.
- A provider writes secret-backed content readable only by its owner by default and refuses a world-readable mode.

## Consequences

- Observing a secret-backed item needs the value, so `detect` resolves secrets at every interval and the audit grows accordingly.
- Root on the target Host, the agent account and the SSH login account can read the values sent to that Host. Anyone allowed to run a program there that reads the file can too.
- Someone who can read a stored command can test guesses against its salted digests. This matters only for low-entropy values; the documentation says to use generated secrets.
- Agent hosts need client certificates for these items. Agents present one from 0.2.0 (ADR-069, ADR-100).
- Fleet-wide secret rotation costs a revision and an owner acceptance.
- A new secret purpose and a gateway message need a migration and a protocol release.

## Alternatives considered

- **Values inline, encrypted with the revision:** copies the secret into every revision, export and backup.
- **Resolve when the revision is published:** same copies, and rotation would not be visible.
- **Latest version:** a rotation would change hosts without a revision or approval.
- **Value inside the signed command:** simplest, but persists it and shows it to the broker.
- **Encrypt each value to the agent's key:** allows delivery by either engine, but needs a second key and still stores ciphertext. Possible later.
- **Hosts fetch from an external secret manager:** needs a second identity and policy system on every Host; deferred until needed.
