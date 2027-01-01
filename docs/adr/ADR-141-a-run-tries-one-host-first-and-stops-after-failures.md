# ADR-141: A run can try one host first and wait for a person, and it stops before more than N hosts fail

**Status:** Proposed 2027-01-01 (Claude, for the owner to decide). Nothing is built.
**Date:** 2027-01-01
**Decides:** how a plain run is tried on one host before the others, when it stops because hosts fail, and what the hosts are called that it never reached
**Amends:** ADR-066 (§3: one approval covers a first host and the hosts that a person starts up to 24 hours later)
**Builds on:** ADR-072, ADR-074, ADR-081, ADR-085, ADR-086, ADR-087, ADR-112, ADR-122, ADR-126, ADR-139

## Context

- A plain run goes to all its hosts, a few at a time, and goes on whatever happens. `dispatch` in `internal/controlmanager/operation_controller.go` knows only `concurrency`. So a wrong command reaches every server. Only rollouts of configurations have a canary and a failure limit (ADR-085, ADR-086).
- People split a run by hand: one host, then the rest. The first run may be under "more than N hosts" and ask nobody, and nothing ties the two together.
- Three facts about today's engine shape the answer:
  - A host starts when its row changes from `Pending` to `Running`, in a write that also checks the run and, on PostgreSQL, the lease of the Control Manager (`StartTargetDispatch`, `DispatchCapabilityTarget`). Results are written later by whoever did the work, without that lease. So a count of failures can be out of date when the next host is started.
  - Agent tasks take no `concurrency`: all their hosts start at once. Detached commands start up to 200 at once (`MaxDetachedRunConcurrency`).
  - When a Control Manager is lost during an attached command, the whole run ends as `Interrupted`, and hosts that never started are called `Interrupted` too (`Operation.Finish`), which reads as "the command may have run there".
- On SQLite a new value for the state of a run means making the table `operations` anew, and the results of all hosts hang on it. About fifteen queries name the states of a run that is not finished.
- The API refuses a field that it does not know (`internal/transport/http/jsonbody`), so an older server never drops a new setting silently.

## Decision

### 1. One run, with two settings

| Setting | API | CLI | Range |
|---|---|---|---|
| Try on one host first | `firstHostId` | `--first HOST` | one of the hosts of the run, which has at least two |
| Stop after N failed hosts | `maxFailures` | `--max-failures N` | 1 to the number of hosts |

- Both are optional, work alone or together, and are fixed when the run is sent, like its hosts. A host that matches the rule later is never added. Without them nothing changes.
- They hold for every task that can be sent as a run: commands, attached or detached, and agent tasks. Applies, rollouts, `hosts prepare` and workflow steps refuse them.
- It stays **one run**. Two runs in a row would need no change in the server, but an approver would see one half at a time, and the first half would be counted as one host.

### 2. Which host is first

- The request names it. The server never picks one: a host that is not among the hosts of the run, or was left out of it, is refused (400).
- The Run window proposes the first host in the list, shows its name and lets the person change it. `--first` always takes a name.

### 3. After the first host

- Only the first host starts. With `--retry` the result of its last try counts.
- If it **succeeds**, the run waits for a person. Nothing goes on by itself.
- If it ends **in any other way**, or nobody knows how it ended, the run ends and no other host is started. Whoever wants to go on all the same starts a new run on the others (§6).
- The person sees the result with its output, and then the button "Run on the other 46". The words are "it ended with 0", never "it is safe": a program that ends with 0 can still have broken the server.
- The run waits **24 hours**, as long as a rollout lives. The time is fixed. Then it ends and the other hosts are not started. Whoever does not want to go on cancels the run, as today.

### 4. Who may go on

- Whoever may run commands in the environment of every host that is still to do, as it is now. Having started the run is not enough (ADR-112 §3). API tokens with that right may too: they could start the same run on the others anyway.
- When somebody goes on, the server checks again what it checks for a new run: the right, the execution setting and the allowed programs, and the names of protected environments. If a check fails, the answer is a refusal and the run goes on waiting. Switching execution off while it waits therefore ends nothing by itself.
- **It needs no second approval.** One approval, or the confirmation of the only owner, covers both parts. The approver sees all 47 hosts, which one is first, and the limit. The rules count all hosts of the run, so a first host never brings it under "more than N hosts".
- If the rules ask for an approval now and the run has none, going on is refused (409). It takes a new run.
- A host that was changed or moved to another access entry meanwhile is sent nothing and ends as `host_snapshot_stale`, as today. The window names these hosts before the button is pressed. Removing a host cancels the run, as today.
- Removing the person who started the run does not cancel it: one host has already changed. Somebody else with the right goes on or cancels, as for a rollout after its canary (ADR-139 §6).
- Two people press at once: the first wins. The other gets 409 and sees who went on. A cancel and a "go on" exclude each other in the same way.
- Who went on, and when, is kept in the run and in the audit trail.

