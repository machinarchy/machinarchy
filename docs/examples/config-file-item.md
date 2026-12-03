# Example: managing one file

**Accepted design (2026-12-03), not implemented** (roadmap 37.3). This page is meant to be read on its own. Details are in the [provider contract](../architecture-provider-contract.md).

Machinarchy would keep chosen files on Linux hosts as you declare them. You write a **configuration** (a list of items), **assign** one revision of it to hosts, read a **plan**, then **apply** it.

## You write

```yaml
apiVersion: machinarchy.io/config/v1
items:
  - id: motd
    type: file
    spec:
      path: /etc/motd
      content: "Managed by Machinarchy\n"
      mode: "0644"
```

| Field | Rule |
|---|---|
| `path` | Required, absolute, already clean (no `.`, `..` or doubled `/`). It identifies the item: two items may not manage the same path |
| `state` | `present` (default) or `absent`, which removes a regular file |
| `content` or `contentFrom` | Exactly one when `present`: the text, or a secret reference |
| `owner`, `group` | Default `root` |
| `mode` | A string, default `"0644"`; `"0600"` for secret content |

## You see the plan

The assignment starts in `detect` mode: it reports drift and changes nothing.

| Host | Item | Result |
|---|---|---|
| web-1 | `motd` | `compliant` |
| web-2 | `motd` | `drifted`: content differs, mode `0600` → `0644` |
| web-3 | `motd` | `failed`, `precondition_failed`: `/etc/motd` is a symbolic link |

The plan says that the content differs, not how. The current text, its size and its digest never leave the host, because the file may hold things a plan reader should not see.

## You apply it

`web-2` reports `changed`; applying again reports `unchanged`. If someone edited the file on `web-2` after the plan, the result is `failed`, `stale_plan`, and nothing is written.

## What the provider does

1. **Validate** the fields.
2. **Observe** whether the path exists, and its type, content digest, owner, group and mode.
3. **Compare** with what you declared.
4. **Apply**: write a temporary file beside the target, readable only by root; set owner, group and mode; flush it; rename it over the target; observe again.

A reader of the file sees the old or the new content, never part of one.

## What it refuses

| Situation | Result |
|---|---|
| The path is a directory, link or device | `precondition_failed` |
| The parent directory is missing (it is never created) | `precondition_failed` |
| A directory on the path is a link, or can be written by a user other than root | `precondition_failed` |
| The path is part of Machinarchy's executor (its binary, keys, allow list or state) | `not_allowed` |
| Unknown user or group | `precondition_failed` |
| The host has not allowed configuration tasks as root | The task is refused: `task_not_allowed_on_host` |
| The path is outside what the host allows for `file` items (for example only `/etc/myapp/`) | `not_allowed` |

## Limits

Text content only, up to 32 KiB. ACLs, extended attributes and security labels are not managed. Hard links to a replaced file keep the old content. No templates or per-host values.

## Questions for a reviewer

1. Is anything here surprising for a tool that writes files as root?
2. Is "content differs", without a text difference, enough to approve a change?
3. Is refusing directories that non-root users can write too strict for your hosts?
4. Which missing field or behaviour would stop you from using this?
