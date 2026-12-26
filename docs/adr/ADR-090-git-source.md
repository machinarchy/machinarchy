# ADR-090: The CLI publishes revisions from a Git commit; the server never contacts Git

**Status:** Accepted 2026-12-10 (owner; roadmap 80.2). Proposed in roadmap 80.1. Implemented (roadmap 80.3). The publish audit event shortens a path or repository longer than 256 characters; the revision keeps it whole.
**Date:** 2026-12-10
**Amended by:** [ADR-132](ADR-132-configuration-files.md) (2026-12-26, not built yet): §1, `--git` also takes the files that an item names
**Amended by:** [ADR-094](ADR-094-review-and-promotion.md) (2026-12-11): §2: a revision may record a review; §3: when `ifChanged` publishes
**Decides:** `docs/product/product-vision.md` H4 (Git source)
**Builds on:** ADR-037 (egress), ADR-076 (configurations and revisions), ADR-077 (strict documents), ADR-079 (secret references), ADR-083 (one audit trail)

## Context

- Teams keep Configuration documents in Git, but a revision records only who published it and a digest. Nobody can tell which commit it came from.
- H4 asks for an optional Git source with a commit reference on each revision. H8 later adds change review for that source.
- A server that reads Git needs outbound HTTPS or SSH to a Git host, a stored credential for it, a Git implementation (the server image is distroless and has none) and a loop or webhook to trigger it. ADR-037 denies outbound access by default.
- The CLI already publishes documents and runs where a checkout and its Git credentials exist: an operator's machine or a CI job.

## Decision

### 1. Push, not pull

The Git source is the CLI, run by an operator or a CI job inside a checkout:

```bash
machinarchy configs publish motd --file motd.yaml --git
```

`configs create` takes the same flag. The server stores no repository, polls nothing and receives no webhook.

`--git` takes an optional `--git-rev` (default `HEAD`). The CLI resolves it to a full commit ID and reads the document **from that commit**, never from the working tree, so the stored document is the one the commit holds. A path that the commit does not contain is refused, as is `--file -`. The CLI needs the `git` program; without it, only `--git` fails.

### 2. What a revision records

A revision may have a **source**, set when it is created and never changed:

| Field | Value | Rule |
|---|---|---|
| `commit` | full commit ID | 40 or 64 lowercase hexadecimal characters |
| `path` | the document's path in the repository | relative, `/`-separated, no `.` or `..` segment, at most 512 bytes |
| `repository` | where the repository is | at most 512 bytes, no control characters, no user information, query or fragment |

All three are required together. The CLI takes `repository` from the `origin` remote, or from `--git-repository`, and removes user information before sending it. The server refuses a value that still holds it, so a token in a remote URL is not stored.

The source is not part of the document or its SHA-256, so the same document has the same digest with or without one. It is stored in a new numbered migration (ADR-055), added to the publish audit event, returned with the revision by the API, shown by `configs show` and `configs revisions`, and kept as long as the revision's history is, including after the Configuration is deleted.

Revisions published without `--git`, and all earlier ones, have no source and say nothing about one.

### 3. Sync trigger

Publishing happens when someone runs the command, typically a CI job after a merge. So that the job can run on every merge, `publish --git` publishes nothing and succeeds when the latest revision already has the same document digest (in the API, `ifChanged`, answered with 200). That revision keeps its earlier commit.

Publishing still moves no assignment (ADR-076 rule 3). A commit reaches a Host only through the usual assignment change, plan and apply.

### 4. Credentials and egress

- Git credentials stay in the checkout's environment. The server never receives or stores one.
- The CLI publishes with the existing API authentication and permission (`inventory:write`). A document with a secret reference still needs an owner's login session (ADR-079 §2), so a CI token cannot publish it.
- The controller opens no new outbound connection. ADR-037 is unchanged.

### 5. Trust

The source is **a statement by the publisher**, not something the server verified. The server checks its format only. It cannot know that the commit exists, that it holds that document, or that anyone reviewed or signed it.

What the server does vouch for is unchanged: who published the revision, when, and the digest of the stored document. Anyone with repository access can check a source by hashing the canonical form of the file at that commit.

Rules about what may be published (protected branches, required review, signed commits) belong to the Git host and to the CI job that holds the token.

## Consequences

- A revision traces to its commit without new server configuration, secrets or network paths.
- Nothing syncs by itself. An installation without CI publishes by hand.
- A wrong or invented source is possible for anyone who may publish. The audit trail says who made the claim.
- Configurations whose documents hold secret references cannot be published by CI.
- H8 can build review integration in CI, or add a server-side source in a later ADR with its own egress and credential rules.

## Alternatives considered

- **The server polls a repository:** works without CI, but adds outbound access, a stored credential, a Git implementation, sync state and failure handling before any need is measured (vision §3, principle 8).
- **A webhook from the Git host:** same fetch and credential needs, plus an unauthenticated entry point to protect.
- **The server verifies commit signatures:** without fetching the repository it cannot tie a signature to the document, and it would need a key list to manage.
- **Read the working tree and require it to be clean:** a file that is ignored or changed between the check and the read would be recorded under a commit that does not hold it.
- **Put the source inside the document:** the digest would change with every commit, and the author of the file could not know its commit ID.
- **Record a branch or tag:** both move; the commit ID is enough to trace a revision.
