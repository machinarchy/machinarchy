# ADR-093: A baseline pack is a built-in Configuration, and a compliance report reads what drift checks observed

**Status:** Accepted 2026-12-11 (owner; roadmap 83.6). Proposed in roadmap 83.5. Implemented in roadmap 83.2 and 83.3.
**Date:** 2026-12-11
**Decides:** `docs/product/product-vision.md` H7 (compliance and baselines)
**Builds on:** ADR-076 (configurations and assignments), ADR-077 (document format), ADR-078 (detect and enforce modes), ADR-089 and ADR-092 (Config Policies)

## Context

- H7 asks for small security baseline packs, compliance reports per Host and environment, and remediation only through plan and apply. Exit check: the report shows pass or fail per check with evidence.
- H7 says "baseline packs as policies". A Config Policy limits what a configuration may declare. It reads no Host (ADR-089 §2), so it cannot show that a Host passes anything.
- Drift checks already observe each item on each Host and classify it as compliant, drifted or not observed (ADR-078 §1).
- The first checks, chosen for Debian and Ubuntu: no SSH root login, no SSH password login, no telnet server, audit logging on. The existing item types can express them.

## Decision

### 1. A pack is a built-in list of checks, each made of ordinary items

A **baseline pack** ships with the controller. It has a name and a list of **checks**; each check has an ID, a title, a statement of what it does not prove, and one or more configuration items (ADR-077). A pack is **not** a Config Policy: this departs from the wording of H7.

| Pack | Check | Items | Does not prove |
|---|---|---|---|
| `debian-base` | `no-telnet-server` | `package` `telnetd` absent | that no other telnet server is installed or running |
| `debian-base` | `audit-logging` | `package` `auditd` present; `service` `auditd.service` running and enabled | which events are audited |
| `debian-ssh` | `ssh-no-root-login` | `file` `/etc/ssh/sshd_config.d/00-machinarchy-root-login.conf` with `PermitRootLogin no` | what the running `sshd` does |
| `debian-ssh` | `ssh-no-password-login` | `file` `/etc/ssh/sshd_config.d/00-machinarchy-password-login.conf` with `PasswordAuthentication no` | what the running `sshd` does, or that no other login method asks for a password |

Both files are owned by `root:root` with mode `0644` and hold exactly that one line.

The SSH checks are a pack of their own so that adopting `debian-base` never changes how anyone logs in.

### 2. Using a pack is using a Configuration

`machinarchy compliance packs show NAME` prints the pack as a configuration document. The operator publishes it with `machinarchy configs` and creates an assignment for the Hosts it should cover, in `detect` mode unless they choose otherwise. Nothing is installed, assigned or applied automatically.

The operator may remove checks from the document or add items of their own. A removed check is reported as `unknown`.

### 3. A result comes from an observation, never from a declaration

For a Host and a check, the report looks for assignments whose configuration revision holds each of the check's items with the **same type and the same canonical spec**. Item IDs and names do not matter; an edited spec does not match.

The evidence for an item is the latest drift check of such an assignment.

| Result | When |
|---|---|
| `fail` | At least one item was observed `drifted` |
| `pass` | No item failed, and every item was observed `compliant` |
| `unknown` | Anything else |

Only a current observation counts: made for the assignment's present version, and started less than 24 hours ago. Every `unknown` has one reason:

| Reason | Meaning |
|---|---|
| `not_assigned` | No assignment that matches the Host holds the item |
| `not_observed` | No drift check yet, the check is still running, or its results were cleared by output retention |
| `stale` | The observation is older than 24 hours, or the assignment changed since |
| `error` | The Host or item could not be observed (unreachable, refused by the root service's allow list, conflict, excluded); the error class is shown |
| `unsupported_platform` | The Host's facts do not say Debian or Ubuntu |

The platform is tested first, because "package `telnetd` is absent" is also true on a system that names its telnet server differently.

### 4. The report

- `GET /api/v1/managed/compliance-report?pack=NAME`, with `environment` or `host` to narrow it. CLI: `machinarchy compliance report NAME [--environment E | --host H]`.
- Per Host and check: the result, what it does not prove, and for each item the assignment, configuration revision, plan, Operation, observed status or error class, and observation time.
- A summary per environment counts `pass`, `fail` and `unknown` for each check. `unknown` is never added to `pass`.
- It is computed when read. It stores nothing, creates no plan or Operation and contacts no Host.
- It needs `inventory:read` and `operations:read`, as drift does (ADR-078 §3).
- It holds item IDs, statuses and error classes only: no file content, changes, messages or secret values.
- Hosts are paged, at most 100 per answer. At most 200 assignments are read, as for the drift of one Host; if there are more, the report says it is incomplete and gives no `pass`.

### 5. Remediation is a normal plan and apply

The report changes nothing and has no "fix" action. To remediate, the operator plans and applies the pack's assignment, or sets it to `enforce`. Approval, allow lists, protected environments and enforcing Config Policies apply unchanged; a Config Policy that forbids `/etc/ssh` also forbids the SSH pack.

### 6. The SSH pack can lock people out

- `ssh-no-root-login` stops every SSH login as root, including Machinarchy's on a Host whose Access Profile connects as root.
- `ssh-no-password-login` stops every SSH login by password, including Machinarchy's where the Access Profile uses one.
- An apply writes the file but does not reload `sshd`, since a `service` item has no reload. The change takes effect at the next reload or reboot, possibly long after the apply that caused it.

The user documentation and `compliance packs show` for `debian-ssh` say this before the document, and say to confirm a non-root, key-based login on every target first. The controller does not check it.

### 7. Schema

No migration and no change to the agent protocol.

## Consequences

- A pass means "these files, packages and services were observed in this state", not "this Host is secure". For SSH it does not show that `sshd` has loaded the setting. The file names start with `00-` on the assumption that the distribution's `sshd_config` includes that directory first; a changed `sshd_config` can ignore them.
- A Host is `unknown` until someone assigns the pack to it. The report shows coverage gaps and does not close them.
- A Host already managed to the wanted state by different items (for example the same setting in another file) is not recognised.
- If a release changes a pack's items, existing assignments stop matching until the operator publishes the new document. The release notes must say so.
- Operators cannot define packs of their own.

## Alternatives considered

- **Packs as Config Policies, with new checks that read Hosts:** matches the wording of H7, but gives policies a second job, desired state, with its own observation, storage and schedule, all of which assignments already have.
- **Config Policies that require an assignment to declare the items:** proves what was written down, not what a Host has.
- **Run a command on each Host for the effective setting (`sshd -T`):** stronger evidence for SSH, but needs a new task and root allow list entry. Reconsider if the file check proves too weak.
- **Match items by ID:** simpler, but an edited spec would still pass.
- **Install and assign packs automatically:** changes what Hosts are asked to do without anyone choosing it.
- **Operator-defined packs:** needs a resource, access rules and versions of its own, with no measured need (vision §3, principle 8).
- **Store reports for history:** useful for audits, but H7's exit check does not need it.