### 5. The limit: no more than N hosts fail

- **A host takes one of N places when it starts, and gives it back only when it succeeds.** A new host starts only while a place is free. So at most N hosts can fail, and never N plus the ones that were already running.
- Every end but `Succeeded` keeps the place: `Failed`, `TimedOut`, `Lost`, `Interrupted` and `Cancelled`. A host that could not be reached is `Failed` and counts too: the command may be what cut it off.
- A host that is being tried again is still running, so it counts after its last try.
- When N hosts have failed, none is running any more. The run ends, and the others are not started.
- **The price is speed.** At most N hosts work at once, and fewer after each failure, whatever `concurrency` says. With 5 at once and a limit of 1, hosts go one by one. The window and the CLI say it beside the setting: "At most 3 at once, so that no more than 3 fail."
- The same rule makes the limit work where it would otherwise come too late: detached commands and agent tasks. But a command of 10 minutes on 200 hosts with a limit of 3 takes about 11 hours, and an agent that is offline keeps its place until its time is over.
- The first host takes no place away from the others, because the run goes on only when it succeeded.
- The command sets what a failure is. Programs that end with 1 for "nothing found" should not get a limit.

### 6. Hosts that were not started

- They end as `Cancelled` with a new reason, `not_started`, and are shown as **not started**, never as failed or as unknown. This holds however a run with one of the settings ends: by the limit, after the first host, by a cancel, because a Control Manager was lost, or because execution was switched off while hosts were still to do. Today the last one marks them `Failed`, with `execution_denied`.
- A new state would be clearer in the API, but an older CLI takes a state it does not know for "outcome unknown". `Cancelled` it knows.
- **Retry failed hosts** takes them together with the failed ones, without a warning, because the command never ran there. The new run keeps the limit, lowered to its number of hosts if needed, and shows it.
- **A retry never skips the trial that failed.** If the first host did not succeed, it is the first host of the new run too, until somebody names another or takes the setting away. Otherwise one click would send the command that just failed to all 47. If the first host succeeded, the new run has none until somebody names one.
- The run ends in a state that exists today, and says why in its condition:

| What happened | State | Condition | Exit code |
|---|---|---|---|
| The first host did not succeed | `Failed` (`Interrupted` if its Control Manager was lost) | `first_host_failed` | 9 |
| Nobody went on in 24 hours | `PartiallySucceeded` | `first_host_only` | 8 |
| N hosts failed | `PartiallySucceeded`, or `Failed` if none succeeded | `failure_limit` | 8 or 9 |
| Execution was switched off on the way | `PartiallySucceeded`, or `Failed` if none succeeded | `execution_denied` | 8 or 9 |
| Cancelled while it waited | `Cancelled` | as today | as today |

### 7. Waiting is a record, not a new state

- While it waits, the run stays `Running`. A record beside it, like the one of an approval, holds the first host, until when the run waits, and how it was decided: somebody went on, or time ran out. It is decided once.
- The API says so in `status.firstHost` and in the list of runs, which can be filtered by it. The Runs page shows these runs under **Waiting**, and `machinarchy` without arguments lists them for those who may go on.

### 8. Restart and two Control Managers

- **The count is not stored.** Each step works it out from the states of the hosts, so a restart cannot forget it.
- Old data does no harm: a host that is running and one that has failed take the same place. The only change that frees one is a success, and that is final. So failures that arrive at the same moment need no lock.
- Only the holder of the run's lease starts hosts on PostgreSQL, and every start checks that lease in its own transaction. SQLite has one Control Manager. A host starts only from `Pending`, so none is started twice.
- The write that starts a host also checks the record of §7: before somebody went on, the database refuses every host but the first, over SSH and through an agent.
- Going on is one transaction: the run is `Running`, has the revision the person saw and is not decided. A stop before it is stored leaves the run waiting; after it, the next step starts the others.
- A run that waits survives a restart. An attached command that is running on some host when its Control Manager is lost ends the run, as today.

### 9. Who else takes the settings

- **Templates:** a run from a template takes both, like any run. The template does not store them.
- **Schedules:** neither in the first version. Nobody is there to go on after a first host, and the number of hosts of a rule changes, so the limit needs a rule of its own.
- **Workflows:** neither. They have batches and a limit already (ADR-088).
- **Requests of readers (ADR-139):** both, and the owner sees them. Whoever asked can cancel but not go on, because that needs the right to run and a look at the output, which they do not get. An operator or owner goes on.
- **The switch for new runs (ADR-127, proposed):** if it is built, going on counts as new work and is refused while runs are stopped. The 24 hours go on. Maintenance windows hold only the enforcement of configurations, so they change nothing here.

### 10. A few random hosts

