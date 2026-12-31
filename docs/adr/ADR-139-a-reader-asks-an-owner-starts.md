# ADR-139: Somebody who may only look can ask for a run, and an owner decides whether it starts

**Status:** Proposed 2026-12-31 (Claude, for the owner to decide). Nothing is built.
**Date:** 2026-12-31
**Decides:** whether a person without the right to run may ask for a run, what they see of it afterwards, and what an owner is told before they say yes
**Amends:** ADR-066 (§3: who can start a run that waits), ADR-111 (§4: a run that lacks a role in an environment may be asked for), ADR-112 (§3: cancelling what one has asked for), ADR-131 (§2: people read the command of what they asked for)
**Builds on:** ADR-073, ADR-106, ADR-122, ADR-123

## Context

- The owner wants the button of the Run window to follow what a person may do: "Run" for whoever may run, "Ask for approval" for whoever may only look (2026-12-23). It is drawn in `docs/design/screens/RunPanelReaderInfo.png`.
- Today the server refuses such a run before it looks at it: `newOperation` in `internal/service/managed_resources.go` needs `runs:execute`, and the hosts are then checked environment by environment. A reader has to send the command to a colleague by chat, who types it again.
- Most of what is needed exists. A run can wait for an owner in the state `PendingApproval`, with its command and hosts fixed, a time limit, and a rule that nobody approves their own run or that of an account they set up in the last 7 days (ADR-066, ADR-122). A person may also ask for approval by choice (`askApproval`).
- Three things do not fit:
  - Whoever may not run sees neither the arguments nor the output of a run, because both can hold secrets (`redactOperation`). They could not read back what they asked for.
  - A run that waits stays when its author is removed from the members. An owner could approve it afterwards. This holds for operators today.
  - Arguments may hold characters that nobody sees, such as those that turn the direction of writing. Only control characters are refused (`ValidateArgv`). The web UI spells the others out (`web/src/visible.ts`).

## Decision

### 1. Asking is a right of its own, and it starts nothing

- There is a new permission, `runs:request`. Every role has it. It creates a run that waits, whatever the approval rules say.
- The request must say that it asks (`askApproval`, `--ask-approval`). Without it the server refuses as today, and the refusal names this way out. So no script and no older client turns a refusal into a request by accident.
- If no other owner could say yes, it is refused (409), as today.

### 2. Off until it is turned on

- `MACHINARCHY_RUN_REQUESTS_ENABLED`, default `false`, stands beside the other approval settings. Readers were promised that they can look and not run, and an update does not change that by itself.
- While it is off, nothing changes for anybody.

### 3. Only people, and only commands

- The person must be signed in, in the web UI or the CLI. An API token never asks: a token with the role reader stays read-only, because nobody is behind it to answer for a request.
- Only commands and templates that run a command (`exec.run`) can be asked for. Never what needs owner rights (`runs:elevate`), what an agent does by name, plans, applies, rollouts, workflows, schedules or trusting a key.
- The allowed programs and their arguments count as for everybody. What the server would refuse to an operator cannot be asked for.

### 4. One host without the right makes the whole run a request

- The role in the environment of each host counts (ADR-111 §2). With the role operator everywhere the run touches, nothing changes.
- If it is missing for one host, the whole run waits. It is not split, because half of a run is not what the person meant (ADR-111 §4).

### 5. What the owner sees

- A new reason, `role`, with the environments where the person may not run: "olena may only look in production." It stands above the other reasons, which are given too.
- The command in full with nothing cut, the hosts, the time limit and the reason that the person gave.
- To keep that readable, a request is refused when its command is longer than 1,000 bytes, or holds a character that nobody sees. The second is refused rather than spelled out, because no honest request needs one.
- Only owners decide, with the rules of ADR-122 and ADR-123.

### 6. The approval takes the place of the missing right

- An approved run starts as it was asked for. The right of its author is not asked again, because the owner decided knowing that it is missing.
- At the moment of the approval the server checks that the author is still a member. If not, the request is cancelled and nothing runs.
- Removing a member cancels everything of theirs that still waits, in the same transaction. This holds for every waiting run, not only for requests: it closes the gap named in the context.
- The audit event of the creation says that the author had no right to run, and where. The approval is recorded as today.

### 7. What the person sees afterwards

- Of a run they asked for: the command, the reason, the state, each host's exit code and who decided. **No output.** The Run window says so before they ask: "You see whether it worked, not what it printed."
- Whether they may see the output is decided as today, by their role in the environments of its hosts. The approval gives them no more.
- Of a template they see its name and the values they typed, not the rest of its command (ADR-106).
- They can cancel their own request, and their own run once it goes on. A new try is a new request.
- Before they ask, the preview tells them whether the command is allowed, that an owner decides, and how long it waits. It names no rule and no list of allowed programs.

### 8. Limits

- At most 5 requests of one person wait at the same time, and one person asks at most 20 times in 24 hours. The server counts both where it writes the request, so two at once do not pass.
- The limits are fixed. A setting comes when somebody needs other numbers.

## Threats

| What could happen | What stands against it |
|---|---|
| Many requests, until an owner says yes without looking | The limits (§8). Requests of one person stand together, and nothing approves several at once |
| A command that looks harmless | Full text, 1,000 bytes, no invisible characters (§5), the **Careful** note. A harmless name can still hide a script: that is for the owner to know |
| The account of a reader is taken over | It can now ask. Before, it could only read. Nothing starts without an owner, and the setting is off by default |
| Somebody leaves while a request waits | It is cancelled (§6) |
| A command that brings secrets out | No output for the author (§7). A command can still send data elsewhere by itself, as with every run: the allowed programs and the owner stand against it |
| Finding out which programs are allowed | One answer for one command, no list (§7). By trying, a member can learn it; that is accepted |

## Consequences

- A reader prepares the exact command, and an owner decides about exactly that. Nobody types it again.
- Owners get more to decide. Who gives readers this right should have two owners who look.
- "A reader can look but not run" becomes "cannot run alone" where the setting is on. The user guide, the threat model, the page Members and `machinarchy rights` say so.
- A person who may only look can cause work on a server for the first time, through an owner. The review before the release looks at §1, §4 and §6 first.
- The authorization tests get each case of §3 and §4, a token, a removed member and both limits.
- Not covered: messages to owners (phase 109), a role that only approves, output for the author, and requests for anything but commands.

## Alternatives considered

- **Only templates that the owners made:** safer, and the command is known. But templates are made by operators too, and a reader who needs something new is back in the chat. It is the smaller first step if the owner wants less, see the questions.
- **On for everybody after the update:** nobody would have to find the setting. But an update must not give rights that nobody gave.
- **Show the author the output:** they would see their answer. But one approved `cat` would show what a reader may never read, and an owner who looks at a command does not see what it will print.
- **An owner ticks "show them the output" with each approval:** possible later. It is one more thing to decide in a moment that should be simple.
- **Check the author's right again at the start, as for saved work (ADR-112 §4):** it is missing by definition, so nothing would ever start.
- **Give the reader the role operator for an hour:** more than one command, and nobody sees which.
- **Let the owner send it as their own run:** then the record says that the owner asked, and nobody approved.

## Open questions

1. Any allowed command, or only templates at first? Proposed: **any allowed command**, because an owner reads it either way.
2. Off by default? Proposed: **yes** (§2).
3. No output for the author? Proposed: **yes, in the first version** (§7).
4. Are 5 waiting and 20 in 24 hours right? Proposed: **yes**.
