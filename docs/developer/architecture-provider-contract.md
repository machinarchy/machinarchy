# Item provider contract

**Status:** Accepted 2026-12-03 (owner; roadmap 37.4). Proposed in roadmap 37.3 with [ADR-076](../adr/ADR-076-configurations-items-and-assignments.md) to [ADR-080](../adr/ADR-080-offline-agents-do-not-act-on-expired-authority.md). Nothing here is implemented.

A **provider** handles one item type inside the host executor ([ADR-075](../adr/ADR-075-one-host-executor-resident-and-ephemeral.md)). The same code runs in the resident agent, over SSH and behind the root executor service. A worked example is in [`config-file-item.md`](config-file-item.md).

## 1. What a type declares

- Its name, its JSON Schema and Go types, published in the protocol module (ADR-077).
- Its **target key**: one or more required `spec` fields that identify what the item manages, in a namespace shared with other types (ADR-076 §5). The controller finds conflicts by comparing keys as bytes, so the schema must allow only one spelling of a value. The host scope (ADR-078 §2) matches the same key.
- Which fields are secret-capable (ADR-079), whether it needs root, and its supported platforms.

## 2. Methods

| Method | Runs | Reads the host | Changes the host | Returns |
|---|---|---|---|---|
| `validate(spec)` | Executor, before anything else; the controller checks the schema only | No | No | A list of field errors, empty when valid |
| `observe(spec)` | Executor | Yes | No | The current value of every managed property, or an error |
| `diff(spec, observation)` | Executor; no I/O | No | No | The list of differing properties, empty when compliant, and a fingerprint |
| `apply(spec, observation)` | Executor | Yes | Only the item's target | An outcome, and the changes made |

Rules:

1. Only properties named in `spec`, or given a documented default, are managed. Others are neither compared nor changed.
2. The **fingerprint** is an HMAC-SHA-256 over the type, target key and observed managed properties. The controller makes a random key for each plan and sends it, with the planned fingerprints, in the apply. The key is stored only in the encrypted task input and never shown.
3. **What leaves the host.** Observations stay in the executor. Results name the differing properties and, for metadata such as mode or owner, the old and new values. For content, a result says only that it differs: never the observed text, its size or a digest. Otherwise a plan could reveal or confirm the content of files only root can read.
4. `apply` observes again first. If there is a difference and the fingerprint differs from the planned one, it returns `stale_plan` and changes nothing.
5. `apply` is idempotent: with an empty diff it changes nothing and returns `unchanged`, whatever the planned fingerprint, so applying the same plan twice is not a failure (amended 2026-12-07, owner). After a change it observes again; a remaining difference is `verification_failed`.
6. Each method honours cancellation and the task deadline. A change is atomic where the platform allows; a type documents where it is not.
7. No shell. A provider that must run a program uses a fixed path and argv.
8. A provider never touches the executor's own binaries, keys, allow list, ledger or state, whatever the item says (`not_allowed`).
9. The root service refuses an item outside the host scope (ADR-078 §2) with `not_allowed` before its provider runs.

## 3. Tasks

| Task | Input | Per item |
|---|---|---|
| `config.observe` | `items`; the fingerprint key | `validate`, `observe`, `diff` |
| `config.apply` | The items to change, each with its planned fingerprint; the fingerprint key | `validate`, `observe`, compare, `apply` |

Items run one at a time in the order of ADR-084 (topological, ties by document order; document order when no item has `requires`). A failed item skips only the items that require it, directly or not. Every item of the input has exactly one result, in the same order as the input.

## 4. Item results

`status` is one of:

| Status | Task | Meaning |
|---|---|---|
| `compliant` | observe | No difference |
| `drifted` | observe | Differences listed; not a failure |
| `unchanged` | apply | Nothing needed changing |
| `changed` | apply | Changed and verified |
| `failed` | both | Has an `error`; `hostMayHaveChanged` says whether anything may have been written |
| `not_run` | both | Never started; `error` is `cancelled`, `timed_out` or `conflict` |
| `skipped` | apply | Not started because a dependency ended `failed`, `unknown`, `not_run` or `skipped`; `error` is `dependency_failed`; `blockedBy` lists up to 16 direct dependencies (ADR-084) |
| `unknown` | apply | Started, and the outcome could not be established |

```json
{"id": "motd", "type": "file", "status": "failed",
 "changes": [{"property": "mode", "from": "0600", "to": "0644"}],
 "fingerprint": "sha256:…",
 "error": {"class": "permission_denied", "message": "chmod: operation not permitted"},
 "hostMayHaveChanged": false}
```

## 5. Error classes

The set is closed; adding one is a protocol change, and an unknown class is shown as `internal`. "Retry" says whether `enforce` may try again after backoff (ADR-078 §4); nothing is retried inside a task.

| Class | Meaning | Retry |
|---|---|---|
| `invalid_spec` | `validate` refused the item | No |
| `unsupported_item` | Unknown type or field | No |
| `unsupported_platform` | The type does not run on this host | No |
| `not_allowed` | The target is one a provider never touches, or is outside the host scope | No |
| `permission_denied` | The operating system refused | No |
| `precondition_failed` | The host is not in a state the item can start from | No |
| `conflict` | Another assignment's item has the same target (decided by the controller, ADR-076 §5) | No |
| `dependency_failed` | A required item did not succeed (ADR-084); the item was not started | No |
| `stale_plan` | The host changed since the plan; plan again | Yes, with a new observation |
| `secret_unavailable` | A value could not be resolved or delivered | Yes |
| `insufficient_resources` | No space, memory or file handles | Yes |
| `io_error` | Another read or write failure | Yes |
| `verification_failed` | Applied, but a difference remains | Yes |
| `timed_out` | The deadline passed | Yes |
| `cancelled` | The task was cancelled | No |
| `internal` | A provider defect, including a panic | No |

## 6. Task refusals and failures

A task that is refused or dies as a whole has no item results. It keeps the existing protocol codes (`invalid_input`, `capability_unavailable`, `queue_full`, `expired_before_execution`, `execution_failed`, `output_too_large`, `timed_out`, `cancelled`, `agent_restarted_during_execution`, `agent_shutdown`) and, for privileged tasks, `privileged_executor_missing` and `task_not_allowed_on_host` (ADR-075 §4). An `apply` that dies after starting leaves the outcome unknown; it is not retried, and the next observation shows the state.

A target succeeds when no item is `failed`, `not_run`, `unknown` or `skipped`. `drifted` alone does not fail it.

## 7. Bounds

- Input must fit today's protocol limit for task input (64 KiB), which sets the document bounds of ADR-077 §2.
- Per item: `message` 256 bytes; `changes` 1 KiB. Longer values are cut and marked `truncated`.
- Per task result: 64 KiB, the stored output limit per target. If needed, `changes` are dropped (marked) before anything else; no item result, status or error class is ever dropped.
- Messages and changes never hold file content or secret values, and are masked as in ADR-072 §2.

## 8. Tests every provider needs

Apply then apply reports `unchanged`; observe changes nothing; a change between plan and apply gives `stale_plan`; each error class the type can return; cancellation; the same results over SSH and the agent; for `requires`: order, cycle refusal, and a skipped dependent with `blockedBy`.
