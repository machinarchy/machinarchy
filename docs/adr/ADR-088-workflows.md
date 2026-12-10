# ADR-088: A workflow runs versioned steps over Hosts in batches, through ordinary Operations

**Status:** Accepted 2026-12-10 (owner; roadmap 76.2). Proposed in roadmap 76.1. The workflow resource and its validation are implemented (roadmap 76.3), sequential runs (roadmap 76.4, 76.5), parallel stages and conditions (roadmap 85.1), compensation (roadmap 85.2), and the API and CLI (roadmap 85.3). Deleting a workflow is not built.
**Amended:** 2026-12-10 (owner; roadmap 76.5): §4, the caller passes reviewed plans when creating a run; the run makes none.
**Date:** 2026-12-10
**Decides:** `docs/product/product-vision.md` G4 (multi-step workflows)
**Amends:** ADR-085 §4 (an assignment named by an apply step of an unfinished workflow run takes no other apply or rollout)
**Builds on:** ADR-066 (approval policy), ADR-073 (acting for a stored actor), ADR-074 (one engine), ADR-077 (strict documents, no templating), ADR-081 (tasks), ADR-085 (rollouts), ADR-086 (health gates), ADR-087 (stage approval)

## Context

- A maintenance sequence such as drain → stop → deploy → verify → start → return to service is today a series of separate runs, applies and checks that an operator starts by hand, Host by Host.
- The pieces exist: tasks in Operations (`exec.run` and agent capabilities, ADR-081), config applies made from a plan (ADR-078), batches with a failure threshold (ADR-085), a health gate that observes declared state (ADR-086), and a stage approval (ADR-087).
- Vision principles: 1, no parallel engine; 4, no shell and no implicit execution; 5, plan before apply; 6, everything bounded; 8, no new DSL without a measured need.
- There is no Host maintenance or drain state. `drain` in `internal/` means stopping the process, not a Host.

## Decision

### 1. A workflow is a versioned document of stages and steps

A workflow is a named resource with numbered, immutable versions, as a Configuration has revisions (ADR-076). A version is YAML or JSON with a versioned schema, parsed strictly, with no templating, variables or expressions (ADR-077). A run pins one version; editing makes a new version and never changes a run.

A version is an ordered list of **stages**. A stage is either sequential (default) or `parallel: true`, and holds **steps**. Every step has a unique `id` within the version.

Bounds, checked on write: at most 20 stages, 10 steps in a stage, 50 steps in all, 5 compensation steps for each step, and 256 KiB for the document.

### 2. Five step kinds

| Kind | What it does | Succeeds on a Host when |
|---|---|---|
| `run` | One `exec.run` Operation, `argv` fixed in the version | its target ends `Succeeded` |
| `capability` | One Operation with a named agent task and a fixed input | its target ends `Succeeded` |
| `apply` | Applies a plan of one named assignment, made when the run was created (§4) | its target ends `Succeeded`, as ADR-085 §3 defines it |
| `health_check` | The ADR-086 §3 gate for one named assignment: waits `delaySeconds`, then observes every item of the planned revision | every item is `compliant` |
| `approval` | Holds the run until another user approves (§5) | it is approved |

- `run` and `capability` are tasks of the ADR-081 task table, with its connectors, input limits, timeouts and read-only rules. `retry` is refused: a failure is handled by the workflow (§7). `concurrency` of an `exec.run` step is the number of Hosts it targets, at most 20.
- A health check observes declared state only. It runs no command and probes no application, for the reasons in ADR-086.

### 3. `run` keeps principle 4

- `argv` is a list, never a shell string, and is fixed in the version. Nothing in a run, a Host or an earlier step's output can change it.
- The execution setting (`MACHINARCHY_EXECUTION_ENABLED`) and the program allow list are checked when a version is written, when a run is created, and again when each step's Operation is created, as for schedules (ADR-073). A step refused then counts as failed on every Host of its batch.
- The step's Operation goes through the normal submit checks: target policy, Access Profile, Host and connector. No step output is read by the controller or passed to a later step.

### 4. Hosts, batches and plans are fixed when a run is created

A run is started with its Hosts (named or by target rule), `batchSize` and `failureThreshold`, as a rollout is (ADR-085 §1). Hosts are cut into batches at creation and never added later.

For each assignment that an `apply` or `health_check` step names, whoever creates the run passes a complete plan of it that they reviewed, by ID and hash, as for a rollout. The run stores each Host's planned items and fingerprints, as ADR-085 §2 does. A run Host that the assignment does not cover is refused at creation. An assignment in `enforce` mode is refused for an `apply` step (ADR-085 §6).

The whole sequence of stages runs for one batch before the next batch starts. The first batch therefore acts as the canary of the run.

