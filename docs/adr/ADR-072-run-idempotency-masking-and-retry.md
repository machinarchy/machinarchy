# ADR-072: Idempotency keys, output masking and opt-in retry for runs

**Status:** Accepted 2026-12-03 (owner, as proposed; roadmap 31.2). Implemented so far: the idempotency key (§1, roadmap 31.3) and output masking (§2, roadmap 31.4). Retry (§3) is implemented (roadmap 31.5). Details settled there: the execution policy and the current profile revision are also checked before each further attempt; a refusal at that point keeps the last attempt's result; an unavailable credential is not retried; `--retry N` is the total number of attempts and the CLI's default backoff is 5 s. One limit was added in 31.4: if a form is longer than 12 KiB, no output of that target is stored. Workflow starts and the version of the fingerprint (§4) were added on 2026-12-24 (roadmap 147.1).
**Date:** 2026-12-03
**Amended by:** [ADR-081](ADR-081-operations-carry-tasks.md) (2026-12-04): §1, §3
**Extends:** ADR-004 (command execution), ADR-011 (Operations), ADR-066 (output retention, export, approval)

## Context

- `POST /api/v1/managed/operations` creates a new Operation every time. A client that loses the reply cannot tell whether the run was created, and sending again runs the program twice.
- Output is stored encrypted and may expire (ADR-066), but is stored as the host sent it (AUDIT S-04). The controller resolves one credential per target (SSH password or private key) and holds it only while it connects.
- Runs are never retried (ADR-004 §6, ADR-011), because the system cannot know whether a program is safe to run twice. Only the caller can.
- Product-vision B8 exit: a duplicate submit returns the same Operation; masked values never reach storage or the API; unmarked runs are never retried.

## Decision

### 1. Idempotency key

- Optional request header `Idempotency-Key` on submit, for runs and capabilities: 1 to 128 characters of `A-Z a-z 0-9 . _ : -`. Anything else is a 400.
- **Scope:** workspace and the acting user. The same user with a new API token still matches. Another user's equal key is unrelated.
- **Stored with the Operation** (migration 000008): the key, and the sealed request fingerprint, with a unique index on (workspace, user, key). The key lives as long as the Operation row, which is never deleted (ADR-066), so there is no expiry. The fingerprint survives output retention.
- **Fingerprint:** the canonical form of `run` or `capability`, `hostIds` (sorted) and `targets`. `expectTargetsHash` and `confirmEnvironment` are not part of it. It is encrypted, not hashed, because argv may hold a guessable secret.
- **Order:** authenticate, require `runs:execute`, then look the key up before resolving targets or checking the allow list. A repeat therefore returns the original Operation even if the rule now matches other Hosts or the policy changed. It creates and runs nothing, so approval and environment confirmation do not apply again.
- **Same key, same request:** 202 with the existing Operation in its current state, whatever that state is. **Same key, different request:** 409 `idempotency_key_reused`.
- **Concurrent duplicates:** the unique index lets one insert win; the others read it and compare, as above. No second Operation, audit event or outbox row is written.
- A submit that fails before the Operation is stored does not consume the key.
- The Operation returns `idempotencyKey`, shown to callers allowed to read the Operation.
- **Older servers ignore the header.** A client that sends a key must require the echo; without it, it must report that repeating the submit is unsafe. The CLI never resends by itself: `run --idempotency-key KEY` lets a user or script do so.

### 2. Output masking

Masking guards against **accidental** disclosure. Anyone who may run commands can defeat it (reverse, split or re-encode the value), and a full correct guess echoed by a program comes back masked, which confirms the guess.

- **Known values:** only the credential of the target's pinned Access Profile revision, for that target's output. Other secrets, other targets' credentials and secrets the controller does not hold are not masked.
- **Forms matched:** the exact value; its standard and URL-safe base64, with and without padding; for a multi-line value (a private key), each line of at least 16 characters except `BEGIN` and `END` lines. Forms shorter than 6 bytes are not masked.
- **Replacement:** each matched byte becomes `*`. Offsets and stream sizes stay true. This shows the value's length to someone who can already read the output.
- **Where:** in the controller before output is encrypted, so storage, the output endpoint and export only see masked text. It covers attached results, detached progress and results, and the SSH fact collector reply before it is parsed.
- **Cut edges:** let L be the longest form. Where raw output was cut (the SSH capture cap, or bytes the detached poller skipped), the L-1 bytes on each side of the cut are dropped. While a detached target runs, the last L-1 bytes are held back and read again, so a value split between two polls is matched whole. A match that starts in the committed part is committed whole. Trimming never depends on whether the bytes look like part of a secret, so it cannot be used to guess one character at a time.
- Live output therefore lags by up to L-1 bytes. If a target ends without a final read (lost, unreachable), the held bytes are never stored.
- **Fail closed:** if the value cannot be resolved, no output from that read is stored.
- Always on; there is no setting. Output stored before the upgrade is not rewritten.
- **Not masked:** argv, capability input, agent results (the controller holds no credential the agent uses), and a partial value left at the end of a file that the host itself cut.

