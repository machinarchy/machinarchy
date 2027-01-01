# ADR-139: Somebody who may only look can ask for a run, and an owner decides whether it starts

**Status:** Accepted 2026-12-31 (owner), as proposed that day, and changed by the owner the same day after a review: no templates at first, and the right is checked again at the approval. Four details that this left open were accepted as proposed, also that day. Built 2027-01-01 (roadmap 125.7); the security review before the release is open.
**Date:** 2026-12-31
**Decides:** whether a person without the right to run may ask for a run, what they see of it afterwards, and what an owner is told before they say yes
**Amends:** ADR-066 (§3: who can start a run that waits, and what the approval checks), ADR-111 (§4: a run that lacks a role in an environment may be asked for), ADR-112 (§3: cancelling what one has asked for), ADR-131 (§2: people read the command of what they asked for)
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
- While it is off, nobody without the right can ask. The checks of §6 are not part of the setting: they hold for every run that waits.
- When it is turned off while requests wait, they stay, and an owner can still approve or reject them until their time limit. They were asked while it was allowed, and nothing starts without an owner. Only new requests are refused.

### 3. Only people, and only commands

- The person must be signed in, in the web UI or the CLI. An API token never asks: a token with the role reader stays read-only, because nobody is behind it to answer for a request.
- Only a command (`exec.run`) can be asked for, and no template in the first version. A reader cannot see which values a template asks for, and a run does not keep the values that were typed.
- A request with a template is refused with 403, as today, before the server looks the template up, so the answer does not tell whether it exists. The message says that only a command can be asked for. This holds as soon as the right is missing for one host. Whoever may run on every host uses templates as before, also with `askApproval`.
- ADR-106 needs no amendment: its §3 stays as it is, because readers still see only the name, description and latest revision of a template, and start none.
- Never what needs owner rights (`runs:elevate`), what an agent does by name, plans, applies, rollouts, workflows, schedules or trusting a key.
- The allowed programs and their arguments count as for everybody. What the server would refuse to an operator cannot be asked for.

### 4. One host without the right makes the whole run a request

- The role in the environment of each host counts (ADR-111 §2). With the role operator everywhere the run touches, nothing changes.
- If it is missing for one host, the whole run waits. It is not split, because half of a run is not what the person meant (ADR-111 §4).

### 5. What the owner sees

- A new reason, `role`, with the environments where the person may not run: "olena may only look in production." It stands above the other reasons, which are given too.
- The server works this reason out anew each time it shows the run to an owner, from the role that the author has now and the environment that each host is in now. So it also appears on a run that began to wait for another reason, when its author lost the role or a host moved to another environment. It goes away when the author has the right again.
- The command in full with nothing cut, the hosts, the time limit and the reason that the person gave.
- To keep the command readable, a request is refused when its command is longer than 1,000 bytes, or holds a character that nobody sees. The second is refused rather than spelled out, because no honest request needs one.
- Only owners decide, with the rules of ADR-122 and ADR-123.

### 6. The approval takes the place of the missing right

- When an owner approves, the server works out once more on which hosts the author may run. This holds for every command that waits, not only for requests.
- If the right is missing and the owner was told so, the run starts as it was asked for: the owner decided knowing it. After the approval the right is not asked again.
- If the right went missing between showing and approving, the approval is refused once with 409. Nothing starts, the run goes on waiting with the same time limit, and the owner sees it again with the reason `role`. For this the approval names the environments that the owner was shown. The server refuses when one is missing from that list, and also when an older client sends no list and the right is missing. If the author got the right back meanwhile, the approval counts.
- The server also checks that the author is still a member. If not, the run is cancelled and nothing runs.
- A configuration apply stays stricter, as today: if whoever asked for it may no longer apply it, it cannot be approved (ADR-131 §2).
- For a run that an API token started, the limits of the token count too. A token that is revoked or expired may run nowhere, so `role` names every environment of the run.
- A run that needs owner rights (`runs:elevate`) cannot be approved once its author is no longer an owner, because such a run can never be asked for (§3).
- Removing a member cancels everything of theirs that still waits, in the same transaction. This holds for every waiting run, not only for requests: it closes the gap named in the context.
- Rollouts and workflow runs that wait for their first approval are cancelled too, because nothing of them has run. A rollout that waits for its second approval, after the canary, is not: hosts have already changed. If it is approved, it pauses, as today, because its author is gone, and somebody else can resume or abort it. What counts is who started it or last resumed it.
- The audit event of the creation says that the author had no right to run, and where. The approval is recorded as today, with the environments where the right was missing at that moment.