Before a batch starts, each Host is checked as a rollout release checks it (ADR-085 §2: still matches, generation and Access Profile as planned, no new conflict). Also, a Host under any `enforce` assignment must be covered by an active window or suppression of that assignment (F3), or enforcement could undo a stopped service in the middle of the sequence. A Host that fails a check is sent nothing and counts as failed.

### 5. Approval binds the version, the Hosts and the plans

- A run **needs approval** when the approval function of ADR-081 §2 holds for any `run` or `capability` step over the run's Host count, or the approval policy holds for an `apply` of the run's Hosts (ADR-085 §5). It then waits in `pending_approval` and sends nothing.
- The approval covers the workflow version (id and content hash), the Host list and batch membership, `batchSize`, `failureThreshold`, and the hash of every stored plan. All are immutable.
- An `approval` step asks again, once per run: the first batch that reaches it waits in `pending_approval` with a reason naming the step, as ADR-087 §2. Later batches pass it once it is approved.
- Both approvals follow ADR-087 §3: `runs:approve`, never whoever created the run, and the second never whoever last resumed it either. Reject aborts. A request expires after the approval TTL and the run is aborted.
- A run that needs no approval still stops at an `approval` step. There is no way to skip one.

### 6. Who may do what

- Reading workflows and runs needs `operations:read`. `argv` and task input are hidden without `runs:execute`, as for Operations.
- Writing a version, creating, pausing, resuming and aborting a run need `runs:execute`. Creating and resuming also confirm every protected environment the run's Hosts are in.
- A run acts for whoever created or last resumed it. That principal is rebuilt from storage before each step (ADR-073 §5). If it may no longer run the run, the run pauses and nothing is sent.

### 7. Stages, conditions, timeouts and failures

- **Sequential stage:** its steps start one after the other for each Host of the batch. **Parallel stage:** its steps start together, and the stage ends for a Host when all of them ended. The next stage starts when every Host of the batch has ended the stage.
- **Condition:** a step may have `when: {hostMatches: <target rule>}`, the existing target rule syntax (tags, groups, facts), evaluated against stored Host data when the step starts. A false condition skips the step for that Host with reason `condition_false`; a skip is not a failure. No other conditions are offered, and step output is never a condition.
- **Timeout:** every step has `timeoutSeconds`, within its task's maximum (ADR-081 §2). An `apply` step uses the apply timeout, a `health_check` step its delay plus 20 minutes, an `approval` step the approval TTL. A Host without a result 5 minutes after its step's timeout counts as failed, and its open target is cancelled.
- **Failure:** a Host that fails a step takes no later step. The step's `onFailure` says what else happens:
  - `stop` (default): nothing more for that Host.
  - `compensate`: the `compensate` steps of every step that already succeeded on that Host run in reverse order, then the Host stops. Compensation steps are `run` or `capability` only, have no condition and no compensation of their own, and run without a new approval: the run's approval covered them.
- A failed Host counts toward `failureThreshold`. At the threshold the run pauses (ADR-085 §3, §4). A compensation that fails pauses the run whatever the threshold, with reason `compensation_failed`.
- **States:** `pending_approval`, `running`, `paused`, `completed` and `aborted`, with the meanings, actions and the 24 hour lifetime of ADR-085 §4. Resume continues the current batch from where it stopped and never repeats a step that has a result. Abort sends nothing more and does not cancel open Operations.

### 8. One engine, exactly once

A workflow controller runs on the engine (ADR-074), next to the rollout controller. It does no remote I/O: every effect on a Host is an Operation run by the existing Operation controller. Each step's Operations are created in one transaction with the run's new step state, conditional on the run's version, so a restart or a second replica cannot start a step twice.

A Host takes part in at most one run that is not `completed` or `aborted`. An assignment named by an `apply` step of such a run takes no other apply or rollout, as with ADR-085 §4.

### 9. Status, history, audit and schema

- `GET` on a run returns its state and reason, the batches, and for each stage, step and Host: state, skip or failure reason, timing and the Operation. Runs are kept as long as Operations (ADR-066 retention). A workflow with a run that is not final cannot be deleted.
- Writing a version, creating, approving, rejecting, pausing, resuming, aborting and completing a run, starting each batch, and every compensation are chained audit events. Automatic ones name the controller as actor. Details never include `argv` or task input.
- Numbered additive migrations, both dialects (ADR-055): workflows and versions with the definition model (roadmap 76.3), runs with Host, step and Operation links with execution (76.4).
- Roadmap 76.4 implements sequential stages, timeouts and `stop`. Parallel stages, conditions, `compensate`, and the full status API and CLI are roadmap 85.1–85.3.

### 10. Not decided here

