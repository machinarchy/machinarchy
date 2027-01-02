# ADR-066: Run output retention, export, and an approval step for broad or destructive runs

**Status:** Accepted 2026-12-01 (owner "start"; open questions answered with the proposed defaults, work split). Retention, export and approval implemented (roadmap 14.2)
**Date:** 2026-12-01
**Amended by:** [ADR-078](ADR-078-detect-and-enforce-modes.md) (2026-12-03): one approval per change
**Amended by:** [ADR-081](ADR-081-operations-carry-tasks.md) (2026-12-04): §3: approval rules apply per task
**Amended by:** [ADR-085](ADR-085-rollouts.md) (2026-12-10): one approval may cover Operations created later
**Amended by:** [ADR-119](ADR-119-finished-work-is-deleted-after-a-set-age.md) (2026-12-24): finished Operations may be deleted
**Amended by:** [ADR-122](ADR-122-accounts-one-person-set-up-count-as-one.md) (2026-12-25): §3: a different account is not enough while one of the two is new
**Extends:** ADR-061 (audit retention), ADR-060 (members), the Operations model (`runs:execute`, preview-bound targets hash)
**Amended by:** [ADR-123](ADR-123-second-factor-and-fresh-codes-for-owners.md) (2026-12-25, built 2026-12-26): §3: the only owner may confirm a held change with a fresh code
**Amended by:** [ADR-139](ADR-139-a-reader-asks-an-owner-starts.md) (2026-12-31, built 2027-01-01): §3, who can ask for a run that waits, and that the approval checks the right of its author again
**Amended by:** [ADR-140](ADR-140-one-webhook-tells-the-team.md) (2027-01-01, not built yet): §3, what waits for approval is also told by a message
**Amended by:** [ADR-141](ADR-141-a-run-tries-one-host-first-and-stops-after-failures.md) (2027-01-01, not built yet): §3: one approval covers a first host and the hosts that a person starts up to 24 hours later
**Amended:** 2026-12-30 (owner): §3: the program list also looks behind wrappers such as `sudo`; see the amendment at the end

## Context

Run results are stored with the Operation: `operations.spec_encrypted` and, per target, `operation_targets.output` (encrypted) plus `live` progress. Nothing deletes them: Operation rows and output grow without bound, and output can contain secrets printed by commands (AUDIT S-04), so keeping it forever is also a risk. There is no supported way to take a run's output out of the controller except reading it through the API. Separately, any caller with `runs:execute` can run any allow-listed program on any number of hosts after a preview and a typed confirmation; there is no second person or policy gate for broad or destructive runs.

## Decision

### 1. Output retention
1. A controller setting `MACHINARCHY_RUN_OUTPUT_RETENTION` (duration, default `0` = keep forever, unchanged behavior; minimum when set: 24h).
2. When set, a background sweep (same worker process as the Operation worker, at most one sweeper per database via a lease, like other scans) clears `operation_targets.output` and `live` and `spec` arguments of terminal Operations older than the retention. The Operation row, state, per-target state, exit code, error class, timestamps, actor and the audit events are kept: history stays, output goes. Running or `CancelRequested` Operations are never swept.
3. A cleared target reports `output_expired` (new field on the target, not an error). Reads return empty output plus that marker.
4. Each sweep records one chained audit event (counts and the cutoff time, no content) and a metric `machinarchy_run_output_swept_total`.
5. Owner-only `POST /operations/prune` is **not** added: retention is configuration, not an interactive deletion (unlike audit prune, ADR-061, which owns evidence). Deleting Operation rows is out of scope.

### 2. Output export
1. `GET /operations/{id}/export` returns a single document (JSON, or NDJSON with `?format=ndjson`) with the Operation metadata, per-target state/exit code and stdout/stderr, subject to the existing redaction rules: callers without `runs:execute` get no output (as `redactOperation` does today).
2. Size is bounded by the existing per-target output caps; the response states `truncated` per stream. No new storage.
3. CLI: `machinarchy run export ID [--output FILE]` (the file is created `0600`; refuses to overwrite without `--force`). Exporting is audited (one event: operation id, actor, bytes; no content).
4. Export of an expired target returns the `output_expired` marker, never partial data.

### 3. Approval step for broad or destructive runs
1. A policy, set by owners (`MACHINARCHY_RUN_APPROVAL_*`, bootstrap config first; runtime config later): a run **requires approval** when its target count exceeds `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS` (default `0` = off) or its program is in `MACHINARCHY_RUN_APPROVAL_PROGRAMS` (default empty).
2. A run that requires approval is created in a new Operation state `PendingApproval` and is not queued. The preview already returns the targets hash; the approval binds to that hash and to the argv, so changing either invalidates it.
3. A different user holding a new permission `runs:approve` (owner only by default; no self-approval, even for an owner) approves or rejects with `POST /operations/{id}/approve|reject`. Approval expires after `MACHINARCHY_RUN_APPROVAL_TTL` (default 1h) and then the Operation becomes `Cancelled` with reason `approval_expired`.
4. Initiator, approver, decision and targets hash are chained audit events. Approving requires the same typed confirmation as `run`.
5. CLI: `machinarchy run` prints that approval is needed and the Operation ID; `machinarchy run approve|reject ID`.
6. With the policy off, nothing changes: no new state is reachable.

### 4. Compatibility and migration
Migration adds a nullable `output_expired` flag on `operation_targets` and widens the `operations.state` check with `PendingApproval` (SQLite and PostgreSQL migrations, with the migration tests). All new API fields are additive; the API and CLI contracts for existing runs are unchanged when the settings are at their defaults.