### 3. Opt-in retry

- `run.retry: {"maxAttempts": 2..5, "backoffSeconds": 1..300}`. Its presence is the caller's statement that running the program again is safe, **including after an attempt that may have started or finished**. Without it nothing is ever retried.
- Attached SSH runs only. `retry` with `detach` is refused, and capability runs have no retry.
- **Retried:** connection refused, connector at capacity, connection failure, timeout, non-zero exit.
- **Never retried:** host key or authentication failure, target not allowed, stale Host snapshot, disabled or missing Access Profile, cancellation, a stopped or restarted worker.
- The wait starts at `backoffSeconds`, doubles per attempt and is capped at 300 s. The target stays `Running` and keeps its concurrency slot while waiting. `timeoutSeconds` applies to each attempt; the Operation deadline bounds all of them, and no attempt starts after it.
- Before each attempt the worker checks again for cancellation, the Host snapshot and the Access Profile. Cancellation during a wait ends the target as `Cancelled`.
- A restart or lost lease keeps today's rule: an attached Operation becomes `Interrupted` and is not resumed, so attempts cannot exceed the maximum across restarts.
- The stored result is the last attempt's. The target records `attempts` (migration 000009). Earlier output is discarded.
- Approval is unchanged and the approver sees `retry` in the spec; one approval covers all attempts. Attempts add no audit events.
- A server or worker without this feature runs the program once. The CLI (`run --retry N [--retry-backoff DURATION]`) warns when the reply does not echo `spec.run.retry`.

### 4. Workflow starts, and a version for the fingerprint (added 2026-12-24, roadmap 147.1)

- `POST /managed/workflows/{id}/runs` takes the same header with the rules of §1. Before, a start sent again after the first run had ended ran every step again. The answer to a repeat is 201 with the run as it is now, also when it has ended.
- **Scope:** workspace and the user who created the run. Resuming a run does not move its key. Keys of workflow starts and of runs are separate.
- **Request:** the workflow (its name and its ID are the same request) and the settings as given: version, `hostIds`, `targets`, `batchSize`, `failureThreshold` (left out is 1) and `plans` in any order. The order of `hostIds` counts, because it decides the batches. `confirmEnvironment` is not part of it. The latest version (0 or left out) stays the version the first start took.
- **Stored** in `workflow_runs` (migration 000054), with a unique index on (workspace, creator, key), as long as the run. The request is not sealed: it holds no arguments, and the run stores the same in the clear.
- **Version:** a stored fingerprint, of a run or of a workflow start, begins with `v1:`. One stored before has none and counts as version 1, so its retry still matches. A release that must change the form adds a version and compares a request in the version its key was stored with. An unknown version is a 409 `idempotency_key_reused`: nothing runs.
- **Clients (147.2):** the web UI and the CLI send a key with every run, and the CLI with every workflow start. The web UI keeps the key while the same run is sent again after a failure, and takes a new one after a change or once a run was created. The CLI makes a new key for each command and shows it when no answer came. Neither sends anything twice by itself.
- A start refused because a Host is in an unfinished run names that run, if the caller may see it.

## Consequences

- While replicas of different releases serve together, an older one compares the fingerprint without its version and refuses the retry of a run that a newer one stored with 409 `idempotency_key_reused`. It ignores the key on a workflow start, as it does not know the header there.
- Two migrations (000008, 000009; now part of baseline 000017 (ADR-055)). Older builds refuse an upgraded database, and an older replica still serving during a rolling upgrade ignores the key and creates a duplicate: upgrade every replica before relying on keys or retry.
- Masking changes output that happens to contain a known value, including a weak password that is a common word.
- A retried run can repeat a destructive effect if the caller marked it wrongly, and holds concurrency slots longer.
- Schedules (B9) must decide how to use keys and whether a schedule may mark runs safe to retry.

## Alternatives considered

- **Key in the request body:** no better against older servers, and the header is the common convention.
- **Expiring keys:** needs a sweeper, and a late repeat would run again.
- **Comparing resolved targets:** a repeat would fail as soon as inventory changed, which is when it is needed.
- **Masking every workspace secret:** resolves unrelated secrets into the worker and widens the guessing surface.
- **A fixed `[masked]` marker:** hides the length but breaks byte offsets.
- **Masking partial values at cut edges:** leaks the value one character at a time to a crafted program.
- **Retrying only attempts that surely never started:** safer, but of little use for the marked, repeatable commands this is meant for.
- **Retry for detached and capability runs:** needs durable attempt state; left until there is demand.