- **A Host maintenance or drain state.** Drain and return to service are `run` or `capability` steps the operator supplies, such as an allow-listed load-balancer client. A state that changes how other Operations, schedules and drift treat a Host is a separate decision, made when a need is shown.
- Canary size, health gates between batches and rollouts inside an `apply` step: the batch model above covers G4. Reusing ADR-086 settings for runs can be added later.
- Starting a workflow on a schedule.

## Consequences

- A maintenance sequence is reviewed once as a version, approved once with its plans, and runs batch by batch with a stop at the first sign of trouble.
- Everything that touches a Host is still an Operation, with its checks, approval rules, output limits and audit.
- No step can react to another step's output. Sequences that need that are not expressible, on purpose.
- A run lasts at most 24 hours. Large fleets need several runs.
- A compensation is declared, not derived: a workflow without `compensate` steps only stops.

## Alternatives considered

- **A shell or script step:** against principle 4.
- **An expression language for conditions, or step outputs as variables:** a new DSL (principle 8), and output that a Host controls would decide what runs next.
- **An `apply` step that plans when reached:** its effect could not be previewed or approved (principle 5).
- **An `apply` step that starts a rollout:** two nested batch models with two thresholds, pauses and lifetimes.
- **Run each step over all Hosts before the next step:** every Host would be drained at once, which defeats a maintenance sequence.
- **Approve every step, or every batch at an approval step:** unusable for many Hosts (ADR-087).
- **A new Host maintenance state now:** affects scheduling, drift and other Operations, with no measured need yet.

## Implementation notes

Roadmap 76.3 settled these details:

- The document's `apiVersion` is `machinarchy.io/workflow/v1`.
- Compensation steps have ids unique within the version and do not count toward the 50 steps.
- An `approval` step takes no `when`, `onFailure` or `compensate`: a condition would be a way to skip it.
- `timeoutSeconds` is accepted on `run` and `capability` steps only. `run` requires it; `capability` defaults to the task's.
- The document is sealed like Operation data and covered by key rewrap. Without `runs:execute`, `argv`, task input and the version digest are hidden. Audit details hold the name and version only.
- An assignment named by a step is not looked up when a version is written; a run resolves it.

Roadmap 76.4 settled these details:

- Runs of `apply` and `health_check` steps came in roadmap 76.5.
- The Hosts of a batch take each step together, in one Operation. The next step starts when each of them has ended it.
- `batchSize` is at most 200, the targets of one Operation, and a run has at most 1000 Hosts. Where `exec.run` concurrency (20) splits a batch, the step's due time allows one timeout for each group.
- A run whose last batch has no Host left to run is `completed`, whatever the failures, as a rollout is.

Roadmap 76.5 settled these details:

- A plan is observed by Operations, so it cannot be made and reviewed within the request that creates a run. The caller therefore plans first (§4, amended).
- Each plan must have observed every item of every Host of the run. A missing plan, or one for an assignment no step names, is refused.
- A version with two `apply` steps of one assignment is not run: the second would send changes planned before the first made them.
- An `apply` step sends nothing to a Host the plan found compliant; the step succeeds there.
- `batchSize` may not exceed the `maxBatchSize` of an assignment the run applies.
- A changed or deleted assignment aborts the run, as it does a rollout.

Roadmap 85.1 settled these details:

- Every step of a parallel stage is checked before any of them starts: a Host that fails a check is sent none of them. A Host that fails one step still finishes the others of that stage, which already run.
- Every `approval` step of a parallel stage is decided before any step of the stage starts.
- A parallel stage with `health_check` steps starts after the longest of their delays, so that its steps still start together.
- A skipped step is stored as a result with state `skipped` and reason `condition_false`.
- A condition that cannot be evaluated, such as one naming an unknown group, refuses the run at creation; if that happens later, the run pauses.

Roadmap 85.2 settled these details:

- A Host compensates once the step, or parallel stage, it failed in has ended, and before the run takes any further step. The steps of that stage that succeeded are compensated too.
- The `compensate` list of one step runs in its written order. Hosts at the same compensation step share one Operation.
- The failure threshold pauses the run only after its failed Hosts have compensated, or the pause would hold back the compensation.
- A Host whose compensation failed takes no further compensation, also after a resume. A compensation that may not be sent (execution policy, changed Host) counts as failed, and nothing is sent with it.
- A step the execution policy refuses is stored as failed, so its `onFailure` applies. A Host that fails a check against its plan, rule or Access Profile is sent nothing, compensation included.
- A paused, aborted or expired run sends no compensation.

Roadmap 85.3 settled these details:

- A run's status holds no arguments, so it needs `operations:read` only. A step lists the Hosts that took it or skipped it; a Host not listed has not.
- The runs of a workflow are listed newest first.
- The CLI sends the Hosts of a run by ID, so a run has exactly the Hosts the person confirmed.