## Alternatives considered
- **Delete Operation rows after retention:** loses the run history and the link from audit events to a run. Rejected; output is the sensitive part.
- **Export through the audit export:** output is not audit evidence and would have to enter the hash chain. Rejected.
- **Approval by any second `runs:execute` holder:** weak control, since the approver could be the initiator's alias. A separate permission keeps it explicit.
- **Always require approval:** breaks single-operator use. Off by default.
- **External workflow/approval tool:** deferred to roadmap Phase 16 (only on measured need).

## Consequences
- Operators who set nothing see no change; disk growth of run output stays their responsibility until they set a retention.
- A new Operation state and permission widen the API surface and must be covered by authorization negative tests (self-approval, wrong hash, expired approval, approver without `runs:approve`, worker never picking up `PendingApproval`).
- Retention removes output the owner may later want: export must happen before expiry; the runbook says so.
- Not covered: per-target output size quotas, encrypted-at-rest export files, and notification of pending approvals (polling or `run list --pending` only).

## Implementation notes
The sweep (section 1.2) marks each finished run it looked at in `operations.output_swept`, so it looks at a run once, however long the history is (109.7, migration 000052). There is no lease: a second sweeper finds nothing left to do.

Export (step 14.2, part 2) deviates from section 2: JSON only (no NDJSON), the CLI form is `machinarchy run ID --export FILE|-` with `--force` (the `run` command is mode-based, so no `run export` subcommand), and a run that has not finished answers 409. The response is the finished Operation as stored (`{exportedAt, operation}`), so size follows the existing per-target output caps. The audit event is recorded before the data is returned; an export that cannot be recorded is refused.

Approval (part 3) follows section 3 with these differences: configuration is `MACHINARCHY_RUN_APPROVAL_MIN_TARGETS` (more than N hosts), `_PROGRAMS` and `_TTL`; the permission is `runs:approve` (owner-only); the binding to the targets hash is inherent, since an Operation's targets and arguments are immutable once stored; the run waits in the new state `PendingApproval` (migration 000008, which rebuilds `operations` on SQLite; now part of baseline 000017 (ADR-055)) with its record in `operation_approvals`; expiry is a 30-second sweep by the Operation worker, and a late approval cancels instead of approving; the CLI is `run ID --approve|--reject` and a held `run` exits 10; agent capability runs were not held at first (they are since ADR-069 section 3); initiators can still cancel their run.

## Owner decisions (2026-12-01)
The four questions below were answered with the proposed defaults: configuration-only retention, `runs:approve` owner-only, approval TTL 1h, and the work split into retention + export first, approval second. The proposed `spec` argument clearing in section 1.2 is **not** part of the first version: only output is cleared.

## Open questions (answered above under Owner decisions)
1. Is configuration-only retention (no interactive prune) acceptable?
2. Should `runs:approve` be owner-only, or a role of its own?
3. Default for `MACHINARCHY_RUN_APPROVAL_TTL` (proposed 1h) and whether the approval policy should be runtime-configurable in the first version.
4. May the work be split: retention + export first, approval second?

## Amendment, 2026-12-30 (owner decision): the program list looks behind wrappers

Amends §3.1. Testing by hand found the fault: with `MACHINARCHY_RUN_APPROVAL_PROGRAMS=systemctl`, the run `sudo -n systemctl restart nginx.service` started at once, because the list was matched only against the first word of the command and its base name.

### The rule

1. **The list is matched against every program found in the command line**, each as written and as its base name: the first word, then the program behind each wrapper, however deep they are nested. The wrappers are `sudo`, `doas`, `env`, `nice`, `ionice`, `timeout`, `nohup`, `setsid`, `time`, `xargs`, `systemd-run` and `busybox`. Their options, values and `NAME=value` words before the program are skipped, as in `sudo -u root`, `env A=B` and `timeout -k 5 30s`.
2. **When a list is set and the program cannot be told, the run waits**, whatever the list names:
   - a shell (`sh`, `bash`, `rbash`, `dash`, `zsh`, `ksh`, `ash`, `hush`, `csh`, `tcsh`, `fish`) runs a string, as in `sh -c`;
   - `sudo`, `doas` or `systemd-run` is asked for a shell (`sudo -i`, `-s`), which expands `$` in the command;
   - `systemd-run` is given `$` in the command, which it expands, or an `Exec…` property, which starts a program of its own;
   - `su` or `runuser` is given more than the user to become;
   - a wrapper has an option that the code does not know, since its value could pass for the program;
   - `xargs` can take the program from its input: `-I` puts input in the place of a program, or a wrapper or shell stands behind it (`xargs sudo`).
3. **It holds for typed runs, templates, schedules and workflow steps**, since all of them ask the same function (`TaskSpec.NeedsApproval`).

The change only adds approvals. Listing a wrapper itself, such as `sudo`, works as before. With no program list nothing changes.

### What it does not do

- It is not a sandbox. A script, or a program that the code does not name (such as `flock`, `stdbuf`, `chroot`, `nsenter`, `unshare`, `setpriv`, `watch`, `find -exec`, `ssh` or `python3 -c`), can still start a listed one without approval. List that program too if it matters.
- The approval rules of phase 149 are not built here.

### Alternative considered

- **Reuse the CLI's `caution.json`,** which looks behind wrappers for the "Careful" hint: rejected. The domain must not import the CLI, and a hint may guess where approval must fail closed. The wrappers are therefore listed again in `internal/domain/resource/approval_wrappers.go`.