### 7. What the person sees afterwards

- Of a run they asked for: the command, the reason, the state, each host's exit code and who decided. **No output.** The Run window says so before they ask: "You see whether it worked, not what it printed."
- Whether they may see the output is decided as today, by their role in the environments of its hosts. The approval gives them no more.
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
| Somebody loses the role, or a host moves to another environment, while a run waits | The right is worked out again when the run is shown and when it is approved, and the owner reads the reason `role` (§5, §6) |
| A command that brings secrets out | No output for the author (§7). A command can still send data elsewhere by itself, as with every run: the allowed programs and the owner stand against it |
| Finding out which programs are allowed | One answer for one command, no list (§7). By trying, a member can learn it; that is accepted |

## Consequences

- A reader prepares the exact command, and an owner decides about exactly that. Nobody types it again.
- Owners get more to decide. Who gives readers this right should have two owners who look.
- "A reader can look but not run" becomes "cannot run alone" where the setting is on. The user guide, the threat model, the page Members and `machinarchy rights` say so.
- A person who may only look can cause work on a server for the first time, through an owner. The review before the release looks at §1, §4 and §6 first.
- The authorization tests get each case of §3 and §4, a template, a token, a removed member, both limits, and a right lost and a host moved while a run waits, before and after the owner was shown it. Also the setting turned off while a request waits, a revoked token, an author who is no longer an owner, and the rollouts and workflow runs of a removed member.
- Not covered: templates (they need a decision on what a reader may see of one, and a run that keeps the typed values), messages to owners (phase 109), a role that only approves, output for the author, and requests for anything but commands.

## Alternatives considered

- **Only templates that the owners made:** safer, and the command is known. But templates are made by operators too, and a reader who needs something new is back in the chat. It is also not the smaller step it seemed: a reader cannot see which values a template asks for (§3).
- **On for everybody after the update:** nobody would have to find the setting. But an update must not give rights that nobody gave.
- **Show the author the output:** they would see their answer. But one approved `cat` would show what a reader may never read, and an owner who looks at a command does not see what it will print.
- **An owner ticks "show them the output" with each approval:** possible later. It is one more thing to decide in a moment that should be simple.
- **Refuse to start while the author's right is missing, as for saved work (ADR-112 §4):** for a request it is missing by definition, so nothing would ever start. So the check at the approval tells the owner instead of refusing for good (§6).
- **Give the reader the role operator for an hour:** more than one command, and nobody sees which.
- **Let the owner send it as their own run:** then the record says that the owner asked, and nobody approved.

## Owner decisions

2026-12-31, accepted as proposed:

1. Any allowed command may be asked for, not only templates, because an owner reads it either way.
2. It is off by default (§2).
3. The author sees no output in the first version (§7).
4. 5 requests waiting and 20 in 24 hours are the limits (§8).

2026-12-31, after the review of the accepted text:

5. No templates in the first version: only a command can be asked for (§3, §7). Decision 1 stands for commands.
6. The right is checked again: whether the author may run on each host is worked out anew when the approval is shown and when it is given. If it is missing, the owner sees the reason `role` with the environments, also for a run that began to wait for another reason, and also when a host moved to another environment (§5, §6).

2026-12-31, four details that decisions 5 and 6 and the review had left open, accepted as proposed:

7. If the right goes missing between showing and approving, the approval is refused once and the run is shown again with the reason (§6).
8. When the setting is turned off, requests that wait stay and can still be decided (§2). Cancelling them at the start of the server was the other way.
9. Removing a member also cancels their rollouts and workflow runs that wait for their first approval, not a rollout that waits after its canary (§6).
10. The limits of an API token count for its runs, and a token that is revoked or expired may run nowhere. A run that needs owner rights cannot be approved once its author is no longer an owner (§6).