- This narrows **where** a run goes, and is no first part of it: any 3 of the 47, and only these. In the window it is a button beside the list of hosts, in the CLI `--sample N`, from 1 to one less than the number of hosts.
- The web UI or the CLI picks once, before the preview, and sends the hosts by name. The names are shown before the start, the run keeps them, and the approver sees them. The server needs no change and does not claim that they were random, because it could not check it.
- Together with a first host, that host is one of the 3. To go on from the 3 to all 47 takes a new run, with its own approval where the rules ask for one.

### 11. API, CLI and storage

- `POST /api/v1/managed/operations` takes the two fields, and the run shows them in `spec`. They are part of what an idempotency key stands for.
- `POST /api/v1/managed/operations/{id}/continue` with `expectedRevision` and `confirmEnvironment` answers 202 with the run and `Location` (ADR-126). It answers 409 when the run does not wait, or not any more.
- At a terminal `machinarchy run` shows the result of the first host and asks. Without a terminal, with `--yes`, with `--detach` or after a "no", it prints the command to go on and exits with 10, "waits for a person", as for an approval. `machinarchy run ID --continue` shows the result again and asks; there `--yes` is the answer.
- One migration for both databases adds the table for the record of §7. No existing table is made anew.
- **Servers of two versions at once:** the upgrade guide says to stop all old servers first. In case one still runs, a run with one of the settings is stored in a form that the old version refuses to read, so it can neither start nor approve it. It does not run it without the settings. A test with the code of the last release keeps this so.
- **An older CLI** works with such a run: it shows it as running, can cancel it, and shows hosts that were not started as cancelled. For a retry on them it needs `--include-cancelled`. It cannot go on. A new CLI with an older server gets a refusal, and nothing runs.

## Threats

| What could happen | What stands against it |
|---|---|
| Splitting a run to get under "more than N hosts" | One run counts all its hosts (§4). Sending small runs by hand, also with `--sample`, stays possible, as today |
| An approver does not notice that 46 more hosts follow | All names, the first host and the limit are in what they approve (§4) |
| A script goes on without looking | It can, with the right to run. It could start two runs as well. Nothing in the server goes on by itself |
| Somebody loses the right, a program is no longer allowed, or the rules change while the run waits | All are checked again when somebody goes on (§4) |
| An approval is used a day later | At most 24 hours, for the same command and hosts. The approver's role is not checked again. That stays |
| The command does harm and ends with 0 | Nothing here sees it. The words say only how the program ended (§3) |
| An old server starts all hosts at once | It cannot read such a run (§11) |

## Consequences

- A wrong command that fails reaches one host, or at most N, instead of all.
- A run with a small limit is slow, and hosts that are down use the limit up. Who knows that three are down leaves them out.
- One approval covers hosts that start up to a day later, without the approver seeing the first result. Rollouts are stricter: they ask for a second approval after the canary (ADR-087).
- A run can be `Running` for a day with nothing running. Whoever watches the age of runs has to know the new field.
- The tests get: failures at the same moment, a stop of the Control Manager at each step of §8, two Control Managers, both databases, two people who go on at once, going on against a cancel and against the end of the 24 hours, each check of §4, execution switched off at each point, a retry after a failed first host, and a run without the settings. The review before the release looks at §4 and §11 first.
- Not covered: undoing what was done, checking the health of a server after the command, several first hosts and batches, limits in percent, settings in schedules, and a message when a run waits.

## Alternatives considered

- **Two runs in a row, started by the web UI and the CLI:** no change in the server. But nobody could approve both parts at once, and the first would pass under "more than N hosts" as a matter of course.
- **Start no further host after N have failed, and let the others finish:** faster, and what most tools do. Up to N + 4 hosts can fail with 5 at once, and all 200 of a detached command. The text would have to say "about", and a late result could let one more host start.
- **Cancel what is running when the limit is reached:** a command cut off half-way can leave a host worse than the command itself.
- **A new state of a run, `Waiting`:** easier to read in the API. It makes the main table of runs anew on SQLite, every query that lists states has to learn it, and one that is forgotten would, for example, let a host be deleted under a waiting run.
- **Store a counter of failures:** it would have to change in the same transaction as each result, and could then differ from the results.

## Open questions

The text above follows each recommendation.

1. Does the limit hold exactly, at the price of speed (§5)? **Recommended: yes.** "No more than 3" is a promise that people can rely on. The other way is faster, and the text then says "about".
2. Is one approval enough for both parts (§4)? **Recommended: yes.** Today the same approval lets all hosts start at once, so a first host only makes it safer. The other way is a second approval after the first host, as for rollouts.
3. Does the run end when its first host fails (§3)? **Recommended: yes.** The other way, going on after a warning, helps with programs that end with 1 by nature, but puts "Run on the other 46" beside a failure.
4. Are "a few random hosts" the whole run, or a first part before the others (§10)? **Recommended: the whole run.** As a first part they are a batch, and then the next wish is a third part.
5. Should schedules take the limit in the first version (§9)? **Recommended: no, as the next step.** A scheduled command has mostly run well before, and the limit needs a rule for a changing number of hosts.
